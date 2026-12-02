//go:build unit

package handler

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIUp027AlphaSearchRejectionKeepsOAuthAPIKeyBudget(t *testing.T) {
	repo, upstream, router := newOAuth429HandlerFixture(t)
	configureOAuth429APIKeyFallbackFixture(repo, true)
	repo.accounts[0].Extra["openai_oauth_429_retry_enabled"] = false
	for i := 2; i < len(repo.accounts); i++ {
		repo.accounts[i].Credentials["pool_mode_retry_status_codes"] = []any{400}
	}
	upstream.respond = func(id int64, _ int) (int, string, string) {
		if id == 1 {
			return http.StatusTooManyRequests, oauth429TestBody, "application/json"
		}
		return http.StatusBadRequest, alphaSearchRejection(id), "application/problem+json"
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/alpha/search", false))

	require.Equal(t, []int64{1, 3, 4}, upstream.accountHits())
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, alphaSearchRejection(4), rec.Body.String())
	require.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
	require.Empty(t, repo.rateLimitedAccountIDs())
	require.Empty(t, upstream.usageLogs)
	require.Equal(t, atomic.LoadInt32(&upstream.acquired), atomic.LoadInt32(&upstream.slots.releaseAccountCalled))
}

func TestOpenAIUp027OAuthFallbackRetryAfterUsesFinalFailure(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		body       string
		retryAfter string
	}{
		{"rate limit", http.StatusTooManyRequests, `{"error":{"code":"rate_limit_exceeded","headers":{"retry-after":"7"}}}`, "7"},
		{"server failure", http.StatusInternalServerError, `{"error":{"message":"upstream unavailable","headers":{"retry-after":"999"}}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, upstream, router := newOAuth429HandlerFixture(t)
			configureOAuth429APIKeyFallbackFixture(repo, true)
			repo.accounts[0].Extra["openai_oauth_429_retry_enabled"] = false
			upstream.respond = func(id int64, _ int) (int, string, string) {
				if id == 4 {
					return tc.status, tc.body, "application/json"
				}
				return http.StatusTooManyRequests, `{"error":{"code":"rate_limit_exceeded","headers":{"retry-after":"999"}}}`, "application/json"
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", false))

			require.Equal(t, []int64{1, 3, 4}, upstream.accountHits())
			require.Equal(t, tc.retryAfter, rec.Header().Get("Retry-After"))
			require.NotContains(t, repo.rateLimitedAccountIDs(), int64(1))
			require.Empty(t, upstream.usageLogs)
		})
	}
}
