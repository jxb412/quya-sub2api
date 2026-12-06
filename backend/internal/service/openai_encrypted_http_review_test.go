package service

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// 2026-12-06 review: retain image costs even when an API relay wraps the failed
// response in HTTP 400. A completed image prevents replay independently of tokens.
func TestQuyaReviewEncryptedHTTPImagesRetainBilling(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, tokens := range []int{0, 20} {
			t.Run(fmt.Sprintf("passthrough_%t_tokens_%d", passthrough, tokens), func(t *testing.T) {
				failure := fmt.Sprintf(`{"type":"response.failed","response":{"status":"failed","error":{"code":"invalid_encrypted_content","message":"bad ciphertext"},"usage":{"input_tokens":%d},"output":[{"id":"img_review","type":"image_generation_call","status":"completed","result":"aW1hZ2U=","size":"2048x1152"}]}}`, tokens)
				svc, upstream := openAIStreamEncryptedRecoveryService(quyaEncryptedJSONResponse(400, failure))
				account := openAIStreamEncryptedRecoveryAccount()
				account.Extra["openai_passthrough"] = passthrough
				body, err := sjson.SetRawBytes(quyaEncryptedSyncBody(), "tools", []byte(`[{"type":"image_generation","model":"gpt-image-2","size":"2048x1152"}]`))
				require.NoError(t, err)
				c, _ := openAIStreamEncryptedRecoveryContext()
				result, err := svc.Forward(context.Background(), c, account, body)
				require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
				require.Len(t, upstream.requests, 1)
				require.NotNil(t, result)
				require.Equal(t, tokens, result.Usage.InputTokens)
				require.Equal(t, 1, result.ImageCount)
				require.Equal(t, []string{"2048x1152"}, result.ImageOutputSizes)
				require.Equal(t, "gpt-image-2", result.BillingModel)
				require.Equal(t, "2K", result.ImageSize)
				require.Equal(t, "2048x1152", result.ImageInputSize)
			})
		}
	}
}

func TestQuyaReviewEncryptedBareJSONError(t *testing.T) {
	for _, measured := range []bool{false, true} {
		t.Run(fmt.Sprintf("measured_%t", measured), func(t *testing.T) {
			body := `{"error":{"code":"invalid_encrypted_content","message":"bad ciphertext"}}`
			if measured {
				body = `{"error":{"code":"invalid_encrypted_content","message":"bad ciphertext"},"usage":{"input_tokens":14,"output_tokens":2}}`
			}
			svc, upstream := openAIStreamEncryptedRecoveryService(quyaEncryptedJSONResponse(200, body), openAIStreamEncryptedRecoveryResponse(openAIStreamEncryptedRecoveryCompletedEvent()))
			c, downstream := openAIStreamEncryptedRecoveryContext()
			result, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), quyaEncryptedSyncBody())
			require.NotNil(t, result)
			if measured {
				require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
				require.Len(t, upstream.requests, 1)
				require.Equal(t, 14, result.Usage.InputTokens)
				require.Equal(t, "invalid_encrypted_content", gjson.Get(downstream.Body.String(), "error.code").String())
			} else {
				require.NoError(t, err)
				require.Len(t, upstream.requests, 2)
				require.False(t, gjson.GetBytes(upstream.bodies[1], "input.0.encrypted_content").Exists())
				require.NotContains(t, downstream.Body.String(), "invalid_encrypted_content")
			}
		})
	}
}

// Use the actual upstream synchronous error writer, then feed its HTTP 502
// response through a second gateway. The explicit request error must survive
// the relay boundary rather than become an account failover or a zero-usage success.
func TestQuyaReviewEncryptedSynchronousRelayRecovery(t *testing.T) {
	upstreamSvc, _ := openAIStreamEncryptedRecoveryService()
	upstreamContext, upstreamClient := openAIStreamEncryptedRecoveryContext()
	_, upstreamErr := upstreamSvc.handleNonStreamingResponse(context.Background(), openAIStreamEncryptedRecoveryResponse(quyaEncryptedFailedEvent("")), upstreamContext, openAIStreamEncryptedRecoveryAccount(), "gpt-5", "gpt-5", quyaEncryptedSyncBody())
	require.ErrorIs(t, upstreamErr, ErrOpenAIInvalidEncryptedContent)
	require.Equal(t, http.StatusBadGateway, upstreamClient.Code)
	relayBody := upstreamClient.Body.String()
	require.Equal(t, "invalid_encrypted_content", gjson.Get(relayBody, "error.code").String())
	for _, outcome := range []string{"recovered", "budget_exhausted", "passthrough"} {
		t.Run(outcome, func(t *testing.T) {
			second := openAIStreamEncryptedRecoveryResponse(openAIStreamEncryptedRecoveryCompletedEvent())
			if outcome == "budget_exhausted" {
				second = quyaEncryptedJSONResponse(upstreamClient.Code, relayBody)
			}
			svc, upstream := openAIStreamEncryptedRecoveryService(quyaEncryptedJSONResponse(upstreamClient.Code, relayBody), second)
			account := openAIStreamEncryptedRecoveryAccount()
			account.Extra["openai_passthrough"] = outcome == "passthrough"
			c, downstream := openAIStreamEncryptedRecoveryContext()
			result, err := svc.Forward(context.Background(), c, account, quyaEncryptedSyncBody())
			var failover *UpstreamFailoverError
			require.NotErrorAs(t, err, &failover)
			if outcome == "recovered" {
				require.NoError(t, err)
				require.NotNil(t, result)
				require.Len(t, upstream.requests, 2)
				require.True(t, gjson.Valid(downstream.Body.String()))
				require.Equal(t, 10, result.Usage.InputTokens)
			} else {
				require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
				require.Contains(t, downstream.Body.String(), "invalid_encrypted_content")
				attempts := 2
				if outcome == "passthrough" {
					attempts = 1
				}
				require.Len(t, upstream.requests, attempts)
			}
		})
	}
	for _, status := range []int{401, 403, 429, 500, 503} {
		require.False(t, isOpenAIInvalidEncryptedContentError(status, "", []byte(relayBody)))
	}
	require.False(t, isOpenAIInvalidEncryptedContentError(502, "", []byte(`{"error":{"message":"Encrypted function output content could not be decrypted or decoded."}}`)))
}

func TestQuyaReviewEncryptedOutputLocationsPreventReplay(t *testing.T) {
	output := `[{"id":"msg_review","type":"message","role":"assistant","content":[{"type":"output_text","text":"already generated"}]}]`
	for _, stream := range []bool{false, true} {
		for _, path := range []string{"output", "data.output", "data.response.output"} {
			for _, prior := range []bool{false, true} {
				t.Run(fmt.Sprintf("stream_%t_%s_prior_%t", stream, path, prior), func(t *testing.T) {
					errorData := []byte(`{"type":"error","error":{"code":"invalid_encrypted_content","message":"bad ciphertext"}}`)
					prefix := ""
					if prior {
						event, err := sjson.SetRawBytes([]byte(`{"type":"response.in_progress"}`), path, []byte(output))
						require.NoError(t, err)
						prefix = "event: response.in_progress\ndata: " + string(event) + "\n\n"
					} else {
						var err error
						errorData, err = sjson.SetRawBytes(errorData, path, []byte(output))
						require.NoError(t, err)
					}
					failure := prefix + "event: error\ndata: " + string(errorData) + "\n\n"
					svc, upstream := openAIStreamEncryptedRecoveryService(openAIStreamEncryptedRecoveryResponse(failure))
					c, downstream := openAIStreamEncryptedRecoveryContext()
					body := quyaEncryptedSyncBody()
					if stream {
						body = openAIStreamEncryptedRecoveryBody()
					}
					_, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), body)
					require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
					require.Len(t, upstream.requests, 1)
					if !stream {
						require.True(t, gjson.Valid(downstream.Body.String()))
						require.True(t, strings.Contains(downstream.Body.String(), "already generated"))
					}
				})
			}
		}
	}
}

func TestQuyaReviewEncryptedSnapshotsPreserveLaterOutput(t *testing.T) {
	for _, later := range []string{"delta", "done"} {
		for _, snapshotLocation := range []string{"before_output", "failed_terminal", "failed_full_snapshot"} {
			t.Run(later+"/"+snapshotLocation, func(t *testing.T) {
				item := `{"id":"msg_review","type":"message","role":"assistant","content":[{"type":"output_text","text":"prefix"}]}`
				snapshot := "event: response.in_progress\ndata: " + `{"type":"response.in_progress","output":[` + item + "]}\n\n"
				output := "event: response.output_text.delta\ndata: " + `{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_review","delta":" full"}` + "\n\n"
				if later == "done" {
					output = "event: response.output_item.done\ndata: " + `{"type":"response.output_item.done","output_index":0,"item":` + strings.Replace(item, `"text":"prefix"`, `"text":"prefix full"`, 1) + "}\n\n"
				}
				failure := quyaEncryptedFailedEvent(`{"input_tokens":10,"output_tokens":3}`)
				if snapshotLocation != "before_output" {
					// A stale terminal snapshot must not override a true done item.
					finalItem := item
					if snapshotLocation == "failed_full_snapshot" {
						finalItem = strings.Replace(item, `"text":"prefix"`, `"text":"prefix full"`, 1)
					}
					failure = strings.Replace(failure, `"status":"failed"`, `"status":"failed","output":[`+finalItem+`]`, 1)
				}
				svc, upstream := openAIStreamEncryptedRecoveryService(openAIStreamEncryptedRecoveryResponse(snapshot, output, failure))
				c, downstream := openAIStreamEncryptedRecoveryContext()
				_, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), quyaEncryptedSyncBody())
				require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
				require.Len(t, upstream.requests, 1)
				require.Equal(t, "prefix full", gjson.Get(downstream.Body.String(), "output.0.content.0.text").String())
			})
		}
	}
}
