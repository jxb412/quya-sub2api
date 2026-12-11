package service

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type conversationRouteTestCache struct {
	GatewayCache
	selected string
	err      error
}

func (b *conversationRouteTestCache) BindQuyaProxy(_ context.Context, _ int64, _, _, _ string, _ []string) (string, error) {
	return b.selected, b.err
}

func TestQuyaProxyPoolConversationDispatch(t *testing.T) {
	const selected = "socks5h://u:p%40ss@[::1]:1080"
	cfg := map[string]any{"enabled": true, "urls": []string{selected, "https://proxy.test:443"}}
	account := quyaPoolTestAccount(cfg)
	account.ID = 67
	account.Credentials["access_token"] = "local-test"
	account.Proxy = &Proxy{ID: 22, Protocol: "http", Host: "static.test", Port: 8080}
	account.ProxyID = &account.Proxy.ID
	upstream := &httpUpstreamRecorder{err: errors.New("test transport stopped after recording")}
	cache := &conversationRouteTestCache{selected: selected}
	svc := &OpenAIGatewayService{cache: cache, cfg: &config.Config{}, httpUpstream: upstream}
	type entry func(context.Context, *gin.Context, *Account, []byte) (*OpenAIForwardResult, error)
	chat := func(ctx context.Context, c *gin.Context, a *Account, b []byte) (*OpenAIForwardResult, error) {
		return svc.ForwardAsChatCompletions(ctx, c, a, b, "", "")
	}
	messages := func(ctx context.Context, c *gin.Context, a *Account, b []byte) (*OpenAIForwardResult, error) {
		return svc.ForwardAsAnthropic(ctx, c, a, b, "", "")
	}
	for _, tc := range []struct {
		path, body string
		run        entry
	}{
		{"/v1/responses", `{"model":"gpt-5.4","input":"hello","stream":false}`, svc.Forward},
		{"/v1/chat/completions", `{"model":"gpt-5.4","messages":[{"role":"user","content":"hello"}]}`, chat},
		{"/v1/messages", `{"model":"gpt-5.4","max_tokens":32,"messages":[{"role":"user","content":"hello"}]}`, messages},
	} {
		t.Run(tc.path, func(t *testing.T) {
			c, _ := newHTTPWSPolicyTestContext(tc.path)
			c.Set("api_key", &APIKey{ID: 7})
			c.Request.Header.Set("X-Quya-Device-ID", "fixture-device")
			c.Request.Header.Set("X-Quya-Conversation-ID", "fixture-thread")
			send := func() error {
				upstream.lastReq = nil
				_, err := tc.run(t.Context(), c, account, []byte(tc.body))
				return err
			}
			cfg["enabled"] = true
			cache.err = nil
			require.Error(t, send())
			require.NotNil(t, upstream.lastReq)
			require.Equal(t, selected, upstream.lastProxyURL)
			require.True(t, QuyaProxyPoolBound(upstream.lastReq.Context()))
			require.Empty(t, upstream.lastReq.Header.Get("X-Quya-Device-ID"))
			require.Empty(t, upstream.lastReq.Header.Get("X-Quya-Conversation-ID"))
			require.Nil(t, account.conversationProxy)
			cache.err = errors.New("cache offline")
			var fail *UpstreamFailoverError
			require.ErrorAs(t, send(), &fail)
			require.Equal(t, http.StatusServiceUnavailable, fail.ClientStatusCode)
			require.False(t, fail.ShouldRetryNextAccount())
			require.Nil(t, upstream.lastReq)
			cfg["enabled"] = false
			require.Error(t, send())
			require.NotNil(t, upstream.lastReq)
			require.Equal(t, "http://static.test:8080", upstream.lastProxyURL)
			require.False(t, QuyaProxyPoolBound(upstream.lastReq.Context()))
		})
	}
}

func TestQuyaProxyPoolWebSocketLeaseUsesSelectedRoute(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 2
	cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 2
	pool := newOpenAIWSConnPool(cfg)
	defer pool.Close()
	pool.setClientDialerForTest(&openAIWSFakeDialer{})
	req := openAIWSAcquireRequest{Account: &Account{ID: 42, Type: AccountTypeOAuth, Platform: PlatformOpenAI, Concurrency: 2}, WSURL: "wss://upstream.invalid/v1/responses", ProxyURL: "https://user:pw1@proxy.test:443"}
	first, err := pool.Acquire(t.Context(), req)
	require.NoError(t, err)
	id := first.ConnID()
	first.Release()
	same, err := pool.Acquire(t.Context(), req)
	require.NoError(t, err)
	require.Equal(t, id, same.ConnID())
	same.Release()
	req.ProxyURL = "https://user:pw2@proxy.test:443"
	req.PreferredConnID = id
	req.ForcePreferredConn = true
	_, err = pool.Acquire(t.Context(), req)
	require.ErrorIs(t, err, errOpenAIWSPreferredConnUnavailable)
	req.ForcePreferredConn = false
	second, err := pool.Acquire(t.Context(), req)
	require.NoError(t, err)
	require.NotEqual(t, id, second.ConnID())
	second.Release()
}
