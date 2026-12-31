package handler

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type wsReplayFailoverUpstream struct {
	mu     sync.Mutex
	calls  map[int64]int
	bodies map[int64][][]byte
}

func (u *wsReplayFailoverUpstream) Do(req *http.Request, proxyURL string, accountID int64, accountConcurrency int) (*http.Response, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	body, _ := io.ReadAll(req.Body)
	u.calls[accountID]++
	u.bodies[accountID] = append(u.bodies[accountID], body)
	n := u.calls[accountID]
	sse := func(id string) *http.Response {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body: io.NopCloser(strings.NewReader(
				"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"" + id + "\",\"output\":[{\"id\":\"msg_" + id + "\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"ok-" + id + "\"}]}],\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n",
			)),
		}
	}
	if accountID == 9921 {
		switch n {
		case 1:
			return sse("resp_f1_seed"), nil
		case 2:
			return sse("resp_f1_turn1"), nil
		default:
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Content-Type": []string{"application/json"}, "Retry-After": []string{"600"}},
				Body:       io.NopCloser(strings.NewReader(`{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached"}}`)),
			}, nil
		}
	}
	if accountID == 9933 && n == 1 {
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"error":{"type":"rate_limit_exceeded","message":"too many requests"}}`)),
		}, nil
	}
	return sse("resp_f1_replayed"), nil
}

func (u *wsReplayFailoverUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, accountConcurrency int, profile *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, accountConcurrency)
}

func TestOpenAIResponsesWebSocket_CurrentTurnReplayRequiresCompleteHistory(t *testing.T) {
	t.Run("same connection has the complete chain", func(t *testing.T) { checkWSContinuationReplay(t, false) })
	t.Run("remote parent is valid but cannot be replayed across accounts", func(t *testing.T) { checkWSContinuationReplay(t, true) })
}

func TestOpenAIResponsesWebSocket_OAuthDialFailoverKeepsClientSession(t *testing.T) {
	gin.SetMode(gin.TestMode)
	// Reject the CONNECT locally, before either OAuth WS account can receive
	// a generation request. The final account uses the in-memory HTTP bridge
	// and returns an ordinary 429 before succeeding on the same account.
	var dials atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			dials.Add(1)
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	addr, ok := proxy.Listener.Addr().(*net.TCPAddr)
	require.True(t, ok)
	p := &service.Proxy{ID: 7, Protocol: "http", Host: addr.IP.String(), Port: addr.Port}
	const groupID = int64(4291)
	account := func(id int64, priority int, mode string) service.Account {
		return service.Account{
			ID: id, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
			Status: service.StatusActive, Schedulable: true, Concurrency: 2, Priority: priority,
			ProxyID: &p.ID, Proxy: p, GroupIDs: []int64{groupID},
			Credentials: map[string]any{"access_token": "test-token", "chatgpt_account_id": "test-account"},
			Extra:       map[string]any{"openai_oauth_responses_websockets_v2_mode": mode},
		}
	}
	accounts := []service.Account{
		account(9931, 1, service.OpenAIWSIngressModeCtxPool),
		account(9932, 2, service.OpenAIWSIngressModeCtxPool),
		account(9933, 3, service.OpenAIWSIngressModeHTTPBridge),
	}
	accounts[2].Extra[service.OpenAIOAuth429RetryCountExtraKey] = 1
	accounts[2].Extra[service.OpenAIOAuth429RetryIntervalMSExtraKey] = 0
	upstream := &wsReplayFailoverUpstream{calls: map[int64]int{}, bodies: map[int64][][]byte{}}
	wsURL := newWSReplayFailoverServer(t, groupID, accounts, upstream)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := coderws.Dial(ctx, wsURL, &coderws.DialOptions{HTTPHeader: http.Header{
		"Session-Id": {"failover-session"},
	}})
	require.NoError(t, err)
	defer func() { _ = conn.CloseNow() }()
	require.NoError(t, conn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","input":"hello"}`)))
	_, event, err := conn.Read(ctx)
	require.NoError(t, err, "switching OAuth accounts must not close the inbound WebSocket")
	require.Equal(t, "resp_f1_replayed", gjson.GetBytes(event, "response.id").String(), string(event))
	require.Equal(t, int32(2), dials.Load())
	upstream.mu.Lock()
	defer upstream.mu.Unlock()
	require.Equal(t, map[int64]int{9933: 2}, upstream.calls)
}

func checkWSContinuationReplay(t *testing.T, reconnect bool) {
	gin.SetMode(gin.TestMode)
	upstream := &wsReplayFailoverUpstream{calls: map[int64]int{}, bodies: map[int64][][]byte{}}

	groupID := int64(4291)
	accounts := []service.Account{
		{
			ID: 9921, Name: "f1-apikey", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
			Status: service.StatusActive, Schedulable: true, Concurrency: 2, Priority: 0,
			Credentials: map[string]any{"api_key": "sk-a", "base_url": "http://127.0.0.1:1"},
			Extra: map[string]any{
				"openai_apikey_responses_websockets_v2_enabled": true,
				"openai_apikey_responses_websockets_v2_mode":    service.OpenAIWSIngressModeHTTPBridge,
			},
		},
		{
			ID: 9922, Name: "f1-oauth", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
			Status: service.StatusActive, Schedulable: true, Concurrency: 2, Priority: 5,
			Credentials: map[string]any{"access_token": "tok", "chatgpt_account_id": "acct"},
			Extra: map[string]any{
				"openai_oauth_responses_websockets_v2_enabled": true,
				"openai_oauth_responses_websockets_v2_mode":    service.OpenAIWSIngressModeHTTPBridge,
			},
		},
	}

	wsURL := newWSReplayFailoverServer(t, groupID, accounts, upstream)
	checkWSReplayChain(t, wsURL, upstream, reconnect)
}

func newWSReplayFailoverServer(t *testing.T, groupID int64, accounts []service.Account, upstream *wsReplayFailoverUpstream) string {
	t.Helper()
	cfg := &config.Config{}
	cfg.RunMode = config.RunModeSimple
	cfg.Default.RateMultiplier = 1
	cfg.Security.URLAllowlist.Enabled = false
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.OAuthEnabled = true
	cfg.Gateway.OpenAIWS.APIKeyEnabled = true
	cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
	cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
	cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 3
	cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
	cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3
	cfg.Gateway.MaxAccountSwitches = 2

	accountRepo := &openAIWSFailoverHandlerAccountRepoStub{accounts: accounts}
	rateLimitSvc := service.NewRateLimitService(accountRepo, nil, cfg, nil, nil)
	billingCacheSvc := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCacheSvc.Stop)
	gatewaySvc := service.NewOpenAIGatewayService(
		accountRepo, nil, nil, nil, nil, nil, nil, cfg, nil, nil,
		service.NewBillingService(cfg, nil), rateLimitSvc, billingCacheSvc,
		upstream, &service.DeferredService{},
		nil, nil, nil, nil, nil, nil, nil,
	)
	cache := &concurrencyCacheMock{
		acquireUserSlotFn: func(ctx context.Context, userID int64, maxConcurrency int, requestID string) (bool, error) {
			return true, nil
		},
		acquireAccountSlotFn: func(ctx context.Context, accountID int64, maxConcurrency int, requestID string) (bool, error) {
			return true, nil
		},
	}
	h := &OpenAIGatewayHandler{
		gatewayService:      gatewaySvc,
		billingCacheService: billingCacheSvc,
		apiKeyService:       &service.APIKeyService{},
		concurrencyHelper:   NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatNone, time.Second),
		maxAccountSwitches:  2,
	}
	apiKey := &service.APIKey{
		ID: 1891, GroupID: &groupID,
		User:  &service.User{ID: 1791, Status: service.StatusActive},
		Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI, Status: service.StatusActive},
	}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), apiKey)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: apiKey.User.ID, Concurrency: 1})
		c.Next()
	})
	router.GET("/openai/v1/responses", h.ResponsesWebSocket)
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/openai/v1/responses"
}

func checkWSReplayChain(t *testing.T, wsURL string, upstream *wsReplayFailoverUpstream, reconnect bool) {
	t.Helper()
	dial := func() *coderws.Conn {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		c, _, err := coderws.Dial(ctx, wsURL, nil)
		require.NoError(t, err)
		return c
	}
	write := func(c *coderws.Conn, s string) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		require.NoError(t, c.Write(ctx, coderws.MessageText, []byte(s)))
	}
	readUntilTerminal := func(c *coderws.Conn) ([]byte, error) {
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_, msg, err := c.Read(ctx)
			cancel()
			if err != nil {
				return nil, err
			}
			switch gjson.GetBytes(msg, "type").String() {
			case "response.completed", "error", "response.failed":
				return msg, nil
			}
		}
	}

	// Seed connection binds resp_f1_seed to the API-key account 9921.
	c1 := dial()
	write(c1, `{"type":"response.create","model":"gpt-5.1","input":[{"type":"message","role":"user","content":"seed"}]}`)
	msg, err := readUntilTerminal(c1)
	require.NoError(t, err)
	require.Equal(t, "resp_f1_seed", gjson.GetBytes(msg, "response.id").String(), string(msg))
	c2 := c1
	if reconnect {
		require.NoError(t, c1.Close(coderws.StatusNormalClosure, "done"))
		c2 = dial()
	}
	defer func() { _ = c2.CloseNow() }()
	write(c2, `{"type":"response.create","model":"gpt-5.1","previous_response_id":"resp_f1_seed","input":[{"type":"message","role":"user","content":"turn1"}]}`)
	msg, err = readUntilTerminal(c2)
	require.NoError(t, err)
	require.Equal(t, "resp_f1_turn1", gjson.GetBytes(msg, "response.id").String(), string(msg))

	// Turn 2 fails on 9921 with 429 -> current-turn failover replay on 9922.
	write(c2, `{"type":"response.create","model":"gpt-5.1","previous_response_id":"resp_f1_turn1","input":[{"type":"message","role":"user","content":"turn2"}]}`)
	msg, err = readUntilTerminal(c2)
	if reconnect {
		require.Error(t, err, "missing messages from the previous connection must never be silently dropped")
		require.Equal(t, coderws.StatusTryAgainLater, coderws.CloseStatus(err))
		upstream.mu.Lock()
		defer upstream.mu.Unlock()
		require.Empty(t, upstream.bodies[9922])
		require.Len(t, upstream.bodies[9921], 3)
		require.Equal(t, "resp_f1_seed", gjson.GetBytes(upstream.bodies[9921][1], "previous_response_id").String())
		return
	}
	require.NoError(t, err, "complete local history may replay on a replacement account")
	require.Equal(t, "response.completed", gjson.GetBytes(msg, "type").String(), string(msg))
	require.Equal(t, "resp_f1_replayed", gjson.GetBytes(msg, "response.id").String())

	upstream.mu.Lock()
	defer upstream.mu.Unlock()
	require.Len(t, upstream.bodies[9922], 1)
	require.False(t, gjson.GetBytes(upstream.bodies[9922][0], "previous_response_id").Exists())
	input := gjson.GetBytes(upstream.bodies[9922][0], "input").Raw
	for _, marker := range []string{"seed", "turn1", "turn2", "ok-resp_f1_seed", "ok-resp_f1_turn1"} {
		require.Contains(t, input, marker)
	}
}
