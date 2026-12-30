package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// 2026-12-06: native WS retries must use the shared content-preserving plan,
// and an unrepairable request must not enter the generic reconnect loop.
func TestQuyaEncryptedWSRecoveryPreservesAgentHistory(t *testing.T) {
	for _, tc := range []struct {
		name        string
		ciphertext  string
		keepFailing bool
		attempts    int
	}{
		{"restorable", "c2a-msg-v1:" + base64.StdEncoding.EncodeToString([]byte("original tool detail")), false, 2},
		{"unknown", "opaque-history", false, 2},
		{"bounded", "c2a-msg-v1:" + base64.StdEncoding.EncodeToString([]byte("original tool detail")), true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var requests [][]byte
			upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer func() { _ = conn.Close() }()
				_, body, err := conn.ReadMessage()
				if err != nil {
					return
				}
				mu.Lock()
				requests = append(requests, append([]byte(nil), body...))
				attempt := len(requests)
				mu.Unlock()
				if attempt == 1 || tc.keepFailing {
					_ = conn.WriteJSON(map[string]any{"type": "error", "error": map[string]any{"code": "invalid_encrypted_content", "type": "invalid_request_error", "message": "Encrypted function output content could not be decrypted or decoded."}})
					return
				}
				_ = conn.WriteJSON(map[string]any{"type": "response.completed", "response": map[string]any{"id": "resp_ws_recovered", "status": "completed", "output": json.RawMessage(openAIWSTestTextOutput), "usage": map[string]any{"input_tokens": 2, "output_tokens": 1}}})
			}))
			defer server.Close()
			cfg := &config.Config{}
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			cfg.Gateway.OpenAIWS.Enabled = true
			cfg.Gateway.OpenAIWS.APIKeyEnabled = true
			cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
			svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: &httpUpstreamRecorder{}, openaiWSResolver: NewOpenAIWSProtocolResolver(cfg), toolCorrector: NewCodexToolCorrector()}
			account := &Account{ID: 95, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
				Credentials: map[string]any{"api_key": "test-only", "base_url": server.URL}, Extra: map[string]any{"responses_websockets_v2_enabled": true}}
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			payload, err := json.Marshal(map[string]any{"model": "gpt-5.3-codex", "stream": false, "input": []any{
				map[string]any{"type": "reasoning", "encrypted_content": "retain-unrelated-reasoning"},
				map[string]any{"type": "agent_message", "id": "amsg_preserve", "author": "agent-a", "content": []any{map[string]any{"type": "encrypted_content", "encrypted_content": tc.ciphertext}}},
				map[string]any{"type": "custom_tool_call", "call_id": "call_exec", "name": "exec", "input": "tool input"},
				map[string]any{"type": "custom_tool_call_output", "call_id": "call_exec", "output": []any{map[string]any{"type": "input_text", "text": "tool result"}}},
			}})
			require.NoError(t, err)
			_, err = svc.Forward(context.Background(), c, account, payload)
			if !tc.keepFailing {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
			}
			mu.Lock()
			captured := append([][]byte(nil), requests...)
			mu.Unlock()
			require.Len(t, captured, tc.attempts)
			require.Equal(t, "retain-unrelated-reasoning", gjson.GetBytes(captured[0], "input.0.encrypted_content").String())
			require.Equal(t, tc.ciphertext, gjson.GetBytes(captured[0], "input.1.content.0.encrypted_content").String())
			for _, body := range captured {
				output := gjson.GetBytes(body, `input.#(type=="custom_tool_call_output")`)
				require.Equal(t, "tool result", output.Get("output.0.text").String())
				require.Equal(t, "call_exec", output.Get("call_id").String())
			}
			if tc.attempts == 2 {
				require.Equal(t, 0, summarizeOpenAIEncryptedRequest(captured[1]).CiphertextCount)
				agent := gjson.GetBytes(captured[1], `input.#(type=="agent_message")`)
				if tc.name == "unknown" {
					require.False(t, agent.Exists())
				} else {
					require.Equal(t, "original tool detail", agent.Get("content.0.text").String())
				}
			}
		})
	}
}

// A mixed request does not identify reasoning as the rejected carrier. Its
// cleanup must not cause otherwise valid reasoning to disappear on later turns.
func TestQuyaEncryptedWSLineageRejectsMixedHistory(t *testing.T) {
	for _, tc := range []struct {
		name   string
		extra  string
		marked bool
	}{
		{"reasoning_only", "", true},
		{"agent_mixed", `,{"type":"agent_message","content":[{"type":"encrypted_content","encrypted_content":"opaque-agent"}]}`, false},
		{"tool_mixed", `,{"type":"function_call_output","call_id":"call_1","output":[{"type":"encrypted_content","data":"opaque-tool"}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &OpenAIGatewayService{cfg: &config.Config{}}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			c.Set(openAIWSIngressSessionHashContextKey, "test-session")
			body := []byte(`{"input":[{"type":"reasoning","encrypted_content":"valid-reasoning"}` + tc.extra + `]}`)
			svc.markOpenAIWSInvalidEncryptedContentLineageFromPayload(c, body, "", "test_encrypted_lineage", 1, 1)
			digests := svc.invalidEncryptedContentDigestsForAccount(0, "test-session", 0, 1)
			_, marked := digests[openAIEncryptedContentDigest("valid-reasoning")]
			require.Equal(t, tc.marked, marked)
		})
	}
}
