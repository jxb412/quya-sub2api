package service

import (
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestHTTPWSForbiddenBurstFallsBackOncePerRequest(t *testing.T) {
	svc, account, upstream := newHTTPWSPolicyTestService(t, "https://unused.example")
	account.Type = AccountTypeOAuth
	account.Credentials = map[string]any{"access_token": "oauth-test-token"}
	account.Extra = map[string]any{
		"openai_oauth_responses_websockets_v2_mode": OpenAIWSIngressModeCtxPool,
		OpenAIWSConnectRetryCountExtraKey:           1,
		OpenAIWSDialBurstExtraKey:                   42, // isolate 403 handling from dial admission
	}
	d := &httpWSTestDialer{status: http.StatusForbidden}
	svc.getOpenAIWSConnPool().setClientDialerForTest(d)
	const input = `{"model":"gpt-6.1-sol","stream":false,"instructions":"Answer briefly","input":"hello"}`
	for range 21 {
		c, _ := newHTTPWSPolicyTestContext("/v1/responses")
		upstream.resp.Body = io.NopCloser(strings.NewReader(httpWSPolicyResponse))
		result, err := svc.Forward(t.Context(), c, account, []byte(input))
		require.NoError(t, err)
		require.False(t, result.OpenAIWSMode)
		require.Equal(t, 12, result.Usage.InputTokens)
		require.Equal(t, "Bearer oauth-test-token", upstream.lastReq.Header.Get("Authorization"))
	}
	require.Len(t, upstream.requests, 21)
	require.Equal(t, 2, d.count)
}

func TestHTTPWSForbiddenPrewarmReleasesUnusedReservations(t *testing.T) {
	d := &httpWSTestDialer{status: http.StatusForbidden}
	svc, account := newHTTPWSTestService(t, d)
	account.Extra = map[string]any{OpenAIWSDialBurstExtraKey: 6}
	account.Concurrency = 6
	svc.cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 6
	svc.cfg.Gateway.OpenAIWS.MinIdlePerAccount = 6
	svc.cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 6
	p := svc.openaiWSPool
	ap := p.getOrCreateAccountPool(account.ID)
	req := openAIWSAcquireRequest{Account: account, StrictIdentity: "test", httpWSRoute: sha256.Sum256([]byte("test"))}
	ap.mu.Lock()
	ap.prewarmActive = true
	ap.lastAcquire = &req
	ap.mu.Unlock()
	p.prewarmConns(account.ID, req, 6)
	ap.mu.Lock()
	defer ap.mu.Unlock()
	require.False(t, ap.prewarmActive)
	require.Zero(t, ap.creating)
	require.Equal(t, 2, d.count)
	require.True(t, ap.httpWSDialPausedLocked(req, time.Now()))
}

func TestHTTPWSForbiddenPauseKeepsCompatibleSockets(t *testing.T) {
	d := &httpWSTestDialer{}
	s, account := newHTTPWSTestService(t, d)
	account.Extra = map[string]any{OpenAIWSConnectRetryCountExtraKey: 1, OpenAIWSDialBurstExtraKey: 6}
	account.Concurrency = 2
	s.cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 2
	s.cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 2
	try := func(scope, proxy string, ok bool) {
		t.Helper()
		req, a := newHTTPWSTestRequest(t, scope, `{"input":[]}`)
		resp, handled, err := s.connectOpenAIHTTPWSPool(req, proxy, account, a)
		require.NoError(t, err)
		require.Equal(t, ok, handled)
		require.Equal(t, !ok, a.fallback.Load())
		if !ok {
			require.Nil(t, resp)
			require.False(t, a.sent.Load())
			return
		}
		require.NotNil(t, resp)
		_, err = io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}
	try("active", "", true)
	d.status = http.StatusForbidden
	try("blocked", "", false)
	require.Equal(t, 3, d.count, "first request keeps its two attempts")
	for range 20 {
		try("blocked", "", false)
	}
	try("active", "", true)
	require.Equal(t, 3, d.count, "failed handshakes must not stop reuse or multiply retries")
	require.Len(t, d.conns[0].writes, 2)
	try("blocked", "http://other.example", false)
	require.Equal(t, 5, d.count, "different proxy gets its own attempts")
	s.openaiWSPool.ClearAccount(account.ID)
	d.status = 0
	try("blocked", "", true)
	require.Equal(t, 6, d.count)
}

func TestHTTPWSForbiddenPauseExpiresAndResets(t *testing.T) {
	now := time.Now()
	acct := &Account{ID: 117, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	k := sha256.Sum256([]byte("route"))
	req := openAIWSAcquireRequest{Account: acct, httpWSRoute: k}
	ap := &openAIWSAccountPool{}
	forbidden := &openAIWSDialError{StatusCode: 403}
	rejected := &openAIWSDialError{StatusCode: 403, ResponseBody: []byte("Too many concurrent requests")}
	for _, reset := range []error{nil, rejected, &openAIWSDialError{StatusCode: 429}} {
		ap.recordHTTPWSDialLocked(req, forbidden, now)
		ap.recordHTTPWSDialLocked(req, reset, now)
		ap.recordHTTPWSDialLocked(req, forbidden, now)
		require.False(t, ap.httpWSDialPausedLocked(req, now))
		now = now.Add(6 * time.Second)
	}
	ap.recordHTTPWSDialLocked(req, forbidden, now)
	require.False(t, ap.httpWSDialPausedLocked(req, now))
	ap.recordHTTPWSDialLocked(req, forbidden, now)
	require.True(t, ap.httpWSDialPausedLocked(req, now))
	other := req
	other.httpWSRoute = sha256.Sum256([]byte("other"))
	require.False(t, ap.httpWSDialPausedLocked(other, now))
	ap.recordHTTPWSDialLocked(req, context.Canceled, now.Add(time.Second))
	require.True(t, ap.httpWSDialPausedLocked(req, now.Add(time.Second)))
	ap.recordHTTPWSDialLocked(req, forbidden, now.Add(2*time.Second))
	require.False(t, ap.httpWSDialPausedLocked(req, now.Add(3*time.Second)))
}

func TestHTTPWSForbiddenBackoffEscalatesOnlyOnNewBursts(t *testing.T) {
	req := openAIWSAcquireRequest{
		Account:     &Account{ID: 45, Platform: PlatformOpenAI, Type: AccountTypeOAuth},
		httpWSRoute: sha256.Sum256([]byte("route")),
	}
	ap := &openAIWSAccountPool{}
	forbidden := &openAIWSDialError{StatusCode: http.StatusForbidden}
	now := time.Unix(1000, 0)
	burst := func(want time.Duration) {
		t.Helper()
		require.False(t, ap.recordHTTPWSDialLocked(req, forbidden, now))
		now = now.Add(time.Second)
		require.True(t, ap.recordHTTPWSDialLocked(req, forbidden, now))
		// A second handshake already in flight must not extend this pause
		// or count towards the next threshold.
		require.True(t, ap.recordHTTPWSDialLocked(req, forbidden, now.Add(time.Millisecond)))
		now = now.Add(want)
		require.True(t, ap.httpWSDialPausedLocked(req, now.Add(-time.Millisecond)))
		require.False(t, ap.httpWSDialPausedLocked(req, now))
	}
	for _, seconds := range []time.Duration{3, 6, 12, 24, 24} {
		burst(seconds * time.Second)
	}
	now = now.Add(5 * time.Second) // next threshold falls outside the observation window
	burst(3 * time.Second)
	burst(6 * time.Second)
	require.False(t, ap.recordHTTPWSDialLocked(req, nil, now))
	burst(3 * time.Second)
}

func TestHTTPWSForbiddenBackoffAbsoluteCapAndEarlyRecovery(t *testing.T) {
	account := &Account{ID: 45, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{
		OpenAIWS403ThresholdExtraKey: 1, OpenAIWS403BackoffMSExtraKey: 400000,
	}}
	req := openAIWSAcquireRequest{Account: account, httpWSRoute: sha256.Sum256([]byte("route"))}
	ap := &openAIWSAccountPool{}
	forbidden := &openAIWSDialError{StatusCode: http.StatusForbidden}
	now := time.Unix(1000, 0)
	require.True(t, ap.recordHTTPWSDialLocked(req, forbidden, now))
	now = now.Add(400 * time.Second)
	require.False(t, ap.httpWSDialPausedLocked(req, now))
	require.True(t, ap.recordHTTPWSDialLocked(req, forbidden, now))
	require.True(t, ap.httpWSDialPausedLocked(req, now.Add(599*time.Second)))
	require.False(t, ap.httpWSDialPausedLocked(req, now.Add(600*time.Second)))
	now = now.Add(600 * time.Second)
	require.True(t, ap.recordHTTPWSDialLocked(req, forbidden, now))
	now = now.Add(time.Second)
	require.False(t, ap.recordHTTPWSDialLocked(req, nil, now))
	require.False(t, ap.httpWSDialPausedLocked(req, now))
	require.True(t, ap.recordHTTPWSDialLocked(req, forbidden, now))
	require.False(t, ap.httpWSDialPausedLocked(req, now.Add(400*time.Second)))
}

func TestHTTPWSForbiddenAccountChangesAndImmediateHTTP(t *testing.T) {
	svc, account, upstream := newHTTPWSPolicyTestService(t, "https://unused.example")
	account.Type = AccountTypeOAuth
	account.Credentials = map[string]any{"access_token": "oauth-test-token"}
	account.Extra = map[string]any{
		"openai_oauth_responses_websockets_v2_mode": OpenAIWSIngressModeCtxPool,
		OpenAIWSConnectRetryCountExtraKey:           3,
		OpenAIWSDialBurstExtraKey:                   13,
		OpenAIWS403ThresholdExtraKey:                1,
		OpenAIWS403BackoffMSExtraKey:                9000,
	}
	d := &httpWSTestDialer{status: 403}
	svc.getOpenAIWSConnPool().setClientDialerForTest(d)
	call := func(dials int) {
		t.Helper()
		before := len(upstream.requests)
		c, _ := newHTTPWSPolicyTestContext("/v1/responses")
		upstream.resp.Body = io.NopCloser(strings.NewReader(httpWSPolicyResponse))
		result, err := svc.Forward(t.Context(), c, account, []byte(`{"model":"gpt-6.1-sol","stream":false,"instructions":"Answer briefly","input":"hello"}`))
		require.NoError(t, err)
		require.False(t, result.OpenAIWSMode)
		require.Len(t, upstream.requests, before+1)
		require.Equal(t, dials, d.count)
	}
	call(1)
	call(1)
	account.Extra[OpenAIWS403BackoffEnabledExtraKey] = false
	call(5)
	account.Extra[OpenAIWS403BackoffEnabledExtraKey] = true
	account.Extra[OpenAIWS403ThresholdExtraKey] = 3
	call(8)
	call(8)
	account.Extra[OpenAIWS403ThresholdExtraKey] = 5
	call(12) // normal dial budget first
	call(13) // threshold reached across requests
}

func TestHTTPWSForbiddenUsesRollingWindowAndAccountDuration(t *testing.T) {
	account := &Account{ID: 45, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{
		OpenAIWS403WindowMSExtraKey: 2000, OpenAIWS403ThresholdExtraKey: 3, OpenAIWS403BackoffMSExtraKey: 725,
	}}
	req := openAIWSAcquireRequest{Account: account, httpWSRoute: sha256.Sum256([]byte("key"))}
	ap := &openAIWSAccountPool{}
	now := time.Now()
	for _, offset := range []time.Duration{0, 1300, 2100} {
		require.False(t, ap.recordHTTPWSDialLocked(req, &openAIWSDialError{StatusCode: 403}, now.Add(offset*time.Millisecond)))
	}
	at := now.Add(3100 * time.Millisecond)
	require.True(t, ap.recordHTTPWSDialLocked(req, &openAIWSDialError{StatusCode: 403}, at))
	require.True(t, ap.httpWSDialPausedLocked(req, at.Add(724*time.Millisecond)))
	require.False(t, ap.httpWSDialPausedLocked(req, at.Add(725*time.Millisecond)))
}

func TestHTTPWSForbiddenIsolatedFromWrappedConcurrency(t *testing.T) {
	d := &httpWSTestDialer{status: 403, errorBody: `{"error":{"message":"Too many concurrent requests"}}`}
	s, account := newHTTPWSTestService(t, d)
	account.Extra = map[string]any{OpenAIWSConnectRetryCountExtraKey: 2, OpenAIWSDialBurstExtraKey: 6}
	for range 2 {
		req, attempt := newHTTPWSTestRequest(t, "wrapped", `{"input":[]}`)
		_, handled, err := s.connectOpenAIHTTPWSPool(req, "", account, attempt)
		require.NoError(t, err)
		require.False(t, handled)
	}
	require.Equal(t, 6, d.count)
}
