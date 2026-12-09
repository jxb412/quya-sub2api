//go:build unit

package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const quyaMeteredReasoningOnlySSE = "data: " + `{"type":"response.completed","response":{"id":"resp_reasoning","object":"response","status":"completed","output":[{"type":"reasoning","id":"rs_1","encrypted_content":"enc"}],"usage":{"input_tokens":40,"output_tokens":9,"total_tokens":49,"output_tokens_details":{"reasoning_tokens":9}}}}` + "\n\n"

func TestQuyaResponsesHandlerMeteredReasoningOnlySettlesOnce(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		label := "forward"
		if passthrough {
			label = "passthrough"
		}
		t.Run(label, func(t *testing.T) {
			repo, upstream, router := newOAuth429HandlerFixture(t)
			repo.accounts[0].Extra = map[string]any{"openai_passthrough": passthrough}
			upstream.respond = func(accountID int64, total int) (int, string, string) {
				if total != 1 {
					return oauth429SuccessResponse()
				}
				return http.StatusOK, quyaMeteredReasoningOnlySSE, "text/event-stream"
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", true))
			require.Equal(t, []int64{1}, upstream.accountHits(), rec.Body.String())
			require.NotContains(t, rec.Body.String(), "resp_retry_success")
			require.Contains(t, rec.Body.String(), "error", "client must see the failure")
			require.Len(t, upstream.usageLogs, 1)
			usage := <-upstream.usageLogs
			require.EqualValues(t, 40, usage.InputTokens)
			require.EqualValues(t, 9, usage.OutputTokens)
		})
	}
}

func TestQuyaWSBridgeHandlerSettlesMeteredFailureOnce(t *testing.T) {
	repo, upstream, router := newOAuth429HandlerFixture(t, func(cfg *config.Config) {
		cfg.Gateway.OpenAIWS.Enabled = true
		cfg.Gateway.OpenAIWS.APIKeyEnabled = true
		cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
		cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
		cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 3
		cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
		cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3
	})
	for i := range repo.accounts {
		repo.accounts[i].Type = service.AccountTypeAPIKey
		repo.accounts[i].Credentials = map[string]any{"api_key": "fixture-key", "base_url": "https://api.example.test"}
		repo.accounts[i].Extra = map[string]any{"openai_apikey_responses_websockets_v2_enabled": true, "openai_apikey_responses_websockets_v2_mode": service.OpenAIWSIngressModeHTTPBridge}
	}
	upstream.respond = func(_ int64, total int) (int, string, string) {
		if total != 1 {
			return oauth429SuccessResponse()
		}
		return http.StatusOK, "data: " + `{"type":"response.failed","response":{"id":"resp_metered","status":"failed","error":{"code":"invalid_encrypted_content","message":"encrypted content could not be verified"},"usage":{"input_tokens":31,"output_tokens":7}}}` + "\n\n", "text/event-stream"
	}
	srv := httptest.NewServer(router)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	ws, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/openai/v1/responses", nil)
	require.NoError(t, err)
	defer ws.CloseNow()
	err = ws.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.2","input":[{"type":"message","role":"user","content":"hello"},{"type":"reasoning","encrypted_content":"old"}]}`))
	require.NoError(t, err)
	for {
		_, msg, readErr := ws.Read(ctx)
		require.NoError(t, readErr)
		typ := gjson.GetBytes(msg, "type").String()
		if typ == "error" || typ == "response.failed" {
			break
		}
		require.NotEqual(t, "response.completed", typ, "must not regenerate a success")
	}
	select {
	case usage := <-upstream.usageLogs:
		require.EqualValues(t, 31, usage.InputTokens)
		require.EqualValues(t, 7, usage.OutputTokens)
	case <-ctx.Done():
		t.Fatal("the metered failed turn was not settled")
	}
	require.Equal(t, []int64{1}, upstream.accountHits())
	require.Empty(t, upstream.usageLogs)
}

func TestQuyaCompositeDelegatedOAuth429StaysWithEligibleOpenAIKeys(t *testing.T) {
	for _, path := range []string{"/v1/responses", "/v1/chat/completions", "/v1/messages"} {
		for _, allowEligible := range []bool{true, false} {
			suffix := "/all_keys_restricted"
			if allowEligible {
				suffix = "/eligible_keys"
			}
			t.Run(path+suffix, func(t *testing.T) {
				var accounts []*service.Account
				for i := 0; i < 10; i++ {
					id := int64(45601 + i)
					a := poolKimiAccount(id, 41011, i)
					a.Platform = service.PlatformOpenAI
					a.Credentials = map[string]any{"api_key": "example", "base_url": "https://example.test", "model_mapping": map[string]any{"gpt-5.2": "gpt-5.2"}}
					if i <= 1 {
						a.Type = service.AccountTypeOAuth
						a.Credentials["access_token"] = "fixture-token"
						a.Credentials["expires_at"] = time.Now().Add(time.Hour).Format(time.RFC3339)
						a.Extra = map[string]any{"openai_oauth_429_retry_enabled": false, "openai_oauth_429_api_key_fallback_enabled": true}
					}
					if i == 2 {
						a = poolAnthropicAccount(id, 41011, i)
						a.Credentials["model_mapping"] = map[string]any{"gpt-5.2": "gpt-5.2"}
					}
					if i == 3 {
						a.AccountGroups = []service.AccountGroup{{AccountID: id, GroupID: 94111}}
					}
					switch i {
					case 4:
						a.Extra = map[string]any{"openai_disable_sync": true}
					case 5:
						if path == "/v1/responses" {
							a.Extra = map[string]any{"openai_inbound_capabilities": []string{"messages"}}
						} else {
							a.Extra = map[string]any{"openai_responses_only": true}
						}
					case 6:
						a.Extra = map[string]any{"codex_cli_only": true}
					}
					if i >= 7 && !allowEligible {
						continue
					}
					accounts = append(accounts, a)
				}
				h := newCompositePoolMessagesHarness(t, accounts)
				h.group.AllowMessagesDispatch = true
				h.openAIUpstream.respond = func(_ compositePoolUpstreamCall, _ int) *http.Response {
					return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(oauth429TestBody))}
				}
				var body string
				switch path {
				case "/v1/responses":
					body = poolResponsesBody()
				case "/v1/chat/completions":
					body = poolChatCompletionsBody()
				default:
					body = poolMessagesBody()
				}
				c, rec := h.newRequest(t, path, strings.ReplaceAll(body, "my-model", "gpt-5.2"), service.PlatformAnthropic, service.PlatformOpenAI)
				switch path {
				case "/v1/responses":
					h.handler.Responses(c)
				case "/v1/chat/completions":
					h.handler.ChatCompletions(c)
				default:
					h.handler.Messages(c)
				}
				var ids []int64
				for _, call := range h.openAIUpstream.snapshot() {
					ids = append(ids, call.AccountID)
				}
				want := []int64{45601}
				if allowEligible {
					want = append(want, 45608, 45609)
				}
				require.Equal(t, want, ids, rec.Body.String())
				require.GreaterOrEqual(t, rec.Code, 400)
				require.Less(t, rec.Code, 600)
				require.Empty(t, h.gwUpstream.snapshot())
				require.Empty(t, h.usageRepo.snapshot())
			})
		}
	}
}

func TestQuyaMixedProviderIgnoresOpenAIAccountRestrictions(t *testing.T) {
	// Non-OpenAI providers may retain unrelated extra metadata imported from
	// OpenAI. Their existing delegations must not inherit its wire policy.
	const id = 45671
	a := poolKimiAccount(id, 41011, 0)
	a.Extra = map[string]any{"openai_inbound_capabilities": []string{"messages"}, "openai_disable_sync": true}
	h := newCompositePoolMessagesHarness(t, []*service.Account{a})
	h.openAIUpstream.respond = func(compositePoolUpstreamCall, int) *http.Response { return chatCompletionsOKResponse("kimi-k3", 6, 2) }
	c, rec := h.newRequest(t, "/v1/chat/completions", poolChatCompletionsBody(), service.PlatformAnthropic, service.PlatformKimi)
	h.handler.ChatCompletions(c)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, h.openAIUpstream.snapshot(), 1)
	require.EqualValues(t, id, h.openAIUpstream.snapshot()[0].AccountID)
	require.Len(t, h.usageRepo.snapshot(), 1)
}
