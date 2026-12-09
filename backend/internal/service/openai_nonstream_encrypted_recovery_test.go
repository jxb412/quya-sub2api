package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func quyaEncryptedSyncBody() []byte {
	return []byte(strings.Replace(string(openAIStreamEncryptedRecoveryBody()), `"stream":true`, `"stream":false`, 1))
}

func quyaEncryptedJSONResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestQuyaEncryptedSyncRecoveryAcrossFormats(t *testing.T) {
	for _, format := range []string{"sse", "json_event", "json_response"} {
		t.Run(format, func(t *testing.T) {
			failed := openAIStreamEncryptedRecoveryResponse(quyaEncryptedFailedEvent(""))
			_, payload, _ := extractOpenAISSETerminalEvent(quyaEncryptedFailedEvent(""))
			switch format {
			case "json_event":
				failed = quyaEncryptedJSONResponse(200, string(payload))
			case "json_response":
				failed = quyaEncryptedJSONResponse(200, gjson.GetBytes(payload, "response").Raw)
			}
			svc, upstream := openAIStreamEncryptedRecoveryService(failed, openAIStreamEncryptedRecoveryResponse(openAIStreamEncryptedRecoveryCompletedEvent()))
			c, downstream := openAIStreamEncryptedRecoveryContext()
			result, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), quyaEncryptedSyncBody())
			require.NoError(t, err)
			require.Len(t, upstream.requests, 2)
			require.Equal(t, 10, result.Usage.InputTokens)
			require.False(t, gjson.GetBytes(upstream.bodies[1], "input.0.encrypted_content").Exists())
			require.Equal(t, "tool result", gjson.GetBytes(upstream.bodies[1], "input.2.output").String())
			require.True(t, gjson.Valid(downstream.Body.String()))
			require.NotContains(t, downstream.Body.String(), "invalid_encrypted_content")
		})
	}
}

func TestQuyaEncryptedSyncSharesHTTPRetryBudget(t *testing.T) {
	for _, firstHTTP := range []bool{false, true} {
		t.Run(map[bool]string{false: "SSE_then_HTTP", true: "HTTP_then_SSE"}[firstHTTP], func(t *testing.T) {
			httpFailure := quyaEncryptedJSONResponse(400, `{"error":{"code":"invalid_encrypted_content","message":"bad ciphertext"}}`)
			sseFailure := openAIStreamEncryptedRecoveryResponse(quyaEncryptedFailedEvent(""))
			responses := []*http.Response{sseFailure, httpFailure}
			if firstHTTP {
				responses[0], responses[1] = responses[1], responses[0]
			}
			svc, upstream := openAIStreamEncryptedRecoveryService(responses...)
			c, downstream := openAIStreamEncryptedRecoveryContext()
			_, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), quyaEncryptedSyncBody())
			require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
			require.Len(t, upstream.requests, 2)
			require.Contains(t, downstream.Body.String(), "invalid_encrypted_content")
		})
	}
}

func TestQuyaEncryptedSyncUsagePreventsReplay(t *testing.T) {
	for _, format := range []string{"sse", "json"} {
		t.Run(format, func(t *testing.T) {
			failedEvent := quyaEncryptedFailedEvent(`{"input_tokens":20,"output_tokens":2,"input_tokens_details":{"cached_tokens":8}}`)
			failed := openAIStreamEncryptedRecoveryResponse(failedEvent)
			if format == "json" {
				_, payload, _ := extractOpenAISSETerminalEvent(failedEvent)
				failed = quyaEncryptedJSONResponse(200, string(payload))
			}
			svc, upstream := openAIStreamEncryptedRecoveryService(failed)
			c, downstream := openAIStreamEncryptedRecoveryContext()
			result, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), quyaEncryptedSyncBody())
			require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
			require.NotNil(t, result)
			require.Len(t, upstream.requests, 1)
			require.Equal(t, 20, result.Usage.InputTokens)
			require.Equal(t, 2, result.Usage.OutputTokens)
			require.Equal(t, 8, result.Usage.CacheReadInputTokens)
			require.Equal(t, 502, downstream.Code)
			require.Equal(t, "invalid_encrypted_content", gjson.Get(downstream.Body.String(), "error.code").String())
		})
	}
}

func TestQuyaEncryptedSyncKeepsPartialOutputWithoutReplay(t *testing.T) {
	for _, source := range []string{"delta", "failed_snapshot"} {
		t.Run(source, func(t *testing.T) {
			partial := "event: response.output_text.delta\ndata: " + `{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_partial","delta":"already generated"}` + "\n\n"
			failure := quyaEncryptedFailedEvent(`{"input_tokens":10,"output_tokens":3}`)
			if source == "failed_snapshot" {
				partial = ""
				failure = strings.Replace(failure, `"status":"failed"`, `"status":"failed","output":[{"id":"msg_partial","type":"message","role":"assistant","content":[{"type":"output_text","text":"already generated"}]}]`, 1)
			}
			svc, upstream := openAIStreamEncryptedRecoveryService(openAIStreamEncryptedRecoveryResponse(partial, failure))
			c, downstream := openAIStreamEncryptedRecoveryContext()
			result, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), quyaEncryptedSyncBody())
			require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
			require.Len(t, upstream.requests, 1)
			require.NotNil(t, result)
			require.Equal(t, 3, result.Usage.OutputTokens)
			require.Equal(t, "incomplete", gjson.Get(downstream.Body.String(), "status").String())
			require.Contains(t, downstream.Body.String(), "already generated")
			require.Equal(t, "invalid_encrypted_content", gjson.Get(downstream.Body.String(), "error.code").String())
		})
	}
}

func TestQuyaEncryptedSyncTransportBoundary(t *testing.T) {
	for _, boundary := range []string{"ctx_pool_dispatched", "client_canceled"} {
		t.Run(boundary, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			afterDispatch := cancel
			if boundary == "ctx_pool_dispatched" {
				attempt := &openAIHTTPWSAttempt{}
				attempt.fallback.Store(true)
				ctx = context.WithValue(ctx, openAIHTTPWSAttemptContextKey{}, attempt)
				afterDispatch = func() { attempt.sent.Store(true) }
			}
			svc, upstream := openAIStreamEncryptedRecoveryService(openAIStreamEncryptedRecoveryResponse(quyaEncryptedFailedEvent("")))
			svc.httpUpstream = &quyaEncryptedDispatchBoundaryUpstream{httpUpstreamRecorder: upstream, afterDispatch: afterDispatch}
			c, downstream := openAIStreamEncryptedRecoveryContext()
			_, err := svc.Forward(ctx, c, openAIStreamEncryptedRecoveryAccount(), quyaEncryptedSyncBody())
			require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
			var recovery *openAIStreamInvalidEncryptedContentError
			require.NotErrorAs(t, err, &recovery)
			require.Len(t, upstream.requests, 1)
			require.Equal(t, "invalid_encrypted_content", gjson.Get(downstream.Body.String(), "error.code").String())
		})
	}
}

func TestQuyaEncryptedSyncPassthroughKeepsUsage(t *testing.T) {
	svc, _ := openAIStreamEncryptedRecoveryService()
	c, downstream := openAIStreamEncryptedRecoveryContext()
	result, err := svc.handleNonStreamingResponsePassthrough(context.Background(), openAIStreamEncryptedRecoveryResponse(quyaEncryptedFailedEvent(`{"input_tokens":20,"output_tokens":2}`)), c, openAIStreamEncryptedRecoveryAccount(), "gpt-5", "gpt-5", quyaEncryptedSyncBody())
	require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
	require.NotNil(t, result)
	require.Equal(t, 20, result.usage.InputTokens)
	require.Equal(t, 2, result.usage.OutputTokens)
	require.Equal(t, "invalid_encrypted_content", gjson.Get(downstream.Body.String(), "error.code").String())
}

func TestQuyaEncryptedBareErrorWaitsForAuthoritativeTerminal(t *testing.T) {
	for _, outcome := range []string{"completed", "failed_usage"} {
		t.Run(outcome, func(t *testing.T) {
			terminal := openAIStreamEncryptedRecoveryCompletedEvent()
			if outcome == "failed_usage" {
				terminal = quyaEncryptedFailedEvent(`{"input_tokens":15,"output_tokens":1}`)
			}
			svc, upstream := openAIStreamEncryptedRecoveryService(openAIStreamEncryptedRecoveryResponse(openAIStreamEncryptedRecoveryErrorEvent("invalid_encrypted_content", "Encrypted function output content could not be decrypted or decoded."), terminal))
			c, downstream := openAIStreamEncryptedRecoveryContext()
			result, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), openAIStreamEncryptedRecoveryBody())
			require.Len(t, upstream.requests, 1)
			require.NotNil(t, result)
			if outcome == "completed" {
				require.NoError(t, err)
				require.Equal(t, 10, result.Usage.InputTokens)
				require.Contains(t, downstream.Body.String(), "response.completed")
				require.NotContains(t, downstream.Body.String(), "invalid_encrypted_content")
			} else {
				require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
				require.Equal(t, 15, result.Usage.InputTokens)
				require.Equal(t, 1, result.Usage.OutputTokens)
				require.Contains(t, downstream.Body.String(), "response.failed")
			}
		})
	}
}

func TestQuyaEncryptedHTTPUsageAndPassthroughClassification(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		t.Run(map[bool]string{false: "native", true: "passthrough"}[passthrough], func(t *testing.T) {
			failure := `{"error":{"code":"invalid_encrypted_content","message":"bad ciphertext"},"usage":{"input_tokens":20,"output_tokens":2}}`
			svc, upstream := openAIStreamEncryptedRecoveryService(quyaEncryptedJSONResponse(400, failure))
			account := openAIStreamEncryptedRecoveryAccount()
			account.Extra["openai_passthrough"] = passthrough
			c, downstream := openAIStreamEncryptedRecoveryContext()
			result, err := svc.Forward(context.Background(), c, account, quyaEncryptedSyncBody())
			require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
			require.NotNil(t, result)
			require.Equal(t, 20, result.Usage.InputTokens)
			require.Equal(t, 2, result.Usage.OutputTokens)
			require.Len(t, upstream.requests, 1)
			require.Contains(t, downstream.Body.String(), "invalid_encrypted_content")
		})
	}
}

func TestQuyaEncryptedPassthroughStreamKeepsUsageAndRequest(t *testing.T) {
	svc, upstream := openAIStreamEncryptedRecoveryService(openAIStreamEncryptedRecoveryResponse(openAIStreamEncryptedRecoveryErrorEvent("invalid_encrypted_content", "bad ciphertext"), quyaEncryptedFailedEvent(`{"input_tokens":15,"output_tokens":1}`)))
	account := openAIStreamEncryptedRecoveryAccount()
	account.Extra["openai_passthrough"] = true
	c, downstream := openAIStreamEncryptedRecoveryContext()
	result, err := svc.Forward(context.Background(), c, account, openAIStreamEncryptedRecoveryBody())
	require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
	require.NotNil(t, result)
	require.Equal(t, 15, result.Usage.InputTokens)
	require.Equal(t, 1, result.Usage.OutputTokens)
	require.Len(t, upstream.requests, 1)
	require.Equal(t, "stale-ciphertext", gjson.GetBytes(upstream.bodies[0], "input.0.encrypted_content").String())
	require.Contains(t, downstream.Body.String(), "response.failed")
}

func TestQuyaEncryptedFailedSnapshotBlocksReplayWithoutInventingToolCompletion(t *testing.T) {
	failure := strings.Replace(quyaEncryptedFailedEvent(""), `"status":"failed"`, `"status":"failed","output":[{"id":"fc_partial","type":"function_call","call_id":"call_partial","name":"exec","arguments":"{}"}]`, 1)
	for _, transport := range []string{"sse_sync", "sse_stream", "http400"} {
		t.Run(transport, func(t *testing.T) {
			upstreamResponse := openAIStreamEncryptedRecoveryResponse(failure)
			body := quyaEncryptedSyncBody()
			switch transport {
			case "http400":
				_, payload, _ := extractOpenAISSETerminalEvent(failure)
				upstreamResponse = quyaEncryptedJSONResponse(400, string(payload))
			case "sse_stream":
				body = openAIStreamEncryptedRecoveryBody()
			}
			svc, upstream := openAIStreamEncryptedRecoveryService(upstreamResponse)
			c, downstream := openAIStreamEncryptedRecoveryContext()
			_, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), body)
			require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
			require.Len(t, upstream.requests, 1)
			if transport == "sse_sync" {
				require.Equal(t, 502, downstream.Code)
				require.False(t, gjson.Get(downstream.Body.String(), "output").Exists(), "a failed snapshot must not create an executable tool call")
			}
		})
	}
}

func TestQuyaEncryptedBareErrorTransportResetDoesNotReplay(t *testing.T) {
	failed := openAIStreamEncryptedRecoveryResponse()
	failed.Body = io.NopCloser(nonstreamUnexpectedEOFReader{Reader: strings.NewReader(openAIStreamEncryptedRecoveryErrorEvent("invalid_encrypted_content", "bad ciphertext"))})
	svc, upstream := openAIStreamEncryptedRecoveryService(failed)
	c, downstream := openAIStreamEncryptedRecoveryContext()
	_, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), openAIStreamEncryptedRecoveryBody())
	require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
	var recovery *openAIStreamInvalidEncryptedContentError
	require.NotErrorAs(t, err, &recovery)
	require.Len(t, upstream.requests, 1)
	require.Contains(t, downstream.Body.String(), "response.failed")
}

func TestQuyaEncryptedErrorEnvelopeUsageIsAuthoritative(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "sync", true: "stream"}[stream], func(t *testing.T) {
			failure := "event: error\ndata: " + `{"type":"error","error":{"code":"invalid_encrypted_content","message":"bad ciphertext","usage":{"input_tokens":14,"output_tokens":2}}}` + "\n\n"
			svc, upstream := openAIStreamEncryptedRecoveryService(openAIStreamEncryptedRecoveryResponse(failure))
			c, _ := openAIStreamEncryptedRecoveryContext()
			body := quyaEncryptedSyncBody()
			if stream {
				body = openAIStreamEncryptedRecoveryBody()
			}
			result, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), body)
			require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
			require.NotNil(t, result)
			require.Equal(t, 14, result.Usage.InputTokens)
			require.Equal(t, 2, result.Usage.OutputTokens)
			require.Len(t, upstream.requests, 1)
		})
	}
}

func TestQuyaEncryptedFailedImageSnapshotPreservesBilling(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, priorDone := range []bool{false, true} {
			name := map[bool]string{false: "native", true: "passthrough"}[passthrough] + map[bool]string{false: "/snapshot_only", true: "/deduplicated_done"}[priorDone]
			t.Run(name, func(t *testing.T) {
				item := `{"id":"img_failed_snapshot","type":"image_generation_call","status":"completed","result":"aW1hZ2U=","size":"1024x1024"}`
				failure := strings.Replace(quyaEncryptedFailedEvent(""), `"status":"failed"`, `"status":"failed","output":[`+item+`]`, 1)
				prefix := ""
				if priorDone {
					prefix = "event: response.output_item.done\ndata: " + `{"type":"response.output_item.done","output_index":0,"item":` + item + "}\n\n"
				}
				svc, upstream := openAIStreamEncryptedRecoveryService(openAIStreamEncryptedRecoveryResponse(prefix, failure))
				account := openAIStreamEncryptedRecoveryAccount()
				account.Extra["openai_passthrough"] = passthrough
				c, _ := openAIStreamEncryptedRecoveryContext()
				result, err := svc.Forward(context.Background(), c, account, openAIStreamEncryptedRecoveryBody())
				require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
				require.NotNil(t, result)
				require.Equal(t, 1, result.ImageCount)
				require.Equal(t, []string{"1024x1024"}, result.ImageOutputSizes)
				require.Len(t, upstream.requests, 1)
			})
		}
	}
}

func TestMeteredRateLimitStopsBeforeReplayAndPreservesUsage(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, tc := range []struct {
			name          string
			status        int
			body          string
			input, output int
		}{
			{"native429", 429, `{"error":{"message":"rate limited"},"usage":{"input_tokens":14,"output_tokens":3}}`, 14, 3},
			{"mapped401", 401, `{"error":{"message":"too many concurrent requests"},"usage":{},"data":{"response":{"usage":{"input_tokens":12,"output_tokens":4}}}}`, 12, 4},
			{"output_without_usage", 429, `{"error":{"message":"limited"},"response":{"output":[{"type":"message","content":[{"type":"output_text","text":"partial"}]}]}}`, 0, 0},
		} {
			t.Run(fmt.Sprintf("%s/passthrough=%t", tc.name, passthrough), func(t *testing.T) {
				upstream := &httpUpstreamRecorder{responses: []*http.Response{newOpenAIRejectedFieldTestResponse(tc.status, tc.body)}}
				svc := newOpenAIImageGenerationControlTestService(upstream)
				c, rec := newOpenAIImageGenerationControlTestContext(true, "codex_cli_rs/0.144.1")
				account := newOpenAIImageGenerationControlTestAccount()
				account.Extra = map[string]any{"openai_passthrough": passthrough}
				result, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-5","input":"hi","stream":false}`))
				require.Error(t, err)
				var replay *UpstreamFailoverError
				require.False(t, errors.As(err, &replay))
				require.Equal(t, 429, rec.Code)
				require.Len(t, upstream.requests, 1)
				require.Equal(t, passthrough, c.GetBool("openai_passthrough"))
				if tc.input > 0 {
					require.NotNil(t, result)
					require.Equal(t, tc.input, result.Usage.InputTokens)
					require.Equal(t, tc.output, result.Usage.OutputTokens)
				}
			})
		}
	}
}
