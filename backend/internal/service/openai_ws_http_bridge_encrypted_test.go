package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestQuyaWSHTTPBridgeEncryptedFailurePreservesUsageAndScope(t *testing.T) {
	bare := `{"type":"error","error":{"code":"invalid_encrypted_content","message":"bad ciphertext"}}`
	failed := `{"type":"response.failed","response":{"id":"resp_rejected","model":"gpt-5","status":"failed","error":{"code":"invalid_encrypted_content","message":"bad ciphertext"}%s}}`
	sse := func(messages ...string) string { return "data: " + strings.Join(messages, "\n\ndata: ") + "\n\n" }
	for _, tc := range []struct {
		name, body string
		status     int
		input      int
		images     int
		wantError  bool
	}{
		{"http usage", `{"error":{"code":"invalid_encrypted_content","message":"bad ciphertext"},"usage":{"input_tokens":20,"output_tokens":3}}`, 400, 20, 0, true},
		{"http image", fmt.Sprintf(failed, `,"output":[{"type":"image_generation_call","id":"img_ready","status":"completed","result":"aW1hZ2U="}]`), 400, 0, 1, true},
		{"sse bare error", sse(bare), 200, 0, 0, true},
		{"sse measured failed", sse(bare, fmt.Sprintf(failed, `,"usage":{"input_tokens":20,"output_tokens":3}`)), 200, 20, 0, true},
		{"sse failed image", sse(fmt.Sprintf(failed, `,"output":[{"type":"image_generation_call","id":"img_ready","status":"completed","result":"aW1hZ2U="}]`)), 200, 0, 1, true},
		{"superseded bare error", sse(bare, `{"type":"response.completed","response":{"id":"resp_ok","status":"completed","model":"gpt-5","usage":{"input_tokens":10,"output_tokens":2},"output":`+openAIWSTestTextOutput+`}}`), 200, 10, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: tc.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tc.body))}}
			svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
			account := &Account{ID: 902, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1}
			payload := []byte(`{"type":"response.create","model":"gpt-5","input":[{"type":"reasoning","encrypted_content":"synthetic-retained"},{"type":"message","role":"user","content":"continue"}]}`)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
			var downstream strings.Builder
			result, err := svc.proxyOpenAIWSHTTPBridgeTurn(context.Background(), c, account, "synthetic-token", payload, len(payload), "gpt-5", "gpt-image", "1024x1024", "", "", 1, nil, func(message []byte) error {
				_, _ = downstream.Write(message)
				return nil
			})
			if tc.wantError {
				require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
				var failover *UpstreamFailoverError
				require.NotErrorAs(t, err, &failover, "encrypted bridge failures must never become account failover")
				if tc.name == "http image" {
					require.Equal(t, int64(http.StatusBadRequest), gjson.Get(downstream.String(), "status").Int(), "preserve the existing HTTP bridge error envelope")
				} else {
					require.Contains(t, downstream.String(), "bad ciphertext")
				}
			} else {
				require.NoError(t, err)
				require.NotContains(t, downstream.String(), "bad ciphertext")
			}
			require.NotNil(t, result)
			require.Equal(t, tc.input, result.Usage.InputTokens)
			require.Equal(t, tc.images, result.ImageCount)
			require.Contains(t, string(upstream.lastBody), "synthetic-retained", "bridge classification must not rewrite rejected history")
			if tc.wantError {
				require.False(t, result.SucceededForScheduling())
			}
			require.Equal(t, tc.name == "sse measured failed" || tc.name == "sse failed image", openAIWSHTTPBridgeEncryptedTerminalDelivered(err), "only an explicit failed terminal preserves the bridge next-turn lifecycle")
		})
	}
}

func TestQuyaWSHTTPBridgeEncryptedTerminalKeepsClientSession(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{}
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.APIKeyEnabled = true
	cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
	cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
	cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
	cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3
	upstream := &httpUpstreamRecorder{}
	for _, payload := range []string{
		`{"type":"response.failed","response":{"id":"resp_rejected","status":"failed","error":{"code":"invalid_encrypted_content","message":"bad ciphertext"},"usage":{"input_tokens":2,"output_tokens":0}}}`,
		`{"type":"response.completed","response":{"id":"resp_next","status":"completed","output":[],"usage":{"input_tokens":3,"output_tokens":1}}}`,
	} {
		upstream.responses = append(upstream.responses, &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("data: " + payload + "\n\n"))})
	}
	svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, cache: &stubGatewayCache{}, openaiWSResolver: NewOpenAIWSProtocolResolver(cfg), toolCorrector: NewCodexToolCorrector()}
	account := &Account{ID: 903, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1,
		Credentials: map[string]any{"api_key": "synthetic-test-token"}, Extra: map[string]any{"openai_apikey_responses_websockets_v2_mode": OpenAIWSIngressModeHTTPBridge}}
	serverErrors := make(chan error, 1)
	turnErrors := make(chan error, 2)
	hooks := &OpenAIWSIngressHooks{AfterTurn: func(_ int, _ *OpenAIForwardResult, err error) { turnErrors <- err }}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			serverErrors <- err
			return
		}
		defer func() { _ = conn.CloseNow() }()
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		_, first, err := conn.Read(ctx)
		if err != nil {
			serverErrors <- err
			return
		}
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = r
		serverErrors <- svc.ProxyResponsesWebSocketFromClient(ctx, c, conn, account, "synthetic-test-token", first, hooks)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	require.NoError(t, err)
	defer func() { _ = conn.CloseNow() }()
	for _, expected := range []string{"response.failed", "response.completed"} {
		require.NoError(t, conn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5","input":"continue"}`)))
		_, event, err := conn.Read(ctx)
		require.NoError(t, err)
		require.Equal(t, expected, gjson.GetBytes(event, "type").String())
	}
	_ = conn.Close(coderws.StatusNormalClosure, "done")
	select {
	case err := <-serverErrors:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("bridge closed or stalled before the next client turn")
	}
	require.ErrorIs(t, <-turnErrors, ErrOpenAIInvalidEncryptedContent, "accounting hook must see request-scoped failure")
	require.NoError(t, <-turnErrors)
	require.Len(t, upstream.requests, 2, "one upstream dispatch per client turn; no implicit retry")
}
