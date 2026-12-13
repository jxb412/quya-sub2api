package service

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestHTTPWSNoQueueOnBusyOrIncompatibleConnection(t *testing.T) {
	d := &httpWSTestDialer{}
	svc, account := newHTTPWSTestService(t, d)
	req, _ := newHTTPWSTestRequest(t, "primary", `{"input":[]}`)
	active, err := svc.doOpenAIHTTPWSPool(req, "", account)
	require.NoError(t, err)
	defer func() { _ = active.Body.Close() }()
	for _, scope := range []string{"primary", "different"} {
		next, attempt := newHTTPWSTestRequest(t, scope, `{"input":[]}`)
		before := svc.openaiWSPool.SnapshotMetrics()
		resp, handled, err := svc.connectOpenAIHTTPWSPool(next, "", account, attempt)
		require.NoError(t, err)
		require.Nil(t, resp)
		require.False(t, handled)
		require.True(t, attempt.fallback.Load())
		require.False(t, attempt.sent.Load())
		after := svc.openaiWSPool.SnapshotMetrics()
		require.Equal(t, before.AcquireQueueWaitTotal, after.AcquireQueueWaitTotal)
		require.Equal(t, before.AcquireTotal+1, after.AcquireTotal)
	}
	require.Equal(t, 1, d.count)
	require.Len(t, d.conns[0].writes, 1)
}

func TestHTTPWSUnsupportedRoutesOnlyMatchingHandshakesToHTTP(t *testing.T) {
	for _, status := range []int{400, 404, 405, 426, 501} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			d := &httpWSTestDialer{status: status}
			svc, account := newHTTPWSTestService(t, d)
			account.Extra = map[string]any{OpenAIWSDialBurstExtraKey: 5}
			try := func(session, proxy, token string) {
				t.Helper()
				req, attempt := newHTTPWSTestRequest(t, session, `{"input":[]}`)
				req.Header.Set("Session_id", session)
				req.Header.Set("Authorization", token)
				resp, handled, err := svc.connectOpenAIHTTPWSPool(req, proxy, account, attempt)
				require.NoError(t, err)
				require.False(t, handled)
				require.Nil(t, resp)
				require.False(t, attempt.sent.Load())
				require.True(t, attempt.fallback.Load())
			}
			try("one", "", "Bearer test")
			try("two", "", "Bearer test")
			require.Equal(t, 1, d.count)
			try("two", "http://proxy.example", "Bearer test")
			try("two", "", "Bearer changed")
			require.Equal(t, 3, d.count)
			account.Extra[OpenAIWSUnsupportedCacheEnabledExtraKey] = false
			try("one", "", "Bearer test")
			try("one", "", "Bearer test")
			require.Equal(t, 5, d.count, "disabled cache should try WS once per request")
		})
	}
}

func TestHTTPWSUnsupportedCacheExpiresWithoutExtendingOnHit(t *testing.T) {
	ap := &openAIWSAccountPool{}
	key := openAIHTTPWSCapabilityKey("wss://example.com", "", "", nil)
	now := time.Now()
	ap.rememberUnsupported(key, now)
	require.True(t, ap.skipUnsupported(key, 60*time.Second, now.Add(15*time.Second)))
	require.False(t, ap.skipUnsupported(key, 60*time.Second, now.Add(60*time.Second)))
	ap.rememberUnsupported(key, now)
	require.False(t, ap.skipUnsupported(key, 2*time.Second, now.Add(3*time.Second)))
}
