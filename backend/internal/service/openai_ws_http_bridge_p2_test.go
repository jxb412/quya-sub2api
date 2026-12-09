package service

import (
	"context"
	"errors"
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

func TestOpenAIWSHTTPBridgeRejectsUnresolvedPreviousResponseID(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, tc := range []struct {
		name         string
		priorPayload string
		terminal     string
		responseID   string
	}{
		{name: "fresh_connection"},
		{name: "mismatching_parent", priorPayload: `{"input":[{"role":"user","content":"first"}]}`, terminal: "response.completed", responseID: "resp_other"},
		{name: "empty_history", priorPayload: `{}`, terminal: "response.completed", responseID: "resp_parent"},
		{name: "missing_response_id", priorPayload: `{"input":[{"role":"user","content":"first"}]}`, terminal: "response.completed"},
		{name: "failed_parent", priorPayload: `{"input":[{"role":"user","content":"first"}]}`, terminal: "response.failed", responseID: "resp_parent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := &httpUpstreamRecorder{}
			if tc.priorPayload != "" {
				body := fmt.Sprintf("data: {\"type\":%q,\"response\":{\"id\":%q,\"output\":[]}}\n\n", tc.terminal, tc.responseID)
				if tc.terminal == "response.failed" {
					body = `data: {"type":"response.failed","response":{"id":"resp_parent","output":[],"error":{"type":"invalid_request_error","code":"invalid_value","message":"invalid input"}}}` + "\n\n"
				}
				upstream.responses = append(upstream.responses, &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body))})
			}
			upstream.responses = append(upstream.responses, &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_should_not_post\",\"output\":[]}}\n\n"))})
			cfg := &config.Config{}
			cfg.Gateway.OpenAIWS.Enabled = true
			cfg.Gateway.OpenAIWS.APIKeyEnabled = true
			cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
			cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
			cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
			cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3
			svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, cache: &stubGatewayCache{}, openaiWSResolver: NewOpenAIWSProtocolResolver(cfg)}
			account := &Account{
				ID: 9005, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
				Credentials: map[string]any{"api_key": "sk-test"},
				Extra:       map[string]any{"openai_apikey_responses_websockets_v2_mode": OpenAIWSIngressModeHTTPBridge},
				Status:      StatusActive, Schedulable: true, Concurrency: 1,
			}
			errCh := make(chan error, 1)
			wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := coderws.Accept(w, r, nil)
				if err != nil {
					errCh <- err
					return
				}
				defer func() { _ = conn.CloseNow() }()
				readCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
				_, firstMessage, err := conn.Read(readCtx)
				cancel()
				if err != nil {
					errCh <- err
					return
				}
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = r.Clone(r.Context())
				proxyErr := svc.ProxyResponsesWebSocketFromClient(r.Context(), c, conn, account, "sk-test", firstMessage, nil)
				var closeErr *OpenAIWSClientCloseError
				if errors.As(proxyErr, &closeErr) {
					_ = conn.Close(closeErr.StatusCode(), closeErr.Reason())
				}
				errCh <- proxyErr
			}))
			defer wsServer.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			client, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(wsServer.URL, "http"), nil)
			require.NoError(t, err)
			defer func() { _ = client.CloseNow() }()
			priorTurns := 0
			if tc.priorPayload != "" {
				priorTurns = 1
				priorFrame := `{"type":"response.create","model":"gpt-6.1-sol",` + strings.TrimPrefix(tc.priorPayload, "{")
				if tc.priorPayload == `{}` {
					priorFrame = `{"type":"response.create","model":"gpt-6.1-sol"}`
				}
				require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(priorFrame)))
				_, event, err := client.Read(ctx)
				require.NoError(t, err)
				require.Equal(t, tc.terminal, gjson.GetBytes(event, "type").String())
			}
			require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-6.1-sol","previous_response_id":"resp_parent","input":[{"role":"user","content":"delta needing parent"}]}`)))
			_, event, readErr := client.Read(ctx)
			require.Equal(t, coderws.StatusPolicyViolation, coderws.CloseStatus(readErr), "unresolved parent must fail closed, received: %s", event)
			require.Contains(t, readErr.Error(), "previous_response_id")
			require.Contains(t, readErr.Error(), "full input")
			select {
			case proxyErr := <-errCh:
				var closeErr *OpenAIWSClientCloseError
				require.ErrorAs(t, proxyErr, &closeErr)
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for websocket bridge rejection")
			}
			require.Len(t, upstream.bodies, priorTurns, "never POST a delta whose parent cannot be reconstructed")
		})
	}

	t.Run("bound_apikey_cross_connection_turn1_allowed_but_store_false_rejected", func(t *testing.T) {
		upstream := &httpUpstreamRecorder{}
		complete := func(id, output string) *http.Response {
			body := fmt.Sprintf("data: {\"type\":\"response.completed\",\"response\":{\"id\":%q,\"output\":%s}}\n\n", id, output)
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body))}
		}
		cfg := &config.Config{}
		cfg.Gateway.OpenAIWS.Enabled = true
		cfg.Gateway.OpenAIWS.APIKeyEnabled = true
		cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
		cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
		cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
		cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3
		svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, cache: &stubGatewayCache{}, openaiWSResolver: NewOpenAIWSProtocolResolver(cfg)}
		account := &Account{
			ID: 9006, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
			Credentials: map[string]any{"api_key": "sk-test"},
			Extra:       map[string]any{"openai_apikey_responses_websockets_v2_mode": OpenAIWSIngressModeHTTPBridge},
			Status:      StatusActive, Schedulable: true, Concurrency: 1,
		}
		require.NoError(t, svc.getOpenAIWSStateStore().BindResponseAccount(context.Background(), 0, "resp_bound", account.ID, time.Hour))

		var lastProxyErr error
		runTurns := func(frames ...string) (int, coderws.StatusCode) {
			serverErr := make(chan error, 1)
			wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := coderws.Accept(w, r, nil)
				if err != nil {
					serverErr <- err
					return
				}
				defer func() { _ = conn.CloseNow() }()
				readCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
				_, firstMessage, err := conn.Read(readCtx)
				cancel()
				if err != nil {
					serverErr <- err
					return
				}
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = r.Clone(r.Context())
				proxyErr := svc.ProxyResponsesWebSocketFromClient(r.Context(), c, conn, account, "sk-test", firstMessage, nil)
				serverErr <- proxyErr
				var closeErr *OpenAIWSClientCloseError
				if errors.As(proxyErr, &closeErr) {
					_ = conn.Close(closeErr.StatusCode(), closeErr.Reason())
				}
			}))
			defer wsServer.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			client, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(wsServer.URL, "http"), nil)
			require.NoError(t, err)
			defer func() {
				_ = client.CloseNow()
				select {
				case lastProxyErr = <-serverErr:
				case <-ctx.Done():
					t.Fatal("server did not finish the bridge turn")
				}
			}()
			for _, frame := range frames {
				require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(frame)))
				_, event, readErr := client.Read(ctx)
				if readErr != nil {
					return len(upstream.bodies), coderws.CloseStatus(readErr)
				}
				require.Equal(t, "response.completed", gjson.GetBytes(event, "type").String())
			}
			_ = client.Close(coderws.StatusNormalClosure, "done")
			return len(upstream.bodies), coderws.StatusNormalClosure
		}

		posts, status := runTurns(`{"type":"response.create","model":"gpt-6.1-sol","store":false,"previous_response_id":"resp_bound","input":[{"role":"user","content":"delta"}]}`)
		require.Equal(t, coderws.StatusPolicyViolation, status)
		require.Zero(t, posts)

		frame := func(parent, text string) string {
			return fmt.Sprintf(`{"type":"response.create","model":"gpt-6.1-sol","previous_response_id":%q,"input":[{"role":"user","content":%q}]}`, parent, text)
		}
		require.NoError(t, svc.getOpenAIWSStateStore().BindResponseAccount(context.Background(), 0, "resp_wrong", account.ID+1, time.Hour))
		posts, status = runTurns(frame("resp_wrong", "wrong binding"))
		require.Equal(t, coderws.StatusPolicyViolation, status)
		require.Zero(t, posts)

		upstream.responses = append(upstream.responses, complete("resp_next", "[]"), complete("resp_second", "[]"))
		posts, status = runTurns(frame("resp_bound", "delta"), frame("resp_next", "second delta"),
			`{"type":"response.create","model":"gpt-6.1-sol","input":[{"type":"function_call_output","call_id":"call_orphan","output":"result"}]}`)
		require.Equal(t, coderws.StatusPolicyViolation, status, "an opaque root cannot supply unreferenced tool history")
		require.Equal(t, 2, posts)
		for i, parent := range []string{"resp_bound", "resp_next"} {
			require.Equal(t, parent, gjson.GetBytes(upstream.bodies[i], "previous_response_id").String())
			require.Len(t, gjson.GetBytes(upstream.bodies[i], "input").Array(), 1, "never prepend a local suffix to its upstream parent")
			require.Equal(t, []string{"delta", "second delta"}[i], gjson.GetBytes(upstream.bodies[i], "input.0.content").String())
		}

		upstream.responses = append(upstream.responses, complete("resp_local", `[{"type":"message","id":"msg_local","role":"assistant","content":[{"type":"output_text","text":"marker 59"}]}]`), complete("resp_final", "[]"))
		posts, status = runTurns(frame("", "first question"), frame("resp_local", "which marker?"))
		require.Equal(t, coderws.StatusNormalClosure, status)
		require.Equal(t, 4, posts)
		local := upstream.bodies[3]
		require.False(t, gjson.GetBytes(local, "previous_response_id").Exists())
		require.Len(t, gjson.GetBytes(local, "input").Array(), 3)
		require.Equal(t, "marker 59", gjson.GetBytes(local, "input.1.content.0.text").String())
		require.Equal(t, "which marker?", gjson.GetBytes(local, "input.2.content").String())

		upstream.responses = append(upstream.responses, complete("resp_remote", "[]"), &http.Response{
			StatusCode: http.StatusTooManyRequests, Header: make(http.Header),
			Body: io.NopCloser(strings.NewReader(`{"error":{"code":"rate_limit_exceeded","message":"Too many requests"}}`)),
		})
		posts, _ = runTurns(frame("resp_bound", "resume"), frame("resp_remote", "rate limited delta"))
		require.Equal(t, 6, posts)
		var failover *UpstreamFailoverError
		require.ErrorAs(t, lastProxyErr, &failover)
		retryPayload, currentTurn := OpenAIWSCurrentTurnRetryPayload(lastProxyErr)
		require.True(t, currentTurn)
		require.Empty(t, retryPayload, "a partial chain must never be eligible for another account")
		require.Equal(t, "resp_remote", gjson.GetBytes(upstream.bodies[5], "previous_response_id").String())
	})
}
