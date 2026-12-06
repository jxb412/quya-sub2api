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
	"github.com/tidwall/gjson"
)

// 2026-12-06: an encrypted-history failure after an image was generated must
// preserve its image pricing metadata rather than using the text model's price.
func TestQuyaEncryptedWSFailedImageRetainsBillingMetadata(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			var attempts atomic.Int32
			upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					t.Errorf("upgrade local websocket: %v", err)
					return
				}
				defer func() { _ = conn.Close() }()
				if _, _, err := conn.ReadMessage(); err != nil {
					t.Errorf("read response.create: %v", err)
					return
				}
				err = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.failed","response":{"id":"resp_failed_image","model":"gpt-5.3-codex","status":"failed","error":{"code":"invalid_encrypted_content","message":"bad ciphertext"},"usage":{"input_tokens":20,"output_tokens":3},"output":[{"id":"img_complete","type":"image_generation_call","status":"completed","size":"2048x1152","result":"aW1hZ2U="}]}}`))
				if err != nil {
					t.Errorf("write upstream failure: %v", err)
				}
			}))
			defer server.Close()
			cfg := &config.Config{}
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			cfg.Gateway.OpenAIWS.Enabled = true
			cfg.Gateway.OpenAIWS.APIKeyEnabled = true
			cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
			svc := &OpenAIGatewayService{cfg: cfg, openaiWSResolver: NewOpenAIWSProtocolResolver(cfg), toolCorrector: NewCodexToolCorrector()}
			account := &Account{ID: 904, Name: "synthetic-ws-review", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
				Credentials: map[string]any{"api_key": "synthetic-test-key", "base_url": server.URL},
				Extra:       map[string]any{"responses_websockets_v2_enabled": true}}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			body := []byte(fmt.Sprintf(`{"model":"gpt-5.3-codex","stream":%t,"tools":[{"type":"image_generation","model":"gpt-image-2","size":"2048x1152"}],"input":[{"type":"reasoning","encrypted_content":"synthetic-opaque"},{"role":"user","content":"create an image"}]}`, stream))
			result, err := svc.Forward(context.Background(), c, account, body)
			require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
			require.NotNil(t, result)
			require.Equal(t, int32(1), attempts.Load())
			require.Equal(t, 1, result.ImageCount)
			require.Equal(t, "gpt-image-2", result.BillingModel)
			require.Equal(t, "2K", result.ImageSize)
			require.Equal(t, "2048x1152", result.ImageInputSize)
			require.Equal(t, []string{"2048x1152"}, result.ImageOutputSizes)
			require.Equal(t, 20, result.Usage.InputTokens)
		})
	}
}

func TestQuyaEncryptedWSSyncFailureReturnsReceivedOutput(t *testing.T) {
	for _, tc := range []struct {
		name, event, path, want string
		images                  int
		partialTool             bool
	}{
		{"text", `{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_text","delta":"already received text"}`, "output.0.content.0.text", "already received text", 0, false},
		{"image", `{"type":"response.output_item.done","output_index":0,"item":{"id":"img_done","type":"image_generation_call","status":"completed","result":"aW1hZ2U="}}`, "output.0.result", "aW1hZ2U=", 1, false},
		{"tool", `{"type":"response.output_item.done","output_index":0,"item":{"id":"fc_done","type":"function_call","status":"completed","call_id":"call_keep","name":"lookup","arguments":"{}"}}`, "output.0.call_id", "call_keep", 0, false},
		{"partial tool", `{"type":"response.output_item.added","output_index":0,"item":{"id":"fc_partial","type":"function_call","status":"in_progress","call_id":"call_partial","name":"lookup","arguments":"{"}}`, "", "", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var attempts atomic.Int32
			upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					t.Errorf("upgrade local websocket: %v", err)
					return
				}
				defer func() { _ = conn.Close() }()
				if _, _, err := conn.ReadMessage(); err != nil {
					t.Errorf("read request: %v", err)
					return
				}
				for _, event := range []string{
					`{"type":"response.created","response":{"id":"resp_partial","model":"gpt-5.3-codex","status":"in_progress"}}`,
					tc.event,
					`{"type":"error","error":{"code":"invalid_encrypted_content","message":"bad ciphertext"},"usage":{"input_tokens":20,"output_tokens":3,"output_tokens_details":{"reasoning_tokens":2}}}`,
				} {
					if err := conn.WriteMessage(websocket.TextMessage, []byte(event)); err != nil {
						t.Errorf("write upstream event: %v", err)
						return
					}
				}
			}))
			defer server.Close()
			cfg := &config.Config{}
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			cfg.Gateway.OpenAIWS.Enabled = true
			cfg.Gateway.OpenAIWS.APIKeyEnabled = true
			cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
			svc := &OpenAIGatewayService{cfg: cfg, openaiWSResolver: NewOpenAIWSProtocolResolver(cfg), toolCorrector: NewCodexToolCorrector()}
			account := &Account{ID: 905, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
				Credentials: map[string]any{"api_key": "synthetic-test-key", "base_url": server.URL},
				Extra:       map[string]any{"responses_websockets_v2_enabled": true}}
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			result, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-5.3-codex","stream":false,"tools":[{"type":"image_generation","model":"gpt-image-2","size":"2048x1152"}],"input":[{"role":"user","content":"continue"}]}`))
			require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
			require.NotNil(t, result)
			require.Equal(t, int32(1), attempts.Load())
			require.Equal(t, tc.images, result.ImageCount)
			require.Equal(t, 20, result.Usage.InputTokens)
			payload := recorder.Body.String()
			require.True(t, gjson.Valid(payload))
			require.Equal(t, "invalid_encrypted_content", gjson.Get(payload, "error.code").String())
			if tc.partialTool {
				require.Equal(t, http.StatusBadRequest, recorder.Code)
				require.False(t, gjson.Get(payload, "output").Exists(), "unfinished tool arguments must not become executable output")
			} else {
				require.Equal(t, http.StatusOK, recorder.Code)
				require.Equal(t, "incomplete", gjson.Get(payload, "status").String())
				require.Equal(t, tc.want, gjson.Get(payload, tc.path).String())
				require.Equal(t, int64(2), gjson.Get(payload, "usage.output_tokens_details.reasoning_tokens").Int())
			}
			_, bound := svc.getOpenAIWSStateStore().GetResponseConn("resp_partial")
			require.False(t, bound)
		})
	}
}

func TestQuyaEncryptedWSSyncOutputBoundsAndTerminalMerge(t *testing.T) {
	t.Run("byte bounded and no event-count truncation", func(t *testing.T) {
		buffer := &openAIWSEncryptedSyncOutput{limit: 128 << 10}
		for i := 0; i < 600; i++ {
			buffer.add("response.output_text.delta", []byte(`{"type":"response.output_text.delta","output_index":0,"item_id":"msg_long","delta":"x"}`))
		}
		recovered, ok := buffer.recover([]byte(`{"type":"error","error":{"code":"invalid_encrypted_content"}}`), "gpt-5", nil)
		require.True(t, ok)
		require.Equal(t, strings.Repeat("x", 600), gjson.GetBytes(recovered, "output.0.content.0.text").String())
		before := buffer.frames.Len()
		buffer.add("response.output_text.delta", []byte(`{"type":"response.output_text.delta","delta":"`+strings.Repeat("y", 128<<10)+`"}`))
		require.True(t, buffer.truncated)
		require.Equal(t, before, buffer.frames.Len())
		require.LessOrEqual(t, int64(buffer.frames.Len()), buffer.limit)
	})
	t.Run("partial terminal keeps previous text and actual usage fields", func(t *testing.T) {
		buffer := &openAIWSEncryptedSyncOutput{limit: 4096}
		buffer.add("response.output_text.delta", []byte(`{"type":"response.output_text.delta","output_index":0,"item_id":"msg_keep","delta":"keep previous text"}`))
		terminal := []byte(`{"type":"response.failed","response":{"id":"resp_failed","status":"failed","error":{"code":"invalid_encrypted_content"},"output":[{"type":"reasoning","id":"rs_tail","summary":[]}],"usage":{"input_tokens":20,"output_tokens":3,"output_tokens_details":{"reasoning_tokens":2}}}}`)
		recovered, ok := buffer.recover(terminal, "gpt-5", &OpenAIUsage{InputTokens: 20, OutputTokens: 3})
		require.True(t, ok)
		require.Equal(t, "failed", gjson.GetBytes(recovered, "status").String())
		require.Equal(t, "keep previous text", gjson.GetBytes(recovered, "output.0.content.0.text").String())
		require.Equal(t, "rs_tail", gjson.GetBytes(recovered, "output.1.id").String())
		require.Equal(t, int64(2), gjson.GetBytes(recovered, "usage.output_tokens_details.reasoning_tokens").Int())
	})
	t.Run("same call identity never becomes two executable calls", func(t *testing.T) {
		buffer := &openAIWSEncryptedSyncOutput{limit: 4096}
		buffer.add("response.output_item.done", []byte(`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","name":"lookup","call_id":"call_same","arguments":"{}","status":"completed"}}`))
		terminal := []byte(`{"type":"response.failed","response":{"status":"failed","error":{"code":"invalid_encrypted_content"},"output":[{"status":"in_progress","arguments":"","call_id":"call_same","name":"lookup","type":"function_call"}]}}`)
		recovered, ok := buffer.recover(terminal, "gpt-5", nil)
		require.True(t, ok)
		require.Equal(t, int64(1), gjson.GetBytes(recovered, "output.#").Int())
		require.Equal(t, "{}", gjson.GetBytes(recovered, "output.0.arguments").String())
	})
	t.Run("failed snapshot cannot shorten real completed text", func(t *testing.T) {
		buffer := &openAIWSEncryptedSyncOutput{limit: 4096}
		buffer.add("response.output_item.done", []byte(`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_done","role":"assistant","status":"completed","content":[{"type":"output_text","text":"full completed result"}]}}`))
		terminal := []byte(`{"type":"response.failed","response":{"status":"failed","error":{"code":"invalid_encrypted_content"},"output":[{"type":"message","id":"msg_done","role":"assistant","status":"in_progress","content":[{"type":"output_text","text":"full"}]}]}}`)
		recovered, ok := buffer.recover(terminal, "gpt-5", nil)
		require.True(t, ok)
		require.Equal(t, "full completed result", gjson.GetBytes(recovered, "output.0.content.0.text").String())
	})
	t.Run("tool snapshot missing completion cannot replace real done", func(t *testing.T) {
		buffer := &openAIWSEncryptedSyncOutput{limit: 4096}
		buffer.add("response.output_item.done", []byte(`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_done","name":"lookup","call_id":"call_done","arguments":"{\"real\":true}","status":"completed"}}`))
		terminal := []byte(`{"type":"response.failed","response":{"status":"failed","error":{"code":"invalid_encrypted_content"},"output":[{"type":"function_call","id":"fc_done","call_id":"call_done","name":"lookup","arguments":"{}"}]}}`)
		recovered, ok := buffer.recover(terminal, "gpt-5", nil)
		require.True(t, ok)
		require.Equal(t, `{"real":true}`, gjson.GetBytes(recovered, "output.0.arguments").String())
	})
	t.Run("explicit complete snapshot may extend partial text", func(t *testing.T) {
		buffer := &openAIWSEncryptedSyncOutput{limit: 4096}
		buffer.add("response.output_text.delta", []byte(`{"type":"response.output_text.delta","output_index":0,"item_id":"msg_partial","delta":"start"}`))
		terminal := []byte(`{"type":"response.failed","response":{"status":"failed","error":{"code":"invalid_encrypted_content"},"output":[{"type":"message","id":"msg_partial","role":"assistant","status":"completed","content":[{"type":"output_text","text":"start plus remaining text"}]}]}}`)
		recovered, ok := buffer.recover(terminal, "gpt-5", nil)
		require.True(t, ok)
		require.Equal(t, "start plus remaining text", gjson.GetBytes(recovered, "output.0.content.0.text").String())
	})
}
