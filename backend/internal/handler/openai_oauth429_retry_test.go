//go:build unit

package handler

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const oauth429TestBody = `{"error":{"code":"rate_limit_exceeded","message":"Too many requests, retry later"}}`

type oauth429HandlerUpstream struct {
	service.HTTPUpstream
	billing   *service.BillingCacheService
	mu        sync.Mutex
	hits      []int64
	times     []time.Time
	acquired  int32
	slots     *concurrencyCacheMock
	heldSlots []int32
	usageLogs chan *service.UsageLog
	respond   func(accountID int64, total int) (int, string, string)
}

func (u *oauth429HandlerUpstream) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	_, _ = io.Copy(io.Discard, req.Body)
	u.mu.Lock()
	u.hits = append(u.hits, accountID)
	u.times = append(u.times, time.Now())
	if u.slots != nil {
		u.heldSlots = append(u.heldSlots, atomic.LoadInt32(&u.acquired)-atomic.LoadInt32(&u.slots.releaseAccountCalled))
	}
	total := len(u.hits)
	u.mu.Unlock()
	status, body, contentType := http.StatusTooManyRequests, oauth429TestBody, "application/json"
	if u.respond != nil {
		status, body, contentType = u.respond(accountID, total)
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {contentType}},
		Body: io.NopCloser(strings.NewReader(body))}, nil
}

func (u *oauth429HandlerUpstream) accountHits() []int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]int64(nil), u.hits...)
}

func oauth429SuccessResponse() (int, string, string) {
	return http.StatusOK, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_retry_success\",\"object\":\"response\",\"model\":\"gpt-5.2\",\"status\":\"completed\",\"output\":[{\"id\":\"msg_success\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"ok\"}]}],\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n", "text/event-stream"
}

func newOAuth429HandlerFixture(t *testing.T, configure ...func(*config.Config)) (*grokCredentialHandlerRepo, *oauth429HandlerUpstream, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	repo := &grokCredentialHandlerRepo{missingOnGet: map[int64]bool{}}
	for i := 1; i <= 5; i++ {
		repo.accounts = append(repo.accounts, service.Account{
			ID: int64(i), GroupIDs: []int64{901}, Name: fmt.Sprintf("oauth-%d", i), Platform: service.PlatformOpenAI,
			Type: service.AccountTypeOAuth, Status: service.StatusActive, Schedulable: true,
			Concurrency: 1, Priority: i,
			Credentials: map[string]any{"access_token": "test-only-placeholder", "expires_at": time.Now().Add(time.Hour).Format(time.RFC3339)},
		})
	}
	upstream := &oauth429HandlerUpstream{usageLogs: make(chan *service.UsageLog, 20)}
	usageRepo := &openAIWSUsageHandlerUsageLogRepoStub{created: upstream.usageLogs}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	cfg.Gateway.MaxAccountSwitches = 10
	cfg.Default.RateMultiplier = 1
	for _, fn := range configure {
		fn(cfg)
	}
	billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	upstream.billing = billingCache
	rateLimit := service.NewRateLimitService(repo, nil, cfg, nil, nil)
	cache := &concurrencyCacheMock{
		acquireUserSlotFn: func(context.Context, int64, int, string) (bool, error) { return true, nil },
		acquireAccountSlotFn: func(context.Context, int64, int, string) (bool, error) {
			atomic.AddInt32(&upstream.acquired, 1)
			return true, nil
		},
	}
	upstream.slots = cache
	concurrency := service.NewConcurrencyService(cache)
	gateway := service.NewOpenAIGatewayService(repo, usageRepo, nil, nil, nil, nil, nil, cfg, nil, concurrency,
		service.NewBillingService(cfg, nil), rateLimit, billingCache, upstream, &service.DeferredService{},
		nil, nil, nil, nil, nil, nil, nil)
	h := NewOpenAIGatewayHandler(gateway, concurrency, billingCache, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
	groupID := int64(901)
	apiKey := &service.APIKey{ID: 902, GroupID: &groupID,
		User:  &service.User{ID: 903, Status: service.StatusActive},
		Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI, Status: service.StatusActive, AllowMessagesDispatch: true, AllowImageGeneration: true}}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), apiKey)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: apiKey.User.ID, Concurrency: 1})
		c.Next()
	})
	router.POST("/openai/v1/responses", h.Responses)
	router.GET("/openai/v1/responses", h.ResponsesWebSocket)
	router.POST("/openai/v1/chat/completions", h.ChatCompletions)
	router.POST("/openai/v1/messages", h.Messages)
	router.POST("/openai/v1/images/generations", h.Images)
	router.POST("/openai/v1/alpha/search", h.AlphaSearch)
	return repo, upstream, router
}

func oauth429HandlerRequest(path string, stream bool) *http.Request {
	body := fmt.Sprintf(`{"model":"gpt-5.2","input":"hello","messages":[{"role":"user","content":"hello"}],"max_tokens":32,"stream":%t}`, stream)
	if strings.Contains(path, "/images/") {
		body = `{"model":"gpt-image-1","prompt":"draw a cat","size":"1024x1024"}`
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func TestOpenAIOAuth429HandlerBoundedRetries(t *testing.T) {
	for _, path := range []string{"/openai/v1/responses", "/openai/v1/chat/completions", "/openai/v1/messages"} {
		t.Run(path, func(t *testing.T) {
			repo, upstream, router := newOAuth429HandlerFixture(t)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, oauth429HandlerRequest(path, false))
			require.Equal(t, []int64{1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3}, upstream.accountHits(), rec.Body.String())
			require.Empty(t, repo.rateLimitedAccountIDs(), "ordinary OAuth 429 retries must never persist account cooldowns")
			require.Equal(t, 3, repo.selectorCalls(), "same-account retries must not reenter the scheduler")
			require.EqualValues(t, 3, atomic.LoadInt32(&upstream.acquired))
			require.EqualValues(t, 3, atomic.LoadInt32(&upstream.slots.releaseAccountCalled))
			for _, held := range upstream.heldSlots {
				require.EqualValues(t, 1, held, "a retry must hold precisely its original account slot")
			}
			require.Empty(t, upstream.usageLogs, "429 failures must not be billed")
			for i := 1; i < len(upstream.times); i++ {
				if upstream.hits[i] == upstream.hits[i-1] {
					require.GreaterOrEqual(t, upstream.times[i].Sub(upstream.times[i-1]), 490*time.Millisecond)
				}
			}
			// A separate client request can immediately use the first account;
			// exclusion and retry counters belong only to the failed request.
			upstream.respond = func(_ int64, _ int) (int, string, string) { return oauth429SuccessResponse() }
			next := httptest.NewRecorder()
			router.ServeHTTP(next, oauth429HandlerRequest(path, false))
			require.Equal(t, http.StatusOK, next.Code, next.Body.String())
			hits := upstream.accountHits()
			require.Len(t, hits, 13)
			require.EqualValues(t, 1, hits[12], "no account cooldown must remain after the first request exhausts retries")
			require.Empty(t, repo.rateLimitedAccountIDs())
			require.Len(t, upstream.usageLogs, 1)
		})
	}
}

func TestOpenAIOAuth429HandlerStopsOnSuccess(t *testing.T) {
	for _, successAt := range []int{1, 3, 5} {
		t.Run(fmt.Sprint(successAt), func(t *testing.T) {
			_, upstream, router := newOAuth429HandlerFixture(t)
			upstream.respond = func(_ int64, total int) (int, string, string) {
				if total == successAt {
					return oauth429SuccessResponse()
				}
				return 429, oauth429TestBody, "application/json"
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", false))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Contains(t, rec.Body.String(), "resp_retry_success")
			require.Len(t, upstream.accountHits(), successAt)
			require.EqualValues(t, (successAt+3)/4, atomic.LoadInt32(&upstream.acquired))
			require.Equal(t, atomic.LoadInt32(&upstream.acquired), atomic.LoadInt32(&upstream.slots.releaseAccountCalled))
			require.Len(t, upstream.usageLogs, 1, "only the successful attempt records usage")
			usage := <-upstream.usageLogs
			require.EqualValues(t, 1, usage.InputTokens)
			require.EqualValues(t, 1, usage.OutputTokens)
		})
	}
}

func TestOpenAIOAuth429HandlerMessagesSSEBeforeContent(t *testing.T) {
	_, upstream, router := newOAuth429HandlerFixture(t)
	upstream.respond = func(id int64, _ int) (int, string, string) {
		if id != 1 {
			return oauth429SuccessResponse()
		}
		return 200, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_metadata_only\"}}\n\n" +
			"data: {\"type\":\"response.failed\",\"response\":{\"id\":\"resp_metadata_only\",\"status\":\"failed\",\"error\":{\"code\":\"rate_limit_exceeded\",\"message\":\"Too many requests, retry later\"}}}\n\n", "text/event-stream"
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/messages", true))
	require.Equal(t, []int64{1, 1, 1, 1, 2}, upstream.accountHits(), rec.Body.String())
	require.Contains(t, rec.Body.String(), "ok")
	require.Len(t, upstream.usageLogs, 1, "pre-content SSE metadata must not be billed")
	require.EqualValues(t, 2, atomic.LoadInt32(&upstream.slots.releaseAccountCalled))
}

func TestOpenAIOAuth429HandlerQuotaAndMixedPool(t *testing.T) {
	t.Run("quota skips same-account retries", func(t *testing.T) {
		repo, upstream, router := newOAuth429HandlerFixture(t)
		upstream.respond = func(_ int64, _ int) (int, string, string) {
			return 429, `{"error":{"code":"insufficient_quota","message":"Quota exhausted"}}`, "application/json"
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", false))
		require.Equal(t, []int64{1, 2, 3}, upstream.accountHits(), rec.Body.String())
		require.Equal(t, []int64{1, 2, 3}, repo.rateLimitedAccountIDs(), "explicit quota exhaustion still persists account cooldowns")
	})
	t.Run("API-key and 500 cannot reopen cross-account budget", func(t *testing.T) {
		repo, upstream, router := newOAuth429HandlerFixture(t)
		repo.accounts[1].Type = service.AccountTypeAPIKey
		repo.accounts[1].Credentials = map[string]any{"api_key": "test-only-placeholder", "base_url": "https://api.example.test"}
		upstream.respond = func(id int64, _ int) (int, string, string) {
			if id == 1 {
				return 429, oauth429TestBody, "application/json"
			}
			return 500, `{"error":{"message":"temporary upstream failure"}}`, "application/json"
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", false))
		require.Equal(t, []int64{1, 1, 1, 1, 2, 3}, upstream.accountHits(), rec.Body.String())
	})
	t.Run("429 followed by 500 still arms budget", func(t *testing.T) {
		_, upstream, router := newOAuth429HandlerFixture(t)
		upstream.respond = func(_ int64, total int) (int, string, string) {
			if total == 1 {
				return 429, oauth429TestBody, "application/json"
			}
			return 500, `{"error":{"message":"temporary upstream failure"}}`, "application/json"
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", false))
		require.Equal(t, []int64{1, 1, 2, 3}, upstream.accountHits(), rec.Body.String())
	})
}

func TestOpenAIOAuth429HandlerRechecksAdmission(t *testing.T) {
	for _, mutation := range []string{"disabled", "removed", "quota_cooldown", "sync_disabled"} {
		t.Run(mutation, func(t *testing.T) {
			repo, upstream, router := newOAuth429HandlerFixture(t)
			upstream.respond = func(id int64, total int) (int, string, string) {
				if total == 1 {
					repo.mu.Lock()
					switch mutation {
					case "disabled":
						repo.accounts[0].Schedulable = false
					case "removed":
						repo.missingOnGet[1] = true
					case "quota_cooldown":
						reset := time.Now().Add(time.Hour)
						repo.accounts[0].RateLimitResetAt = &reset
					case "sync_disabled":
						repo.accounts[0].Extra = map[string]any{"openai_disable_sync": true}
					}
					repo.mu.Unlock()
				}
				if id == 1 {
					return 429, oauth429TestBody, "application/json"
				}
				return oauth429SuccessResponse()
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", false))
			require.Equal(t, []int64{1, 2}, upstream.accountHits(), rec.Body.String())
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		})
	}
}

func TestOpenAIOAuth429HandlerCancellationAndSemanticOutput(t *testing.T) {
	t.Run("cancellation interrupts 500ms wait", func(t *testing.T) {
		_, upstream, router := newOAuth429HandlerFixture(t)
		started := make(chan struct{})
		upstream.respond = func(_ int64, total int) (int, string, string) {
			if total == 1 {
				close(started)
			}
			return 429, oauth429TestBody, "application/json"
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan struct{})
		go func() {
			defer close(done)
			router.ServeHTTP(httptest.NewRecorder(), oauth429HandlerRequest("/openai/v1/responses", false).WithContext(ctx))
		}()
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("upstream was not called")
		}
		time.Sleep(50 * time.Millisecond)
		cancel()
		select {
		case <-done:
		case <-time.After(300 * time.Millisecond):
			t.Fatal("retry wait ignored cancellation")
		}
		require.Equal(t, []int64{1}, upstream.accountHits())
	})
	t.Run("streamed semantic output is not replayed", func(t *testing.T) {
		_, upstream, router := newOAuth429HandlerFixture(t)
		upstream.respond = func(_ int64, _ int) (int, string, string) {
			return 200, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_partial\"}}\n\n" +
				"data: {\"type\":\"response.output_text.delta\",\"output_index\":0,\"content_index\":0,\"delta\":\"already sent\"}\n\n" +
				"data: {\"type\":\"response.failed\",\"response\":{\"id\":\"resp_partial\",\"status\":\"failed\",\"error\":{\"code\":\"rate_limit_exceeded\",\"message\":\"Too many requests\"}}}\n\n", "text/event-stream"
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", true))
		require.Equal(t, []int64{1}, upstream.accountHits(), rec.Body.String())
		require.Contains(t, rec.Body.String(), "already sent")
	})
}

func TestOpenAIOAuth429HandlerCustomRetryInterval(t *testing.T) {
	repo, upstream, router := newOAuth429HandlerFixture(t)
	repo.accounts[0].Extra = map[string]any{service.OpenAIOAuth429RetryIntervalMSExtraKey: 650}
	upstream.respond = func(_ int64, total int) (int, string, string) {
		if total == 1 {
			return http.StatusTooManyRequests, oauth429TestBody, "application/json"
		}
		return oauth429SuccessResponse()
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", false))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, []int64{1, 1}, upstream.accountHits())
	require.GreaterOrEqual(t, upstream.times[1].Sub(upstream.times[0]), 640*time.Millisecond)
}

func TestOpenAIOAuth429HandlerAccountRetrySettings(t *testing.T) {
	for _, path := range []string{"/openai/v1/responses", "/openai/v1/chat/completions", "/openai/v1/messages", "/openai/v1/images/generations", "/openai/v1/alpha/search"} {
		for _, enabled := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/enabled=%t", path, enabled), func(t *testing.T) {
				repo, upstream, router := newOAuth429HandlerFixture(t)
				for i := range repo.accounts {
					repo.accounts[i].Extra = map[string]any{
						service.OpenAIOAuth429RetryEnabledExtraKey:    enabled,
						service.OpenAIOAuth429RetryCountExtraKey:      1,
						service.OpenAIOAuth429RetryIntervalMSExtraKey: 0,
					}
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, oauth429HandlerRequest(path, false))
				expected := []int64{1, 2, 3}
				if enabled {
					expected = []int64{1, 1, 2, 2, 3, 3}
				}
				require.Equal(t, expected, upstream.accountHits(), rec.Body.String())
				require.Empty(t, repo.rateLimitedAccountIDs())
				require.Empty(t, upstream.usageLogs)
				require.Equal(t, atomic.LoadInt32(&upstream.acquired), atomic.LoadInt32(&upstream.slots.releaseAccountCalled))
			})
		}
	}
}

func configureOAuth429APIKeyFallbackFixture(repo *grokCredentialHandlerRepo, enabled bool) {
	for i := range repo.accounts {
		repo.accounts[i].Extra = map[string]any{"openai_oauth_429_retry_enabled": false}
	}
	repo.accounts[0].Extra = map[string]any{
		"openai_oauth_429_retry_enabled": true, "openai_oauth_429_retry_count": 1,
		"openai_oauth_429_api_key_fallback_enabled": enabled,
	}
	// Account 2 has better priority than every API key. Opting into fallback must
	// bypass it without changing group/model/slot admission for accounts 3–5.
	for i := 2; i < len(repo.accounts); i++ {
		repo.accounts[i].Type = service.AccountTypeAPIKey
		repo.accounts[i].Credentials = map[string]any{
			"api_key": "test-only-placeholder", "base_url": "https://api.example.test",
			"pool_mode": true, "pool_mode_retry_count": 5,
		}
	}
}

func TestOpenAIOAuth429HandlerAPIKeyFallback(t *testing.T) {
	for _, path := range []string{"/openai/v1/responses", "/openai/v1/chat/completions", "/openai/v1/messages", "/openai/v1/images/generations", "/openai/v1/alpha/search"} {
		for _, status := range []int{http.StatusTooManyRequests, http.StatusInternalServerError} {
			t.Run(fmt.Sprintf("%s/status=%d", path, status), func(t *testing.T) {
				repo, upstream, router := newOAuth429HandlerFixture(t)
				configureOAuth429APIKeyFallbackFixture(repo, true)
				upstream.respond = func(id int64, _ int) (int, string, string) {
					if id == 1 {
						return 429, oauth429TestBody, "application/json"
					}
					return status, `{"error":{"message":"temporary upstream failure"}}`, "application/json"
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, oauth429HandlerRequest(path, false))
				require.Equal(t, []int64{1, 1, 3, 4}, upstream.accountHits(), rec.Body.String())
				require.NotContains(t, repo.rateLimitedAccountIDs(), int64(1), "OAuth ordinary 429 remains free of cooldown")
				require.Empty(t, upstream.usageLogs)
				require.Equal(t, atomic.LoadInt32(&upstream.acquired), atomic.LoadInt32(&upstream.slots.releaseAccountCalled))
			})
		}
	}
}

func TestOpenAIOAuth429HandlerAPIKeyFallbackBoundaries(t *testing.T) {
	t.Run("disabled preserves original mixed-account selection", func(t *testing.T) {
		repo, upstream, router := newOAuth429HandlerFixture(t)
		configureOAuth429APIKeyFallbackFixture(repo, false)
		upstream.respond = func(id int64, _ int) (int, string, string) {
			if id == 2 {
				return oauth429SuccessResponse()
			}
			return 429, oauth429TestBody, "application/json"
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", false))
		require.Equal(t, []int64{1, 1, 2}, upstream.accountHits(), rec.Body.String())
		require.Equal(t, http.StatusOK, rec.Code)
		require.Len(t, upstream.usageLogs, 1)
	})
	t.Run("quota bypasses same-account and enters API-only selection", func(t *testing.T) {
		repo, upstream, router := newOAuth429HandlerFixture(t)
		configureOAuth429APIKeyFallbackFixture(repo, true)
		upstream.respond = func(id int64, _ int) (int, string, string) {
			if id == 1 {
				return 429, `{"error":{"code":"insufficient_quota"}}`, "application/json"
			}
			return 500, `{"error":{"message":"temporary failure"}}`, "application/json"
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", false))
		require.Equal(t, []int64{1, 3, 4}, upstream.accountHits(), rec.Body.String())
		require.Contains(t, repo.rateLimitedAccountIDs(), int64(1), "real quota cooldown remains")
	})
	t.Run("no API account does not fall back into OAuth", func(t *testing.T) {
		repo, upstream, router := newOAuth429HandlerFixture(t)
		repo.accounts[0].Extra = map[string]any{"openai_oauth_429_retry_enabled": false, "openai_oauth_429_api_key_fallback_enabled": true}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", false))
		require.Equal(t, []int64{1}, upstream.accountHits(), rec.Body.String())
		require.Equal(t, http.StatusTooManyRequests, rec.Code)
		require.Empty(t, upstream.usageLogs)
	})
	t.Run("429 followed by 500 keeps API-only fallback", func(t *testing.T) {
		repo, upstream, router := newOAuth429HandlerFixture(t)
		configureOAuth429APIKeyFallbackFixture(repo, true)
		upstream.respond = func(_ int64, total int) (int, string, string) {
			if total == 1 {
				return 429, oauth429TestBody, "application/json"
			}
			return 500, `{"error":{"message":"temporary failure"}}`, "application/json"
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", false))
		require.Equal(t, []int64{1, 1, 3, 4}, upstream.accountHits(), rec.Body.String())
	})
	t.Run("successful API fallback bills once and stops immediately", func(t *testing.T) {
		repo, upstream, router := newOAuth429HandlerFixture(t)
		configureOAuth429APIKeyFallbackFixture(repo, true)
		upstream.respond = func(id int64, _ int) (int, string, string) {
			if id == 3 {
				return oauth429SuccessResponse()
			}
			return 429, oauth429TestBody, "application/json"
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", false))
		require.Equal(t, []int64{1, 1, 3}, upstream.accountHits(), rec.Body.String())
		require.Equal(t, http.StatusOK, rec.Code)
		require.Contains(t, rec.Body.String(), "resp_retry_success")
		require.Len(t, upstream.usageLogs, 1)
		require.EqualValues(t, 3, (<-upstream.usageLogs).AccountID)
	})
	t.Run("policy switched off during delay stops the original account", func(t *testing.T) {
		repo, upstream, router := newOAuth429HandlerFixture(t)
		upstream.respond = func(id int64, total int) (int, string, string) {
			if total == 1 {
				repo.mu.Lock()
				repo.accounts[0].Extra = map[string]any{"openai_oauth_429_retry_enabled": false}
				repo.mu.Unlock()
			}
			if id != 1 {
				return oauth429SuccessResponse()
			}
			return 429, oauth429TestBody, "application/json"
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, oauth429HandlerRequest("/openai/v1/responses", false))
		require.Equal(t, []int64{1, 2}, upstream.accountHits(), rec.Body.String())
	})
}
