package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

func TestQuyaWSV2EncryptedFailureAccountingAndRecovery(t *testing.T) {
	bare := `{"type":"error","error":{"code":"invalid_encrypted_content","message":"Encrypted function output content could not be decrypted or decoded."}}`
	failed := `{"type":"response.failed","response":{"id":"resp_rejected","model":"gpt-5.3-codex","status":"failed","error":{"code":"invalid_encrypted_content","message":"bad ciphertext"}%s}}`
	completed := `{"type":"response.completed","response":{"id":"resp_recovered","model":"gpt-5.3-codex","status":"completed","usage":{"input_tokens":10,"output_tokens":2},"output":` + openAIWSTestTextOutput + `}}`
	measured := fmt.Sprintf(failed, `,"usage":{"input_tokens":20,"output_tokens":3}`)
	for _, tc := range []struct {
		name, first string
		attempts    int32
		input       int
		images      int
		wantError   bool
	}{
		{"failed before work", fmt.Sprintf(failed, ""), 2, 10, 0, false},
		{"bare usage", strings.Replace(bare, `"type":"error"`, `"type":"error","usage":{"input_tokens":20,"output_tokens":3}`, 1), 1, 20, 0, true},
		{"failed usage", measured, 1, 20, 0, true},
		{"failed text snapshot", fmt.Sprintf(failed, `,"output":[{"id":"msg_partial","type":"message","role":"assistant","content":[{"type":"output_text","text":"partial answer","annotations":[]}]}]`), 1, 0, 0, true},
		{"failed image snapshot", fmt.Sprintf(failed, `,"output":[{"id":"img_partial","type":"image_generation_call","status":"completed","result":"aW1hZ2U="}]`), 1, 0, 1, true},
		{"concatenated measured failure", bare + measured, 1, 20, 0, true},
		{"concatenated success", bare + completed, 1, 10, 0, false},
	} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", tc.name, stream), func(t *testing.T) {
				gin.SetMode(gin.TestMode)
				var attempts atomic.Int32
				upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					attempt := attempts.Add(1)
					conn, err := upgrader.Upgrade(w, r, nil)
					if err != nil {
						t.Errorf("upgrade websocket: %v", err)
						return
					}
					defer func() { _ = conn.Close() }()
					if _, _, err := conn.ReadMessage(); err != nil {
						t.Errorf("read response.create: %v", err)
						return
					}
					message := tc.first
					if attempt > 1 {
						message = completed
					}
					if err := conn.WriteMessage(websocket.TextMessage, []byte(message)); err != nil {
						t.Errorf("write upstream event: %v", err)
					}
				}))
				defer server.Close()
				cfg := &config.Config{}
				cfg.Security.URLAllowlist.AllowInsecureHTTP = true
				cfg.Gateway.OpenAIWS.Enabled = true
				cfg.Gateway.OpenAIWS.APIKeyEnabled = true
				cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
				svc := &OpenAIGatewayService{cfg: cfg, openaiWSResolver: NewOpenAIWSProtocolResolver(cfg), toolCorrector: NewCodexToolCorrector()}
				account := &Account{ID: 901, Name: "synthetic-ws", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
					Credentials: map[string]any{"api_key": "synthetic-test-key", "base_url": server.URL},
					Extra:       map[string]any{"responses_websockets_v2_enabled": true}}
				downstream := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(downstream)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
				body := []byte(fmt.Sprintf(`{"model":"gpt-5.3-codex","stream":%t,"input":[{"type":"reasoning","encrypted_content":"synthetic-opaque"},{"type":"message","role":"user","content":[{"type":"input_text","text":"continue"}]}]}`, stream))
				result, err := svc.Forward(context.Background(), c, account, body)
				if tc.wantError {
					require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
					require.Contains(t, downstream.Body.String(), "invalid_encrypted_content")
				} else {
					require.NoError(t, err)
					require.NotContains(t, downstream.Body.String(), "invalid_encrypted_content")
				}
				require.NotNil(t, result)
				require.Equal(t, tc.input, result.Usage.InputTokens)
				require.Equal(t, tc.images, result.ImageCount)
				require.Equal(t, tc.attempts, attempts.Load())
				_, bound := svc.getOpenAIWSStateStore().GetResponseConn("resp_rejected")
				require.False(t, bound, "failed response IDs must not become successful continuation anchors")
			})
		}
	}
}
