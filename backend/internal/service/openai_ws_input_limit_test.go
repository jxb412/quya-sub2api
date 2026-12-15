package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIWSInputLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const completed = `{"type":"response.completed","response":{"id":"resp_parent","model":"gpt-5.1","output":[],"usage":{"input_tokens":64,"output_tokens":0}}}`
	const prefix = `{"type":"response.create","model":"gpt-5.1","input":[{"role":"user","content":"`
	const oversized = 256
	for _, mode := range []string{OpenAIWSIngressModeCtxPool, OpenAIWSIngressModeHTTPBridge, OpenAIWSIngressModePassthrough} {
		for _, turn := range []string{"first", "followup"} {
			t.Run(mode+"/"+turn, func(t *testing.T) {
				cfg := newWSFailLoudTestConfig()
				cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
				account := passthroughLifecycleAccount()
				account.Extra["openai_apikey_responses_websockets_v2_mode"] = mode
				account.Extra[OpenAIInputLimitEnabledExtraKey] = true
				account.Extra[OpenAIMaxInputTokensExtraKey] = 100
				bridge := &httpUpstreamRecorder{resp: &http.Response{
					StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}},
					Body: io.NopCloser(strings.NewReader("data: " + completed + "\n\n")),
				}}
				capture := &openAIWSCaptureConn{events: [][]byte{[]byte(completed)}}
				stream := newStagedPassthroughConn()
				dialer := &openAIWSQueueDialer{conns: []openAIWSClientConn{capture}}
				if mode == OpenAIWSIngressModePassthrough {
					dialer.conns = []openAIWSClientConn{stream}
				}
				pool := newOpenAIWSConnPool(cfg)
				pool.setClientDialerForTest(dialer)
				t.Cleanup(pool.Close)
				svc := &OpenAIGatewayService{
					cfg: cfg, httpUpstream: bridge, cache: &stubGatewayCache{},
					openaiWSResolver: NewOpenAIWSProtocolResolver(cfg), toolCorrector: NewCodexToolCorrector(),
					openaiWSPool: pool, openaiWSPassthroughDialer: dialer,
				}
				server, serverErr := startWSIngressTestServer(t, svc, account)
				size := oversized
				if turn == "followup" {
					size = 64
				}
				first := prefix + strings.Repeat(" alpha", size) + `"}]}`
				client := dialPassthroughLifecycleClientWithPayload(t, server, first)
				defer func() { _ = client.CloseNow() }()
				var wantDials, wantHTTP, wantPooledWrites int
				if turn == "followup" {
					nextSize := 64 // Only the combined history exceeds the limit.
					switch mode {
					case OpenAIWSIngressModeHTTPBridge:
						wantHTTP = 1
					case OpenAIWSIngressModeCtxPool:
						wantDials, wantPooledWrites = 1, 1
					case OpenAIWSIngressModePassthrough:
						wantDials = 1
						requirePassthroughUpstreamWrite(t, stream, 3*time.Second)
						stream.Send(completed)
						nextSize = oversized // Passthrough has no local parent history.
					}
					event, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
					require.NoError(t, err)
					require.Equal(t, "response.completed", gjson.GetBytes(event, "type").String(), "%s", event)
					next := prefix + strings.Repeat(" beta", nextSize) + `"}],"previous_response_id":"resp_parent"}`
					ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
					defer cancel()
					require.NoError(t, client.Write(ctx, coderws.MessageBinary, []byte(next)))
				}
				event, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
				require.NoError(t, err)
				require.Equal(t, "error", gjson.GetBytes(event, "type").String(), "%s", event)
				require.EqualValues(t, http.StatusBadRequest, gjson.GetBytes(event, "status").Int())
				require.Equal(t, "context_length_exceeded", gjson.GetBytes(event, "error.code").String())
				require.Equal(t, "invalid_request_error", gjson.GetBytes(event, "error.type").String())
				require.Contains(t, gjson.GetBytes(event, "error.message").String(), "100")
				_ = client.CloseNow()
				select {
				case err := <-serverErr:
					require.ErrorIs(t, err, ErrOpenAILocalInputLimit)
					var closeErr *OpenAIWSClientCloseError
					require.ErrorAs(t, err, &closeErr)
					require.Equal(t, coderws.StatusPolicyViolation, closeErr.StatusCode())
				case <-time.After(5 * time.Second):
					t.Fatal("server did not reject the oversized websocket turn")
				}
				require.Equal(t, wantDials, dialer.DialCount())
				require.Len(t, bridge.requests, wantHTTP)
				require.Empty(t, stream.writes)
				capture.mu.Lock()
				defer capture.mu.Unlock()
				require.Len(t, capture.writes, wantPooledWrites)
			})
		}
	}
}
