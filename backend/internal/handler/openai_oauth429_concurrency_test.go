//go:build unit

package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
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

func TestOpenAIOAuth429HandlerDefaultInputLimitPrecedesRetry(t *testing.T) {
	repo, upstream, router := newOAuth429HandlerFixture(t)
	configureOAuth429APIKeyFallbackFixture(repo, true)
	body := `{"model":"gpt-6.3-astra","messages":[{"role":"user","content":"` + strings.Repeat(" 123", 470000) + `"}]}`
	req := httptest.NewRequest(http.MethodPost, "/openai/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "context_length_exceeded")
	require.Contains(t, rec.Body.String(), "922000")
	require.Empty(t, upstream.accountHits())
	require.Empty(t, upstream.usageLogs)
}

func TestOpenAIOAuth429HandlerLocalWSPayloadRetriesHTTPOnce(t *testing.T) {
	body := `{"model":"gpt-5.2","stream":true,"input":"` + strings.Repeat("a", 16<<20) + `"}`
	for _, tc := range []struct {
		name          string
		retry         bool
		firstKeyFails bool
		wantHits      []int64
	}{
		{"retry then key", true, false, []int64{1, 3}},
		{"disabled", false, false, []int64{3}},
		{"second key", false, true, []int64{3, 4}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, upstream, router := newOAuth429HandlerFixture(t, func(cfg *config.Config) {
				ws := &cfg.Gateway.OpenAIWS
				ws.Enabled, ws.OAuthEnabled, ws.ModeRouterV2Enabled, ws.ResponsesWebsocketsV2 = true, true, true, true
			})
			configureOAuth429APIKeyFallbackFixture(repo, true)
			// This fixture deliberately exceeds the local cap to exercise the WS byte limit.
			for i := range repo.accounts {
				repo.accounts[i].Extra["openai_input_limit_enabled"] = false
			}
			repo.accounts[0].Extra["openai_oauth_responses_websockets_v2_mode"] = "ctx_pool"
			repo.accounts[0].Extra["openai_oauth_429_retry_enabled"] = tc.retry
			upstream.respond = func(id int64, _ int) (int, string, string) {
				if id == 1 || (id == 3 && tc.firstKeyFails) {
					return http.StatusTooManyRequests, oauth429TestBody, "application/json"
				}
				return oauth429SuccessResponse()
			}
			req := httptest.NewRequest(http.MethodPost, "/openai/v1/responses", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, tc.wantHits, upstream.accountHits(), "no extra retry after the sole HTTP retry or on an API key")
			require.Equal(t, http.StatusOK, rec.Code)
			require.Contains(t, rec.Body.String(), "resp_retry_success")
			require.Len(t, upstream.usageLogs, 1)
			require.Equal(t, tc.wantHits[len(tc.wantHits)-1], (<-upstream.usageLogs).AccountID)
			require.NotContains(t, repo.rateLimitedAccountIDs(), int64(1))
		})
	}
}

func TestOpenAIOAuth429ResponsesOnlyDeliverSuccessfulAttempt(t *testing.T) {
	const rejection = `"error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later."}`
	const failed = `{"type":"response.failed","response":{"status":"failed","usage":{"input_tokens":7},"output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"bad_fragment"}]}],` + rejection + `}}`
	const delta = "data: " + `{"type":"response.output_text.delta","delta":"already_visible"}` + "\n\n"
	for _, tc := range []struct {
		name    string
		stream  bool
		status  int
		body    string
		visible bool
	}{
		{"http", true, 503, `{"usage":{"input_tokens":7},` + rejection + `}`, false},
		{"stream", true, 200, "data: " + failed + "\n\n", false},
		{"buffered", false, 200, delta + "data: " + failed + "\n\n", false},
		{"delivered", true, 200, delta + "data: " + failed + "\n\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, upstream, router := newOAuth429HandlerFixture(t)
			configureOAuth429APIKeyFallbackFixture(repo, true)
			repo.accounts[0].Extra["openai_oauth_429_retry_interval_ms"] = 0
			upstream.respond = func(_ int64, total int) (int, string, string) {
				if total != 1 {
					return oauth429SuccessResponse()
				}
				if tc.status == 503 {
					return tc.status, tc.body, "application/json"
				}
				return tc.status, tc.body, "text/event-stream"
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", tc.stream))
			if tc.visible {
				require.Equal(t, []int64{1}, upstream.accountHits())
				require.Contains(t, rec.Body.String(), "already_visible")
				require.NotContains(t, rec.Body.String(), "resp_retry_success")
				return
			}
			require.Equal(t, []int64{1, 1}, upstream.accountHits())
			require.Contains(t, rec.Body.String(), "resp_retry_success")
			require.NotContains(t, rec.Body.String(), "bad_fragment")
			require.NotContains(t, rec.Body.String(), "already_visible")
			require.Len(t, upstream.usageLogs, 1)
			require.EqualValues(t, 1, (<-upstream.usageLogs).InputTokens)
		})
	}
}

func TestOpenAIOAuth429HandlerOverloadSharesBudgetWithOrdinary429(t *testing.T) {
	repo, upstream, router := newOAuth429HandlerFixture(t)
	configureOAuth429APIKeyFallbackFixture(repo, true)
	upstream.respond = func(id int64, total int) (int, string, string) {
		if id != 1 {
			return oauth429SuccessResponse()
		}
		if total == 1 {
			return http.StatusServiceUnavailable, `{"error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later."}}`, "application/json"
		}
		return http.StatusTooManyRequests, oauth429TestBody, "application/json"
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", false))
	require.Equal(t, []int64{1, 1, 3}, upstream.accountHits(), "the overload spent the sole retry, so the 429 must go directly to the first eligible API key")
	require.GreaterOrEqual(t, upstream.times[1].Sub(upstream.times[0]), 490*time.Millisecond)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "resp_retry_success")
	require.Empty(t, repo.rateLimitedAccountIDs())
	require.Empty(t, repo.setTempIDs)
	require.Len(t, upstream.usageLogs, 1)
	require.EqualValues(t, 3, (<-upstream.usageLogs).AccountID)
}

func TestOpenAIOAuth429HandlerPayloadAndOverloadWithRetriesDisabled(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		ct     string
	}{
		{"HTTP-payload", http.StatusBadGateway, `{"error":{"message":"HTTP Responses WebSocket payload exceeds the message limit or cannot be read"}}`, "application/json"},
		{"SSE-overload-before-output", http.StatusOK, "data: " + `{"type":"response.created","response":{"id":"resp_rejected"}}` + "\n\n" +
			"data: " + `{"type":"response.failed","response":{"id":"resp_rejected","status":"failed","error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later."}}}` + "\n\n", "text/event-stream"},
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
			require.Equal(t, []int64{1, 3}, upstream.accountHits(), "skip the original account and the higher priority OAuth account")
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.NotContains(t, rec.Body.String(), "resp_rejected")
			require.Contains(t, rec.Body.String(), "resp_retry_success")
			require.Empty(t, repo.rateLimitedAccountIDs())
			require.Empty(t, repo.setTempIDs)
			require.Len(t, upstream.usageLogs, 1)
		})
	}
}
