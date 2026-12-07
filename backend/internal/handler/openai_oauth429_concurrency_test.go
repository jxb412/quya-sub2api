//go:build unit

package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOpenAIOAuth429HandlerWrappedConcurrencyUsesAccountPolicy(t *testing.T) {
	repo, upstream, router := newOAuth429HandlerFixture(t)
	configureOAuth429APIKeyFallbackFixture(repo, true)
	first := &repo.accounts[0]
	first.Credentials["refresh_token"] = "test-only-refresh"
	first.Extra["openai_oauth_429_retry_count"] = 2
	upstream.respond = func(id int64, _ int) (int, string, string) {
		if id == first.ID {
			return http.StatusUnauthorized, `{"error":{"type":"authentication_error","message":"Authentication failed: status 503, error: too many concurrent requests"}}`, "application/json"
		}
		if id == 3 {
			return http.StatusServiceUnavailable, `{"error":{"message":"Too many pending operations"}}`, "application/json"
		}
		return http.StatusTooManyRequests, oauth429TestBody, "application/json"
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", false))
	require.Equal(t, []int64{1, 1, 1, 3, 4}, upstream.accountHits(), "retry the original twice, then try two distinct API keys without retrying either")
	require.GreaterOrEqual(t, upstream.times[1].Sub(upstream.times[0]), 490*time.Millisecond)
	require.GreaterOrEqual(t, upstream.times[2].Sub(upstream.times[1]), 490*time.Millisecond)
	require.Equal(t, http.StatusTooManyRequests, rec.Code)
	require.Empty(t, repo.setTempIDs, "concurrency must not suspend OAuth for credential refresh")
	require.Empty(t, repo.errorIDs())
	require.NotContains(t, repo.rateLimitedAccountIDs(), first.ID)
	require.Empty(t, upstream.usageLogs, "failed attempts must not be billed")

	upstream.respond = func(_ int64, _ int) (int, string, string) { return oauth429SuccessResponse() }
	next := httptest.NewRecorder()
	router.ServeHTTP(next, oauth429HandlerRequest("/openai/v1/responses", false))
	require.Equal(t, http.StatusOK, next.Code, next.Body.String())
	require.Equal(t, []int64{1, 1, 1, 3, 4, 1}, upstream.accountHits(), "an independent request can immediately use the original OAuth")
	require.Len(t, upstream.usageLogs, 1)
}

func TestOpenAIOAuth429HandlerConcurrencyWithRetriesDisabled(t *testing.T) {
	const phrase = "TOO MANY pending operations"
	for _, tc := range []struct {
		name   string
		status int
		body   string
		ct     string
	}{
		{"HTTP", http.StatusUnauthorized, `{"error":{"message":"` + phrase + `"}}`, "application/json"},
		{"SSE-before-content", http.StatusOK, "data: " + `{"type":"response.failed","response":{"id":"resp_before_content","status":"failed","error":{"type":"authentication_error","message":"` + phrase + `"}}}` + "\n\n", "text/event-stream"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, upstream, router := newOAuth429HandlerFixture(t)
			configureOAuth429APIKeyFallbackFixture(repo, true)
			repo.accounts[0].Extra["openai_oauth_429_retry_enabled"] = false
			upstream.respond = func(id int64, _ int) (int, string, string) {
				if id == 1 {
					return tc.status, tc.body, tc.ct
				}
				return oauth429SuccessResponse()
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", tc.status == http.StatusOK))
			require.Equal(t, []int64{1, 3}, upstream.accountHits(), "skip same-account retry but respect the opted-in API-only fallback")
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Empty(t, repo.setTempIDs)
			require.Empty(t, repo.errorIDs())
			require.NotContains(t, repo.rateLimitedAccountIDs(), int64(1))
			require.Len(t, upstream.usageLogs, 1)
		})
	}
}

func TestOpenAIOAuth429HandlerConcurrencyDoesNotOverrideExplicitQuotaOrRevocation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"quota", http.StatusTooManyRequests, `{"error":{"code":"insufficient_quota","message":"Quota exhausted: too many concurrent requests"}}`},
		{"revoked", http.StatusUnauthorized, `{"error":{"code":"token_revoked","message":"Token revoked: too many concurrent requests"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, upstream, router := newOAuth429HandlerFixture(t)
			// With the fallback disabled, the next regular OAuth account is eligible.
			repo.accounts[0].Extra = map[string]any{"openai_oauth_429_retry_count": 2}
			upstream.respond = func(id int64, _ int) (int, string, string) {
				if id == 1 {
					return tc.status, tc.body, "application/json"
				}
				return oauth429SuccessResponse()
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", false))
			require.Equal(t, []int64{1, 2}, upstream.accountHits())
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			if tc.status == http.StatusUnauthorized {
				require.Contains(t, repo.errorIDs(), int64(1))
			} else {
				require.Contains(t, repo.rateLimitedAccountIDs(), int64(1))
			}
			require.Len(t, upstream.usageLogs, 1)
		})
	}
}
