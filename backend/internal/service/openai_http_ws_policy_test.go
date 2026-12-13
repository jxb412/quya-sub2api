package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const httpWSPolicyResponse = `{"id":"resp_http_ws_policy","object":"response","status":"completed","model":"gpt-6.1-sol","output":[{"id":"msg_policy","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"hello from pool","annotations":[]}]}],"usage":{"input_tokens":12,"output_tokens":7,"total_tokens":19}}`

type httpWSPolicyURLDialer struct {
	inner *httpWSTestDialer
	url   atomic.Value
}

func (d *httpWSPolicyURLDialer) Dial(ctx context.Context, url string, headers http.Header, proxy string) (openAIWSClientConn, int, http.Header, error) {
	d.url.Store(url)
	return d.inner.Dial(ctx, url, headers, proxy)
}

func newHTTPWSPolicyTestService(t *testing.T, baseURL string) (*OpenAIGatewayService, *Account, *httpUpstreamRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	httpRecorder := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(httpWSPolicyResponse)),
	}}
	svc := newOpenAIImageGenerationControlTestService(httpRecorder)
	cfg := svc.cfg
	cfg.Security.URLAllowlist.Enabled = false
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.OAuthEnabled = true
	cfg.Gateway.OpenAIWS.APIKeyEnabled = true
	cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
	cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
	cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 2
	cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 2
	cfg.Gateway.OpenAIWS.QueueLimitPerConn = 2
	cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 5
	cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 5
	cfg.Gateway.OpenAIWS.StickyResponseIDTTLSeconds = 60
	account := newOpenAIImageGenerationControlTestAccount()
	account.Concurrency = 2
	account.Credentials["base_url"] = baseURL
	account.Extra = map[string]any{
		"openai_apikey_responses_websockets_v2_mode": OpenAIWSIngressModeCtxPool,
		"openai_responses_mode":                      "force_responses",
	}
	t.Cleanup(func() { svc.getOpenAIWSConnPool().Close() })
	return svc, account, httpRecorder
}

func newHTTPWSPolicyTestContext(path string) (*gin.Context, *httptest.ResponseRecorder) {
	c, recorder := newOpenAIImageGenerationControlTestContext(true, "ctx-pool-test/1.0")
	c.Request = httptest.NewRequest(http.MethodPost, path, nil)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.Header.Set("session-id", "http-ws-policy-session")
	SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
	return c, recorder
}

func writeHTTPWSPolicySuccess(conn *websocket.Conn) error {
	events := []string{
		`{"type":"response.created","response":{"id":"resp_http_ws_policy","status":"in_progress","model":"gpt-6.1-sol"}}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"id":"msg_policy","type":"message","role":"assistant","status":"in_progress","content":[]}}`,
		`{"type":"response.output_text.delta","item_id":"msg_policy","output_index":0,"content_index":0,"delta":"hello from pool"}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"id":"msg_policy","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"hello from pool","annotations":[]}]}}`,
		`{"type":"response.completed","response":` + httpWSPolicyResponse + `}`,
	}
	for _, event := range events {
		if err := conn.WriteMessage(websocket.TextMessage, []byte(event)); err != nil {
			return err
		}
	}
	return nil
}

func TestHTTPWSPolicyForwardResponses(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("passthrough_%t_stream_%t", passthrough, stream), func(t *testing.T) {
				var generations atomic.Int32
				requests := make(chan []byte, 1)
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
					generations.Add(1)
					requests <- body
					_ = writeHTTPWSPolicySuccess(conn)
				}))
				defer server.Close()
				svc, account, upstream := newHTTPWSPolicyTestService(t, server.URL)
				account.Extra["openai_passthrough"] = passthrough
				c, rec := newHTTPWSPolicyTestContext("/v1/responses")
				body := []byte(fmt.Sprintf(`{"model":"gpt-6.1-sol","stream":%t,"input":"hello"}`, stream))
				result, err := svc.Forward(context.Background(), c, account, body)
				require.NoError(t, err)
				require.NotNil(t, result)
				require.True(t, result.OpenAIWSMode)
				require.Equal(t, "resp_http_ws_policy", result.RequestID)
				require.Equal(t, "resp_http_ws_policy", result.ResponseID)
				require.Equal(t, "response.completed", result.UpstreamTerminalEvent)
				require.Equal(t, 12, result.Usage.InputTokens)
				require.Equal(t, 7, result.Usage.OutputTokens)
				require.EqualValues(t, 1, generations.Load())
				require.Empty(t, upstream.requests, "ctx_pool must bypass upstream HTTP after a successful WS connection")
				require.Contains(t, rec.Body.String(), "hello from pool")
				payload := <-requests
				require.Equal(t, "response.create", gjson.GetBytes(payload, "type").String())
				if stream {
					require.Contains(t, rec.Header().Get("Content-Type"), "text/event-stream")
					require.Contains(t, rec.Body.String(), "response.completed")
				} else {
					require.Equal(t, "completed", gjson.GetBytes(rec.Body.Bytes(), "status").String())
				}
			})
		}
	}
}

func TestHTTPWSPolicyOAuthForwardResponses(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("passthrough_%t_stream_%t", passthrough, stream), func(t *testing.T) {
				svc, account, upstream := newHTTPWSPolicyTestService(t, "https://unused.example")
				account.Type = AccountTypeOAuth
				account.Credentials = map[string]any{"access_token": "oauth-test-token", "chatgpt_account_id": "chatgpt-test-account"}
				account.Extra = map[string]any{
					"openai_oauth_responses_websockets_v2_mode": OpenAIWSIngressModeCtxPool,
					"openai_passthrough":                        passthrough,
				}
				dialer := &httpWSPolicyURLDialer{inner: &httpWSTestDialer{events: []string{
					`{"type":"response.created","response":{"id":"resp_http_ws_policy","status":"in_progress","model":"gpt-6.1-sol"}}`,
					`{"type":"response.output_text.delta","response_id":"resp_http_ws_policy","output_index":0,"content_index":0,"delta":"hello from pool"}`,
					`{"type":"response.completed","response":` + httpWSPolicyResponse + `}`,
				}}}
				svc.getOpenAIWSConnPool().setClientDialerForTest(dialer)
				c, rec := newHTTPWSPolicyTestContext("/v1/responses")
				body := []byte(fmt.Sprintf(`{"model":"gpt-6.1-sol","stream":%t,"instructions":"Answer briefly.","input":"hello"}`, stream))
				result, err := svc.Forward(context.Background(), c, account, body)
				require.NoError(t, err)
				require.NotNil(t, result)
				require.True(t, result.OpenAIWSMode)
				require.Equal(t, "resp_http_ws_policy", result.RequestID)
				require.Equal(t, "response.completed", result.UpstreamTerminalEvent)
				require.Equal(t, 12, result.Usage.InputTokens)
				require.Equal(t, 7, result.Usage.OutputTokens)
				require.Empty(t, upstream.requests)
				require.Contains(t, rec.Body.String(), "hello from pool")
				require.Equal(t, "wss://chatgpt.com/backend-api/codex/responses", dialer.url.Load())
				dialer.inner.mu.Lock()
				count := dialer.inner.count
				headers := cloneHeader(dialer.inner.headers[0])
				dialer.inner.mu.Unlock()
				require.Equal(t, 1, count)
				require.Equal(t, "Bearer oauth-test-token", headers.Get("Authorization"))
				require.Equal(t, "chatgpt-test-account", headers.Get("Chatgpt-Account-Id"))
				if stream {
					require.Contains(t, rec.Header().Get("Content-Type"), "text/event-stream")
				} else {
					require.Equal(t, "completed", gjson.GetBytes(rec.Body.Bytes(), "status").String())
				}
			})
		}
	}
}

func TestHTTPWSPolicyCompatibilityEntrypoints(t *testing.T) {
	for _, entry := range []string{"chat", "messages"} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s_stream_%t", entry, stream), func(t *testing.T) {
				var generations atomic.Int32
				upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					conn, err := upgrader.Upgrade(w, r, nil)
					if err != nil {
						return
					}
					defer func() { _ = conn.Close() }()
					if _, _, err := conn.ReadMessage(); err != nil {
						return
					}
					generations.Add(1)
					_ = writeHTTPWSPolicySuccess(conn)
				}))
				defer server.Close()
				svc, account, upstream := newHTTPWSPolicyTestService(t, server.URL)
				path := "/v1/chat/completions"
				if entry == "messages" {
					path = "/v1/messages"
				}
				c, rec := newHTTPWSPolicyTestContext(path)
				body := []byte(fmt.Sprintf(`{"model":"gpt-6.1-sol","stream":%t,"max_tokens":64,"messages":[{"role":"user","content":"hello"}]}`, stream))
				var result *OpenAIForwardResult
				var err error
				if entry == "chat" {
					result, err = svc.ForwardAsChatCompletions(context.Background(), c, account, body, "", "")
				} else {
					result, err = svc.ForwardAsAnthropic(context.Background(), c, account, body, "", "")
				}
				require.NoError(t, err)
				require.NotNil(t, result)
				require.True(t, result.OpenAIWSMode)
				require.Equal(t, "resp_http_ws_policy", result.RequestID)
				require.Equal(t, "response.completed", result.UpstreamTerminalEvent)
				require.Equal(t, 7, result.Usage.OutputTokens)
				require.EqualValues(t, 1, generations.Load())
				require.Empty(t, upstream.requests)
				require.Contains(t, rec.Body.String(), "hello from pool")
			})
		}
	}
}

func TestHTTPWSPolicyOtherModesStayHTTP(t *testing.T) {
	for _, mode := range []string{"", OpenAIWSIngressModeOff, OpenAIWSIngressModePassthrough, OpenAIWSIngressModeHTTPBridge, OpenAIWSIngressModeShared, OpenAIWSIngressModeDedicated} {
		t.Run("mode_"+mode, func(t *testing.T) {
			var connections atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				connections.Add(1)
				http.Error(w, "unexpected WS", http.StatusBadGateway)
			}))
			defer server.Close()
			svc, account, upstream := newHTTPWSPolicyTestService(t, server.URL)
			account.Extra["openai_apikey_responses_websockets_v2_mode"] = mode
			account.Extra["responses_websockets_v2_enabled"] = true
			c, rec := newHTTPWSPolicyTestContext("/v1/responses")
			result, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-6.1-sol","stream":false,"input":"hello"}`))
			require.NoError(t, err)
			require.False(t, result.OpenAIWSMode)
			require.Len(t, upstream.requests, 1)
			require.Zero(t, connections.Load())
			require.Contains(t, rec.Body.String(), "hello from pool")
		})
	}
}

func TestHTTPWSPolicyConfigurationFailureDoesNotDispatch(t *testing.T) {
	svc, account, upstream := newHTTPWSPolicyTestService(t, "http://127.0.0.1:1")
	svc.cfg.Gateway.OpenAIWS.Enabled = false
	c, rec := newHTTPWSPolicyTestContext("/v1/responses")
	_, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-6.1-sol","stream":false,"input":"hello"}`))
	require.Error(t, err)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	require.Contains(t, rec.Body.String(), "ctx_pool_configuration_error")
	require.Empty(t, upstream.requests)
}

func TestHTTPWSPolicyConnectionRetriesThenHTTPFallback(t *testing.T) {
	var connections atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connections.Add(1)
		http.Error(w, "WS unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	svc, account, upstream := newHTTPWSPolicyTestService(t, server.URL)
	account.Extra[OpenAIWSDialBurstExtraKey] = 4
	c, rec := newHTTPWSPolicyTestContext("/v1/responses")
	result, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-6.1-sol","stream":false,"input":"hello"}`))
	require.NoError(t, err)
	require.NotNil(t, result)
	require.False(t, result.OpenAIWSMode)
	require.EqualValues(t, 4, connections.Load(), "initial connection plus exactly three retries")
	require.Len(t, upstream.requests, 1)
	require.Contains(t, rec.Body.String(), "hello from pool")
}

func TestHTTPWSPolicyDoesNotReplayDispatchedGeneration(t *testing.T) {
	for _, failure := range []string{"disconnect", "response_failed"} {
		t.Run(failure, func(t *testing.T) {
			var generations atomic.Int32
			upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer func() { _ = conn.Close() }()
				if _, _, err := conn.ReadMessage(); err != nil {
					return
				}
				generations.Add(1)
				if failure == "response_failed" {
					_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.failed","response":{"id":"resp_failed_policy","status":"failed","error":{"code":"server_error","message":"temporarily unavailable"}}}`))
				}
			}))
			defer server.Close()
			svc, account, upstream := newHTTPWSPolicyTestService(t, server.URL)
			c, _ := newHTTPWSPolicyTestContext("/v1/responses")
			_, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-6.1-sol","stream":true,"input":"hello"}`))
			require.Error(t, err)
			var failover *UpstreamFailoverError
			if errors.As(err, &failover) {
				require.False(t, failover.ShouldRetryNextAccount())
				require.False(t, failover.RetryableOnSameAccount)
			}
			require.EqualValues(t, 1, generations.Load())
			require.Empty(t, upstream.requests, "an already dispatched generation must never be retried through HTTP")
		})
	}
}

func TestHTTPWSPolicyBackgroundUsesOriginalHTTP(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("passthrough_%t_stream_%t", passthrough, stream), func(t *testing.T) {
				svc, account, upstream := newHTTPWSPolicyTestService(t, "https://unused.example")
				account.Extra["openai_passthrough"] = passthrough
				dialer := &httpWSTestDialer{}
				svc.getOpenAIWSConnPool().setClientDialerForTest(dialer)
				account.Extra["openai_sync_upstream_stream"] = true
				c, rec := newHTTPWSPolicyTestContext("/v1/responses")
				if stream {
					upstream.resp.Header.Set("Content-Type", "text/event-stream")
					upstream.resp.Body = io.NopCloser(strings.NewReader("data: " + `{"type":"response.output_text.delta","delta":"hello from pool"}` + "\n\ndata: " + `{"type":"response.completed","response":` + httpWSPolicyResponse + "}\n\n"))
				} else {
					upstream.resp.StatusCode = http.StatusAccepted
					upstream.resp.Body = io.NopCloser(strings.NewReader(`{"id":"resp_job","object":"response","status":"queued","background":true,"usage":null,"output":[]}`))
				}
				body := []byte(fmt.Sprintf(`{"model":"gpt-6.1-sol","stream":%t,"background":true,"input":"perform this once","instructions":"Only this turn"}`, stream))
				original := string(body)
				result, err := svc.Forward(context.Background(), c, account, body)
				require.NoError(t, err)
				require.NotNil(t, result)
				require.False(t, result.OpenAIWSMode)
				require.Zero(t, dialer.count)
				require.Len(t, upstream.requests, 1)
				require.Equal(t, gjson.True, gjson.GetBytes(upstream.lastBody, "background").Type)
				require.Equal(t, stream, gjson.GetBytes(upstream.lastBody, "stream").Bool())
				if stream {
					require.Contains(t, rec.Body.String(), "response.completed")
					require.Equal(t, 12, result.Usage.InputTokens)
				} else {
					require.Equal(t, http.StatusAccepted, rec.Code)
					require.Equal(t, "resp_job", gjson.GetBytes(rec.Body.Bytes(), "id").String())
					require.Equal(t, "queued", gjson.GetBytes(rec.Body.Bytes(), "status").String())
					require.Equal(t, "null", gjson.GetBytes(rec.Body.Bytes(), "usage").Raw)
				}
				require.Equal(t, original, string(body), "the caller's request semantics must remain intact")
			})
		}
	}
}

func TestHTTPWSPolicyOAuthHandshakeLimitUsesWSBudgetThenHTTP(t *testing.T) {
	const input = `{"model":"gpt-6.1-sol","stream":false,"instructions":"Answer briefly","input":"hello"}`
	const ordinary = `{"error":{"type":"rate_limit_error","message":"slow down"}}`
	for _, tc := range []struct {
		name            string
		status, retries int
		body            string
	}{
		{"no extra dials", 429, 0, ordinary},
		{"two extra dials", 429, 2, ordinary},
		{"concurrency 503", 503, 1, `{"error":{"message":"Too many concurrent requests"}}`},
		{"overload 503", 503, 1, `{"error":{"message":"Our servers are currently overloaded. Please try again later."}}`},
		{"concurrency overrides unsupported status", 400, 1, `{"error":{"message":"503: Too many concurrent requests"}}`},
		{"wrapped concurrency", 401, 1, `{"error":{"type":"authentication_error","message":"Authentication failed: status 503: TOO MANY pending operations"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, account, upstream := newHTTPWSPolicyTestService(t, "https://unused.example")
			account.Type = AccountTypeOAuth
			account.Credentials = map[string]any{"access_token": "oauth-test-token"}
			account.Extra = map[string]any{
				"openai_oauth_responses_websockets_v2_mode": OpenAIWSIngressModeCtxPool,
				OpenAIWSConnectRetryCountExtraKey:           tc.retries,
				OpenAIWSConnectTimeoutMSExtraKey:            3000,
				OpenAIWSDialBurstExtraKey:                   2 * (1 + tc.retries),
				OpenAIOAuth429RetryCountExtraKey:            1,
			}
			d := &httpWSTestDialer{status: tc.status, errorBody: tc.body}
			svc.getOpenAIWSConnPool().setClientDialerForTest(d)
			c, rec := newHTTPWSPolicyTestContext("/v1/responses")
			upstream.responses = []*http.Response{{StatusCode: 429, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(ordinary))}}
			_, err := svc.Forward(t.Context(), c, account, []byte(input))
			var failover *UpstreamFailoverError
			require.ErrorAs(t, err, &failover)
			require.True(t, failover.IsOpenAIOAuth429Retry())
			require.Equal(t, 1, failover.SameAccountRetryMax)
			require.Equal(t, 1+tc.retries, d.count)
			for _, remaining := range d.deadlines {
				require.Positive(t, remaining)
				require.LessOrEqual(t, remaining, 3*time.Second)
			}
			require.Len(t, upstream.requests, 1)
			require.Equal(t, "Bearer oauth-test-token", upstream.lastReq.Header.Get("Authorization"))
			require.Empty(t, rec.Body.String())
			// The handler reloads the account between retries, retaining the Gin context.
			reloaded := *account
			result, err := svc.Forward(t.Context(), c, &reloaded, []byte(input))
			require.NoError(t, err)
			require.False(t, result.OpenAIWSMode)
			require.Len(t, upstream.requests, 2)
			require.Equal(t, 1+tc.retries, d.count)
			// A new request gets its own WS budget and no cached 429.
			next, _ := newHTTPWSPolicyTestContext("/v1/responses")
			upstream.resp.Body = io.NopCloser(strings.NewReader(httpWSPolicyResponse))
			_, err = svc.Forward(t.Context(), next, account, []byte(input))
			require.NoError(t, err)
			require.Equal(t, 2*(1+tc.retries), d.count)
			require.Len(t, upstream.requests, 3)
		})
	}
}

func TestHTTPWSPolicyOAuthHandshakeRejectsQuotaOrMeasuredGeneration(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
	}{
		{429, `{"error":{"type":"usage_limit_reached","resets_in_seconds":3600}}`},
		{429, `{"error":{"message":"Too many requests"},"usage":{"input_tokens":5}}`},
		{429, `{"error":{"message":"Too many requests"},"choices":[{"delta":{"content":"partial"}}]}`},
		{503, `{"error":{"message":"Our servers are currently overloaded","type":"usage_limit_reached","resets_in_seconds":3600}}`},
		{503, `{"error":{"message":"Our servers are currently overloaded"},"output":[{"type":"function_call","name":"test"}]}`},
	} {
		svc, account, upstream := newHTTPWSPolicyTestService(t, "https://unused.example")
		account.Type = AccountTypeOAuth
		account.Credentials = map[string]any{"access_token": "oauth-test-token"}
		account.Extra = map[string]any{"openai_oauth_responses_websockets_v2_mode": OpenAIWSIngressModeCtxPool}
		d := &httpWSTestDialer{status: tc.status, errorBody: tc.body}
		svc.getOpenAIWSConnPool().setClientDialerForTest(d)
		c, _ := newHTTPWSPolicyTestContext("/v1/responses")
		_, err := svc.Forward(t.Context(), c, account, []byte(`{"model":"gpt-6.1-sol","stream":false,"instructions":"Answer briefly","input":"hello"}`))
		require.Error(t, err)
		var failover *UpstreamFailoverError
		if errors.As(err, &failover) {
			require.False(t, failover.RetryableOnSameAccount)
			require.False(t, failover.IsOpenAIOAuth429Retry())
		}
		require.Equal(t, 1, d.count)
		require.Empty(t, upstream.requests)
	}
}

func TestHTTPWSPolicyRejectedTextRetryUsesHTTP(t *testing.T) {
	svc, account, upstream := newHTTPWSPolicyTestService(t, "https://unused.example")
	account.Type = AccountTypeOAuth
	account.Credentials = map[string]any{"access_token": "oauth-test-token"}
	account.Extra = map[string]any{"openai_oauth_responses_websockets_v2_mode": OpenAIWSIngressModeCtxPool, OpenAIOAuth429RetryCountExtraKey: 1}
	dialer := &httpWSTestDialer{events: []string{`{"type":"response.failed","response":{"id":"resp_rejected","status":"failed","error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later."},"usage":{"input_tokens":7}}}`}}
	svc.getOpenAIWSConnPool().setClientDialerForTest(dialer)
	c, rec := newHTTPWSPolicyTestContext("/v1/responses")
	body := []byte(`{"model":"gpt-6.1-sol","stream":true,"instructions":"Answer briefly","input":"hello"}`)
	_, err := svc.Forward(t.Context(), c, account, body)
	var fail *UpstreamFailoverError
	require.ErrorAs(t, err, &fail)
	require.True(t, fail.ShouldRetryNextAccount())
	require.True(t, fail.RetryableOnSameAccount)
	require.Equal(t, 1, fail.SameAccountRetryMax)
	require.Empty(t, rec.Body.String())
	require.Empty(t, upstream.requests)
	upstream.resp.Header.Set("Content-Type", "text/event-stream")
	upstream.resp.Body = io.NopCloser(strings.NewReader("data: " + `{"type":"response.completed","response":` + httpWSPolicyResponse + "}\n\n"))
	result, err := svc.Forward(t.Context(), c, account, body)
	require.NoError(t, err)
	require.False(t, result.OpenAIWSMode)
	require.Len(t, upstream.requests, 1)
	require.Equal(t, 1, dialer.count)
	require.NotContains(t, rec.Body.String(), "resp_rejected")
	require.Equal(t, 12, result.Usage.InputTokens)
}

func TestHTTPWSPolicyOAuthDispatched429RemainsNonReplayable(t *testing.T) {
	svc, account, upstream := newHTTPWSPolicyTestService(t, "https://unused.example")
	account.Type = AccountTypeOAuth
	account.Credentials = map[string]any{"access_token": "oauth-test-token", "chatgpt_account_id": "sent-test"}
	account.Extra = map[string]any{"openai_oauth_responses_websockets_v2_mode": OpenAIWSIngressModeCtxPool}
	dialer := &httpWSTestDialer{events: []string{`{"type":"response.failed","response":{"id":"resp_sent","status":"failed","error":{"code":"rate_limit_exceeded","message":"slow down"}}}`}}
	svc.getOpenAIWSConnPool().setClientDialerForTest(dialer)
	c, _ := newHTTPWSPolicyTestContext("/v1/responses")
	_, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-6.1-sol","stream":true,"instructions":"Answer briefly","input":"hello"}`))
	require.Error(t, err)
	var failover *UpstreamFailoverError
	if errors.As(err, &failover) {
		require.False(t, failover.RetryableOnSameAccount)
		require.False(t, failover.ShouldRetryNextAccount())
	}
	require.Equal(t, 1, dialer.count)
	require.Len(t, dialer.conns, 1)
	require.Len(t, dialer.conns[0].writes, 1)
	require.Empty(t, upstream.requests)
}

func TestHTTPWSWrappedConcurrencyDoesNotReplayAfterDispatch(t *testing.T) {
	const problem = `{"type":"authentication_error","message":"Authentication failed: status 503: TOO MANY pending operations"}`
	svc, account, upstream := newHTTPWSPolicyTestService(t, "https://unused.example")
	account.Type = AccountTypeOAuth
	account.Credentials = map[string]any{"access_token": "oauth-test-token"}
	account.Extra = map[string]any{
		"openai_oauth_responses_websockets_v2_mode": OpenAIWSIngressModeCtxPool,
		OpenAIWSHTTPReplayEnabledExtraKey:           true,
	}
	dialer := &httpWSTestDialer{events: []string{`{"type":"response.failed","response":{"id":"resp_1","status":"failed","error":` + problem + `}}`}}
	svc.getOpenAIWSConnPool().setClientDialerForTest(dialer)
	c, _ := newHTTPWSPolicyTestContext("/v1/responses")
	_, err := svc.Forward(t.Context(), c, account, []byte(`{"model":"gpt-6.1-sol","stream":true,"instructions":"Answer briefly","input":"hello"}`))
	require.Error(t, err)
	var failover *UpstreamFailoverError
	if errors.As(err, &failover) {
		require.False(t, failover.ShouldRetryNextAccount())
		require.False(t, failover.RetryableOnSameAccount)
	}
	require.Len(t, dialer.conns, 1)
	require.Len(t, dialer.conns[0].writes, 1)
	require.Equal(t, 1, dialer.count)
	require.Empty(t, upstream.requests)
}
