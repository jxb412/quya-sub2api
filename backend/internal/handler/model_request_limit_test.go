//go:build unit

package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestModelRequestLimitMultiNodeRollingWindow(t *testing.T) {
	server := miniredis.RunT(t)
	start := time.Unix(1797407999, 0)
	server.SetTime(start)
	nodes := make([]*service.BillingCacheService, 3)
	for i := range nodes {
		client := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
		t.Cleanup(func() { _ = client.Close() })
		nodes[i] = new(service.BillingCacheService)
		nodes[i].SetModelRequestLimiter(service.NewSettingService(nil, nil), repository.NewModelRequestCounter(client))
	}
	const attempts = 30
	result := make(chan *service.ModelRequestLimitError, attempts)
	for i := range attempts {
		go func() {
			m := []string{"gpt-6-luna", "GPT-5.6-LUNA"}[i%2]
			result <- nodes[i%3].CheckModelRequestLimit(t.Context(), 7, m, m)
		}()
	}
	var accepted int
	for range attempts {
		if err := <-result; err != nil {
			require.Equal(t, http.StatusBadRequest, err.StatusCode())
			require.Equal(t, 60, err.RetryAfter)
		} else {
			accepted++
		}
	}
	require.Equal(t, 10, accepted)
	server.SetTime(start.Add(59 * time.Second))
	require.Nil(t, nodes[1].CheckModelRequestLimit(t.Context(), 8, "gpt-6-luna"))
	require.Nil(t, nodes[1].CheckModelRequestLimit(t.Context(), 7, "gpt-6.3-astra"))
	err := nodes[1].CheckModelRequestLimit(t.Context(), 7, "alias", "gpt-6-luna")
	require.NotNil(t, err)
	require.Equal(t, 1, err.RetryAfter)
	server.SetTime(start.Add(time.Minute))
	require.Nil(t, nodes[0].CheckModelRequestLimit(t.Context(), 7, "gpt-5.6-luna"))
}

func TestModelRequestLimitHTTP(t *testing.T) {
	_, upstream, router := newOAuth429HandlerFixture(t)
	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	upstream.billing.SetModelRequestLimiter(service.NewSettingService(nil, nil), repository.NewModelRequestCounter(client))
	for range 10 {
		require.Nil(t, upstream.billing.CheckModelRequestLimit(t.Context(), 903, "gpt-5.6-luna"))
	}
	for _, path := range []string{"responses", "messages", "chat/completions"} {
		body := `{"model":"gpt-6-luna","input":"hi","messages":[{"role":"user","content":"hi"}],"stream":true,"max_tokens":10}`
		req := httptest.NewRequest(http.MethodPost, "/openai/v1/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), "Luna 调用频率受到限制")
		require.Contains(t, rec.Body.String(), "invalid_request_error")
		require.NotEmpty(t, rec.Header().Get("Retry-After"))
		require.Contains(t, rec.Body.String(), "model_rate_limit_exceeded")
	}
	require.Empty(t, upstream.accountHits())
	require.Empty(t, upstream.usageLogs)
}
