package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestHTTPWSDialBudgetSharedWithRetriesAndHTTPFallback(t *testing.T) {
	svc, account, upstream := newHTTPWSPolicyTestService(t, "https://unused.example")
	d := &httpWSTestDialer{status: http.StatusServiceUnavailable, errorBody: "too many concurrent requests"}
	svc.getOpenAIWSConnPool().setClientDialerForTest(d)
	account.Type = AccountTypeOAuth
	account.Credentials = map[string]any{"access_token": "test-token"}
	account.Extra = map[string]any{
		"openai_oauth_responses_websockets_v2_mode": OpenAIWSIngressModeCtxPool,
		OpenAIWSConnectRetryCountExtraKey:           5,
	}
	for i := 1; i <= 3; i++ {
		c, _ := newHTTPWSPolicyTestContext("/v1/responses")
		upstream.resp.Body = io.NopCloser(strings.NewReader(httpWSPolicyResponse))
		result, err := svc.Forward(t.Context(), c, account, []byte(`{"model":"gpt-6.1-sol","stream":false,"instructions":"Answer briefly","input":"hello"}`))
		require.NoError(t, err)
		require.False(t, result.OpenAIWSMode)
		require.Equal(t, 2, d.count)
		require.Len(t, upstream.requests, i)
		require.Equal(t, "Bearer test-token", upstream.lastReq.Header.Get("Authorization"))
	}
}

func TestOpenAIWSDialRateAndReuse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 1
		cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 1
		p := newOpenAIWSConnPool(cfg)
		defer p.Close()
		d := &openAIWSCountingDialer{}
		p.setClientDialerForTest(d)
		account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
		req := openAIWSAcquireRequest{Account: account, WSURL: "wss://example.test/v1/responses", NoQueue: true}
		acquire := func(r openAIWSAcquireRequest, reuse bool) {
			t.Helper()
			l, err := p.Acquire(t.Context(), r)
			require.NoError(t, err)
			require.Equal(t, reuse, l.Reused())
			l.Release()
		}
		req.StrictIdentity = "first"
		acquire(req, false)
		req.StrictIdentity = "second"
		acquire(req, false)
		other := req
		other.ProxyURL = "http://other.test"
		time.Sleep(time.Second)
		_, err := p.Acquire(t.Context(), other)
		require.ErrorIs(t, err, errOpenAIWSDialRate)
		acquire(req, true)
		require.Equal(t, 2, d.DialCount(), "denial must not evict an existing socket")
		otherAccount := other
		otherAccount.Account = &Account{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
		acquire(otherAccount, false)
		time.Sleep(112 * time.Millisecond)
		acquire(other, false)
		require.Equal(t, 4, d.DialCount())
		p.ClearAccount(account.ID)
		_, err = p.Acquire(t.Context(), req)
		require.ErrorIs(t, err, errOpenAIWSDialRate, "clearing sockets must not mint new tokens")
	})
}

func TestOpenAIWSDialBudgetSharedWithPrewarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 6
		cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 6
		cfg.Gateway.OpenAIWS.MinIdlePerAccount = 6
		p := newOpenAIWSConnPool(cfg)
		defer p.Close()
		d := newOpenAIWSFirstDialBlockingCaptureDialer()
		p.setClientDialerForTest(d)
		a := &Account{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: map[string]any{OpenAIWSDialConcurrentExtraKey: 1}}
		req := openAIWSAcquireRequest{Account: a, WSURL: "wss://example.test/v1/responses", NoQueue: true, StrictIdentity: "prewarm"}
		ap := p.getOrCreateAccountPool(a.ID)
		ap.mu.Lock()
		ap.lastAcquire = cloneOpenAIWSAcquireRequestPtr(&req)
		ap.mu.Unlock()
		p.ensureTargetIdleAsync(a.ID)
		<-d.firstStarted
		req.StrictIdentity = "request"
		_, err := p.Acquire(t.Context(), req)
		require.ErrorIs(t, err, errOpenAIWSDialConcurrent)
		close(d.releaseFirst)
		synctest.Wait()
		require.Equal(t, 2, d.DialCount())
		_, err = p.Acquire(t.Context(), req)
		require.ErrorIs(t, err, errOpenAIWSDialRate)
		require.EqualValues(t, 2, p.SnapshotMetrics().ScaleUpTotal)
		ap.mu.Lock()
		defer ap.mu.Unlock()
		require.Zero(t, ap.creating)
		require.False(t, ap.prewarmActive)
		require.Zero(t, ap.prewarmFails)
	})
}

func TestOpenAIWSDialConcurrentLimitDoesNotSpendBurstOnRejection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 4
		cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 4
		cfg.Gateway.OpenAIWS.PoolTargetUtilization = 1
		p := newOpenAIWSConnPool(cfg)
		defer p.Close()
		d := &openAIWSCountingDialer{}
		p.setClientDialerForTest(d)
		a := &Account{ID: 4, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{OpenAIWSDialBurstExtraKey: 3}}
		req := openAIWSAcquireRequest{Account: a, WSURL: "wss://example.test/v1/responses", NoQueue: true}
		ready := make(chan struct{}, 2)
		resume := make(chan struct{})
		blocked := req
		blocked.HeadersFactory = func(ctx context.Context, headers http.Header) (http.Header, error) {
			ready <- struct{}{}
			select {
			case <-resume:
				return headers, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		done := make(chan error, 2)
		for range 2 {
			go func() {
				lease, err := p.Acquire(t.Context(), blocked)
				if lease != nil {
					lease.Release()
				}
				done <- err
			}()
			<-ready
		}
		_, err := p.Acquire(t.Context(), req)
		close(resume)
		require.ErrorIs(t, err, errOpenAIWSDialConcurrent)
		for range 2 {
			require.NoError(t, <-done)
		}
		req.StrictIdentity = "separate"
		fresh, err := p.Acquire(t.Context(), req)
		require.NoError(t, err)
		require.False(t, fresh.Reused())
		fresh.Release()
		req.StrictIdentity = ""
		reused, err := p.Acquire(t.Context(), req)
		require.NoError(t, err)
		require.True(t, reused.Reused())
		reused.Release()
		require.Equal(t, 3, d.DialCount())
	})
}

func TestOpenAIWSDialBudgetPreservesNativeWaiters(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 1
		cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 1
		cfg.Gateway.OpenAIWS.QueueLimitPerConn = 1
		p := newOpenAIWSConnPool(cfg)
		defer p.Close()
		p.setClientDialerForTest(&openAIWSFakeDialer{})
		a := &Account{ID: 3, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{OpenAIWSDialBurstExtraKey: 1}}
		req := openAIWSAcquireRequest{Account: a, WSURL: "wss://example.test/v1/responses"}
		active, err := p.Acquire(t.Context(), req)
		require.NoError(t, err)
		defer active.Release()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := p.Acquire(ctx, req)
			done <- err
		}()
		synctest.Wait()
		_, waiting, _ := p.AccountPoolLoad(a.ID)
		require.Equal(t, 1, waiting)
		_, err = p.Acquire(t.Context(), req)
		require.ErrorIs(t, err, errOpenAIWSConnQueueFull)
		cancel()
		require.ErrorIs(t, <-done, context.Canceled)
	})
}

func TestOpenAIWSConnPoolOnlyTrimsExcessIdle(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 1
	p := newOpenAIWSConnPool(cfg)
	defer p.Close()
	ap := p.getOrCreateAccountPool(1)
	ap.mu.Lock()
	defer ap.mu.Unlock()
	now := time.Now()
	for _, id := range []string{"active", "waiting", "pinned", "old", "recent"} {
		ap.conns[id] = newOpenAIWSConn(id, 1, nil, nil)
	}
	require.True(t, ap.conns["active"].tryAcquire())
	defer ap.conns["active"].release()
	ap.conns["waiting"].waiters.Store(1)
	ap.conns["waiting"].createdAtNano.Store(now.Add(-2 * time.Hour).UnixNano())
	ap.pinnedConns["pinned"] = 1
	ap.conns["old"].lastUsedNano.Store(now.Add(-10 * time.Second).UnixNano())
	evicted := p.cleanupAccountLocked(ap, now, 8)
	require.Len(t, evicted, 1)
	require.Equal(t, "old", evicted[0].id)
	closeOpenAIWSConns(evicted)
	require.Empty(t, p.cleanupAccountLocked(ap, now, 8))
	require.Len(t, ap.conns, 4)
}
