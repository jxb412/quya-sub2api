package service

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// A reader may return a plausible rejection and then fail before the true end.
func TestQuyaBufferedTerminalTruncatedFieldRejection(t *testing.T) {
	const rejection = `{"error":{"code":"unsupported_parameter","param":"max_output_tokens","message":"Unsupported parameter: max_output_tokens","type":"invalid_request_error"}}`
	for _, route := range []string{"/v1/chat/completions", "/v1/messages", "/v1/responses", "/v1/responses/passthrough"} {
		t.Run(route, func(t *testing.T) {
			c, _ := newNonStreamingFailoverContext(t)
			c.Request.URL.Path = route
			c.Request.Header.Set("Content-Type", "application/json")
			resp := newOpenAIRejectedFieldTestResponse(http.StatusBadRequest, rejection)
			resp.Body = io.NopCloser(io.MultiReader(resp.Body, iotest.ErrReader(io.ErrUnexpectedEOF)))
			upstream := &httpUpstreamRecorder{resp: resp}
			if strings.HasPrefix(route, "/v1/responses") {
				account := newOpenAIRejectedFieldTestAccount()
				account.Extra["openai_passthrough"] = strings.HasSuffix(route, "/passthrough")
				body := []byte(`{"model":"gpt-5.5","stream":false,"max_output_tokens":256,"input":"keep"}`)
				ctx := newOpenAIRejectedFieldTestContext(body)
				_, err := newOpenAIRejectedFieldTestService(upstream).Forward(ctx.Request.Context(), ctx, account, body)
				require.Error(t, err)
				require.Len(t, upstream.bodies, 1)
				return
			}
			svc := newNonStreamingFailoverService()
			svc.httpUpstream = upstream
			forward := svc.ForwardAsChatCompletions
			if route == "/v1/messages" {
				forward = svc.ForwardAsAnthropic
			}
			body := []byte(`{"model":"gpt-5.6-sol","messages":[{"role":"user","content":"hi"}],"max_tokens":256,"stream":false}`)
			_, err := forward(c.Request.Context(), c, newCodexMaxOutputTokensTestOAuthAccount(), body, "", "")
			require.Error(t, err)
			require.Len(t, upstream.bodies, 1)
			require.Equal(t, int64(256), gjson.GetBytes(upstream.bodies[0], "max_output_tokens").Int())
		})
	}
}

// Even a deterministic request error can arrive with billed usage. Preserve both.
func TestQuyaBufferedTerminalBilledClientError(t *testing.T) {
	body := sseTerminalBody("response.failed", `{"type":"response.failed","response":{"status":"failed","error":{"type":"invalid_request_error","code":"invalid_prompt","param":"input","message":"Missing input"},"usage":{"input_tokens":17,"output_tokens":3}}}`)
	for _, mode := range []string{"managed", "passthrough"} {
		t.Run(mode, func(t *testing.T) {
			c, rec := newNonStreamingFailoverContext(t)
			svc := newNonStreamingFailoverService()
			resp, account := newNonStreamingSSEResponse(), newNonStreamingFailoverAccount()
			var usage *OpenAIUsage
			var err error
			if mode == "passthrough" {
				var res *openaiNonStreamingResultPassthrough
				res, err = svc.handlePassthroughSSEToJSON(resp, c, account, body, "model", "model")
				require.NotNil(t, res)
				usage = res.usage
			} else {
				var res *openaiNonStreamingResult
				res, err = svc.handleSSEToJSON(resp, c, account, body, "model", "model")
				require.NotNil(t, res)
				usage = res.usage
			}
			require.Error(t, err)
			var fail *UpstreamFailoverError
			require.False(t, errors.As(err, &fail))
			require.NotNil(t, usage)
			require.Equal(t, 17, usage.InputTokens)
			require.Equal(t, 3, usage.OutputTokens)
			require.True(t, IsOpsRequestScopedError(c))
			require.Equal(t, http.StatusBadRequest, rec.Code)
			require.Equal(t, "invalid_prompt", gjson.Get(rec.Body.String(), "error.code").String())
			require.Equal(t, "input", gjson.Get(rec.Body.String(), "error.param").String())
		})
	}
}

// A bare SSE error must use the OAuth retry policy, without replaying tool calls.
func TestQuyaBufferedTerminalOverloadRetry(t *testing.T) {
	const tool = `data: {"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"book","arguments":"{}"}}` + "\n\n"
	terminal := sseTerminalBody("error", `{"type":"error","error":{"code":"server_is_overloaded","type":"service_unavailable_error","message":"Our servers are currently overloaded. Please try again later."}}`)
	for _, route := range []string{"chat", "messages"} {
		for _, tc := range []struct {
			name, prefix string
			retry        bool
		}{
			{"before_output", "", true},
			{"after_tool", tool, false},
		} {
			t.Run(route+"/"+tc.name, func(t *testing.T) {
				c, _ := newNonStreamingFailoverContext(t)
				svc := newNonStreamingFailoverService()
				handle := svc.handleChatBufferedStreamingResponse
				if route == "messages" {
					handle = svc.handleAnthropicBufferedStreamingResponse
				}
				account := &Account{ID: 21, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{
					OpenAIOAuth429RetryCountExtraKey: 1, OpenAIOAuth429RetryIntervalMSExtraKey: 250,
				}}
				resp := newNonStreamingSSEResponse()
				resp.Body = io.NopCloser(strings.NewReader(tc.prefix + string(terminal)))
				_, err := handle(resp, c, account, "model", "model", "model", time.Now())
				var fail *UpstreamFailoverError
				require.ErrorAs(t, err, &fail)
				require.Equal(t, tc.retry, fail.RetryableOnSameAccount)
				require.Equal(t, tc.retry, fail.ShouldRetryNextAccount())
				if tc.retry {
					require.True(t, fail.IsOpenAIOAuth429Retry())
					require.Equal(t, 1, fail.SameAccountRetryMax)
					require.Equal(t, 250*time.Millisecond, fail.SameAccountRetryDelay)
				}
				require.False(t, c.Writer.Written())
			})
		}
	}
}
