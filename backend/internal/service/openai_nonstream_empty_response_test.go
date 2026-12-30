package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAINonStreamingEmptyResponseNeverReplaysDispatchedWS(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(nonstreamSyntheticRequest))
		attempt := &openAIHTTPWSAttempt{}
		attempt.sent.Store(true)
		ctx := context.WithValue(c.Request.Context(), openAIHTTPWSAttemptContextKey{}, attempt)
		resp := &http.Response{
			StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}},
			Body: io.NopCloser(strings.NewReader("data: [DONE]\n\n")),
		}
		svc := &OpenAIGatewayService{cfg: &config.Config{}}
		account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
		var err error
		if passthrough {
			_, err = svc.handleNonStreamingResponsePassthrough(ctx, resp, c, account, "gpt-5.4", "gpt-5.4", []byte(nonstreamSyntheticRequest))
		} else {
			_, err = svc.handleNonStreamingResponse(ctx, resp, c, account, "gpt-5.4", "gpt-5.4", []byte(nonstreamSyntheticRequest))
		}
		var emptyErr *openAIEmptyResponseError
		require.ErrorAs(t, err, &emptyErr)
		require.Equal(t, http.StatusBadGateway, rec.Code)
		require.Equal(t, "empty_response", gjson.GetBytes(rec.Body.Bytes(), "error.code").String())
	}
}

func TestOpenAINonStreamingEmptyResponse(t *testing.T) {
	const empty = `{"id":"resp_synthetic","object":"response","status":"completed","output":[]}`
	const reasoning = `{"id":"resp_synthetic","object":"response","status":"completed","output":[{"type":"reasoning","summary":[]}],"usage":{"input_tokens":17,"output_tokens":3}}`
	const created = `data: {"type":"response.created","response":{"id":"resp_synthetic","output":[]}}` + "\n\n"
	const metered = `data: {"type":"response.in_progress","response":{"usage":{"input_tokens":17,"output_tokens":3}}}` + "\n\n"
	const done = "data: [DONE]\n\n"
	terminal := func(event, response string) string {
		return `data: {"type":"` + event + `","response":` + response + "}\n\n"
	}
	for _, passthrough := range []bool{false, true} {
		path := "normal"
		if passthrough {
			path = "passthrough"
		}
		for _, tc := range []struct {
			name, contentType, body string
			paid                    bool
		}{
			{"json", "application/json", empty, false},
			{"json_reasoning", "application/json", reasoning, true},
			{"json_mislabeled", "text/event-stream", reasoning, true},
			{"completed", "text/event-stream", terminal("response.completed", empty), false},
			{"reasoning_done", "text/event-stream", terminal("response.done", reasoning), true},
			{"paid_earlier", "text/event-stream", metered + terminal("response.completed", empty), true},
			{"paid_then_zero", "text/event-stream", metered + terminal("response.completed", `{"status":"completed","output":[],"usage":{"input_tokens":0,"output_tokens":0}}`), true},
			{"done_sentinel_only", "text/event-stream", done, false},
			{"created_only", "text/event-stream", created, false},
			{"metadata_only", "application/json", created + done, false},
			{"paid_metadata_only", "text/event-stream", metered + done, true},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				got := replayNonstreamTerminalFixture(t, passthrough, tc.contentType, tc.body)
				require.NotNil(t, got.usage)
				if !tc.paid {
					var failover *UpstreamFailoverError
					require.ErrorAs(t, got.err, &failover)
					require.Equal(t, OpenAIEmptyResponseReason, failover.Reason)
					require.Positive(t, failover.EmptyResponseMaxRetries)
					require.False(t, got.context.Writer.Written())
					require.Empty(t, got.recorder.Body.String())
					require.Zero(t, got.usage.InputTokens)
					require.Zero(t, got.usage.OutputTokens)
					return
				}
				var emptyErr *openAIEmptyResponseError
				require.ErrorAs(t, got.err, &emptyErr)
				require.True(t, emptyErr.free)
				require.Equal(t, 17, got.usage.InputTokens)
				require.Equal(t, 3, got.usage.OutputTokens)
				require.Equal(t, http.StatusBadGateway, got.recorder.Code)
				require.True(t, gjson.ValidBytes(got.recorder.Body.Bytes()))
				require.Equal(t, "empty_response", gjson.GetBytes(got.recorder.Body.Bytes(), "error.code").String())
			})
		}
	}
}

func TestOpenAINonStreamingEmptyResponsePreservesOutputAndOtherTerminals(t *testing.T) {
	const prefix = `{"id":"resp_synthetic","object":"response","usage":{"input_tokens":17,"output_tokens":3},`
	const completed = prefix + `"status":"completed","output":[]` + "}"
	for _, passthrough := range []bool{false, true} {
		path := "normal"
		if passthrough {
			path = "passthrough"
		}
		for _, tc := range []struct{ name, body, want string }{
			{"tool", prefix + `"status":"completed","output":[{"type":"function_call","name":"lookup","arguments":"{}"}]}`, "function_call"},
			{"refusal", prefix + `"status":"completed","output":[{"type":"message","content":[{"type":"refusal","refusal":"declined"}]}]}`, "declined"},
			{"incomplete", prefix + `"status":"incomplete","output":[]}`, "incomplete"},
			{"pending", prefix + `"status":"queued","output":[]}`, "queued"},
			{"error", prefix + `"status":"completed","output":[],"error":{"message":"upstream failed"}}`, "upstream failed"},
			{"unknown_status", prefix + `"output":[]}`, "resp_synthetic"},
			{"recovered", nonstreamMissingTerminalDelta + `data: {"type":"response.completed","response":` + completed + "}\n\n", "partial"},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				got := replayNonstreamTerminalFixture(t, passthrough, "application/json", tc.body)
				require.NoError(t, got.err)
				require.Equal(t, http.StatusOK, got.recorder.Code)
				require.Contains(t, got.recorder.Body.String(), tc.want)
			})
		}
		t.Run(path+"/compact", func(t *testing.T) {
			got := replayNonstreamTerminalFixture(t, passthrough, "application/json", completed, func(c *gin.Context) {
				c.Request.URL.Path = "/v1/responses/compact"
			})
			require.NoError(t, got.err)
			require.Equal(t, http.StatusOK, got.recorder.Code)
		})
	}
}
