//go:build unit

package handler

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIOAuth429CompatFailureBeforeClientOutput(t *testing.T) {
	const failed = `{"type":"response.failed","response":{"id":"resp_failed","status":"failed","error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later."},"usage":{"input_tokens":0,"output_tokens":0}}}`
	for _, path := range []string{"/openai/v1/chat/completions", "/openai/v1/messages"} {
		for _, stream := range []bool{false, true} {
			for _, tc := range []struct {
				name, frames string
			}{
				{"metered", "data: " + `{"type":"response.failed","response":{"id":"resp_failed","status":"failed","error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later."},"usage":{"input_tokens":7,"output_tokens":0}}}` + "\n\n"},
				{"progressive", "data: " + `{"type":"response.in_progress","response":{"usage":{"input_tokens":9}}}` + "\n\ndata: " + failed + "\n\n"},
				{"error-usage", "data: " + `{"type":"error","error":{"message":"HTTP Responses WebSocket payload exceeds the message limit or cannot be read","usage":{"input_tokens":11}}}` + "\n\n"},
				{"snapshot", "data: " + `{"type":"response.failed","response":{"id":"resp_failed","status":"failed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"discarded"}]}],"error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded"}}}` + "\n\n"},
			} {
				t.Run(fmt.Sprintf("%s/stream=%t/%s", path, stream, tc.name), func(t *testing.T) {
					repo, upstream, router := newOAuth429HandlerFixture(t)
					configureOAuth429APIKeyFallbackFixture(repo, true)
					repo.accounts[0].Extra["openai_oauth_429_retry_interval_ms"] = 0
					upstream.respond = func(_ int64, n int) (int, string, string) {
						if n != 1 {
							return oauth429SuccessResponse()
						}
						return http.StatusOK, tc.frames, "text/event-stream"
					}
					rec := httptest.NewRecorder()
					router.ServeHTTP(rec, oauth429HandlerRequest(path, stream))
					require.Equal(t, []int64{1, 1}, upstream.accountHits())
					require.Equal(t, http.StatusOK, rec.Code)
					require.NotContains(t, rec.Body.String(), "discarded")
					require.NotContains(t, rec.Body.String(), "resp_failed")
					require.Len(t, upstream.usageLogs, 1)
					log := <-upstream.usageLogs
					require.EqualValues(t, 1, log.InputTokens)
					require.EqualValues(t, 1, log.OutputTokens)
				})
			}
		}
	}
}

func TestOpenAIOAuth429CompatFailureAfterText(t *testing.T) {
	for _, path := range []string{"/openai/v1/chat/completions", "/openai/v1/messages"} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", path, stream), func(t *testing.T) {
				repo, upstream, router := newOAuth429HandlerFixture(t)
				configureOAuth429APIKeyFallbackFixture(repo, true)
				repo.accounts[0].Extra["openai_oauth_429_retry_interval_ms"] = 0
				upstream.respond = func(_ int64, n int) (int, string, string) {
					if n != 1 {
						return oauth429SuccessResponse()
					}
					return http.StatusOK, "data: " + `{"type":"response.created","response":{"id":"resp_partial","status":"in_progress"}}` + "\n\n" +
						"data: " + `{"type":"response.output_text.delta","delta":"already delivered text","output_index":0,"content_index":0}` + "\n\n" +
						"data: " + `{"type":"response.failed","response":{"id":"resp_partial","status":"failed","error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded."},"usage":{"input_tokens":7}}}` + "\n\n", "text/event-stream"
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, oauth429HandlerRequest(path, stream))
				if stream {
					require.Contains(t, rec.Body.String(), "already delivered text")
					require.Equal(t, []int64{1}, upstream.accountHits())
				} else {
					require.NotContains(t, rec.Body.String(), "already delivered text")
					require.Equal(t, []int64{1, 1}, upstream.accountHits())
					require.Len(t, upstream.usageLogs, 1)
					require.EqualValues(t, 1, (<-upstream.usageLogs).InputTokens)
				}
			})
		}
	}
}

func TestOpenAIOAuth429CompatFailureAfterTool(t *testing.T) {
	for _, path := range []string{"/openai/v1/chat/completions", "/openai/v1/messages"} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", path, stream), func(t *testing.T) {
				repo, upstream, router := newOAuth429HandlerFixture(t)
				configureOAuth429APIKeyFallbackFixture(repo, true)
				repo.accounts[0].Extra["openai_oauth_429_retry_interval_ms"] = 0
				upstream.respond = func(_ int64, n int) (int, string, string) {
					if n != 1 {
						return oauth429SuccessResponse()
					}
					return http.StatusOK, "data: " + `{"type":"response.output_item.done","item":{"type":"web_search_call","id":"search_1","status":"completed"}}` + "\n\n" +
						"data: " + `{"type":"response.failed","response":{"id":"resp_tool","status":"failed","error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded."},"usage":{"input_tokens":7}}}` + "\n\n", "text/event-stream"
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, oauth429HandlerRequest(path, stream))
				require.Equal(t, []int64{1}, upstream.accountHits())
				require.Len(t, upstream.usageLogs, 1)
				require.EqualValues(t, 7, (<-upstream.usageLogs).InputTokens)
			})
		}
	}
}
