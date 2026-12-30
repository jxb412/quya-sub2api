//go:build unit

package handler

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	coderws "github.com/coder/websocket"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIWSModelRequestLimit(t *testing.T) {
	for _, mode := range []string{service.OpenAIWSIngressModeCtxPool, service.OpenAIWSIngressModePassthrough, service.OpenAIWSIngressModeHTTPBridge} {
		t.Run(mode, func(t *testing.T) {
			repo, upstream, router := newOAuth429HandlerFixture(t, func(cfg *config.Config) {
				cfg.Security.URLAllowlist.AllowInsecureHTTP = true
				cfg.Gateway.OpenAIWS.Enabled = true
				cfg.Gateway.OpenAIWS.APIKeyEnabled = true
				cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
				cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
				cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 3
				cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
				cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3
			})
			rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr(), MaxRetries: -1})
			t.Cleanup(func() { _ = rdb.Close() })
			settings := service.NewSettingService(&contentModerationHandlerSettingRepo{values: map[string]string{
				service.SettingKeyModelRequestLimits: `[{"id":"test","models":["gpt-5.2"],"enabled":true,"max_requests":2,"window_seconds":60}]`,
			}}, nil)
			upstream.billing.SetModelRequestLimiter(settings, repository.NewModelRequestCounter(rdb))
			var wsRequests atomic.Int32
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := coderws.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer func() { _ = conn.CloseNow() }()
				for {
					if _, _, err := conn.Read(r.Context()); err != nil {
						return
					}
					out := fmt.Sprintf(`{"type":"response.completed","response":{"id":"resp_turn_%d","model":"gpt-5.2","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}],"usage":{"input_tokens":1,"output_tokens":1}}}`, wsRequests.Add(1))
					if conn.Write(r.Context(), coderws.MessageText, []byte(out)) != nil {
						return
					}
				}
			}))
			t.Cleanup(backend.Close)
			for i := range repo.accounts {
				repo.accounts[i].Type = service.AccountTypeAPIKey
				repo.accounts[i].Credentials = map[string]any{"api_key": "test", "base_url": backend.URL}
				repo.accounts[i].Extra = map[string]any{
					"openai_apikey_responses_websockets_v2_enabled": true,
					"openai_apikey_responses_websockets_v2_mode":    mode,
				}
			}
			upstream.respond = func(_ int64, total int) (int, string, string) {
				if total == 1 {
					// Bridge account failover must not spend a second turn.
					return http.StatusServiceUnavailable, `{"error":{"message":"unavailable"}}`, "application/json"
				}
				return oauth429SuccessResponse()
			}
			server := httptest.NewServer(router)
			t.Cleanup(server.Close)
			url := "ws" + strings.TrimPrefix(server.URL, "http") + "/openai/v1/responses"
			client := dialOpenAIWSUserSlotTestClient(t, url)
			const first = `{"type":"response.create","model":"gpt-5.2","input":"hello"}`
			const continuation = `{"type":"response.create","input":"more"}`
			for _, request := range []string{first, continuation} {
				writeOpenAIWSUserSlotTestMessage(t, client, request)
				event, err := readOpenAIWSUserSlotTestEvent(client)
				require.NoError(t, err)
				require.Equal(t, "response.completed", gjson.GetBytes(event, "type").String(), "%s", event)
			}
			selections := repo.selectorCalls()
			deny := func(conn *coderws.Conn, request string, status int, code string) {
				t.Helper()
				writeOpenAIWSUserSlotTestMessage(t, conn, request)
				event, err := readOpenAIWSUserSlotTestEvent(conn)
				require.NoError(t, err)
				require.Equal(t, "error", gjson.GetBytes(event, "type").String(), "%s", event)
				require.EqualValues(t, status, gjson.GetBytes(event, "status").Int())
				require.Equal(t, code, gjson.GetBytes(event, "error.code").String())
				require.Positive(t, gjson.GetBytes(event, "headers.retry-after").Int())
				_, closeErr := readOpenAIWSUserSlotTestEvent(conn)
				if status == http.StatusBadRequest {
					require.Equal(t, coderws.StatusPolicyViolation, coderws.CloseStatus(closeErr))
					require.Equal(t, "invalid_request_error", gjson.GetBytes(event, "error.type").String())
				} else {
					require.Equal(t, coderws.StatusTryAgainLater, coderws.CloseStatus(closeErr))
				}
				require.Equal(t, selections, repo.selectorCalls())
			}
			deny(client, continuation, http.StatusBadRequest, "model_rate_limit_exceeded")
			deny(dialOpenAIWSUserSlotTestClient(t, url), first, http.StatusBadRequest, "model_rate_limit_exceeded")
			require.NoError(t, rdb.Close())
			deny(dialOpenAIWSUserSlotTestClient(t, url), first, http.StatusServiceUnavailable, "model_rate_limit_unavailable")
			if mode == service.OpenAIWSIngressModeHTTPBridge {
				require.Len(t, upstream.accountHits(), 3)
			} else {
				require.EqualValues(t, 2, wsRequests.Load())
			}
		})
	}
}
