package service

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// Redis time is shared by all gateways. Check every matching rule before
// inserting into any of them. A denied request never extends the window.
// The UUID also makes retries of the same Redis command idempotent.
var modelRequestWindow = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1])*1000 + math.floor(tonumber(t[2])/1000)
local wait = 0
for i,key in ipairs(KEYS) do
  local window = tonumber(ARGV[2*i])*1000
  local cap = tonumber(ARGV[2*i+1])
  redis.call('ZREMRANGEBYSCORE', key, '-inf', now-window)
  local count = redis.call('ZCARD', key)
  if count >= cap and not redis.call('ZSCORE', key, ARGV[1]) then
    local first = redis.call('ZRANGE', key, count-cap, count-cap, 'WITHSCORES')
    wait = math.max(wait, tonumber(first[2])+window-now)
  end
end
if wait > 0 then return math.ceil(wait/1000) end
for i,key in ipairs(KEYS) do
  if redis.call('ZADD', key, 'NX', now, ARGV[1]) == 1 then
    redis.call('EXPIRE', key, tonumber(ARGV[2*i]))
  end
end
return 0
`)

type ModelRequestLimitError struct {
	RetryAfter  int
	unavailable bool
	model       string
}

func (e *ModelRequestLimitError) Error() string {
	if e.unavailable {
		return "Model rate limit check unavailable. Please retry shortly."
	}
	return fmt.Sprintf("%s 调用频率受到限制，请在 %d 秒后重试。", e.model, e.RetryAfter)
}

func (e *ModelRequestLimitError) Code() string {
	if e.unavailable {
		return "model_rate_limit_unavailable"
	}
	return "model_rate_limit_exceeded"
}

func (e *ModelRequestLimitError) StatusCode() int {
	if e.unavailable {
		return http.StatusServiceUnavailable
	}
	return http.StatusBadRequest
}

type modelRequestLimiter struct {
	settings *SettingService
	rdb      *redis.Client
}

// SetModelRequestLimiter is called once when wiring the gateway.
func (s *BillingCacheService) SetModelRequestLimiter(settings *SettingService, rdb *redis.Client) {
	s.modelLimiter = &modelRequestLimiter{settings: settings, rdb: rdb}
}

// Call once per client request or WS turn, outside account selection and retries.
func (s *BillingCacheService) CheckModelRequestLimit(ctx context.Context, userID int64, models ...string) *ModelRequestLimitError {
	if s == nil || s.modelLimiter == nil || userID <= 0 {
		return nil
	}
	l := s.modelLimiter
	rules := l.settings.GetModelRequestLimits(ctx)
	var keys []string
	var args []any
	for _, rule := range rules {
		if !rule.Enabled || !matchesRequestModel(rule.Models, models) {
			continue
		}
		if len(keys) == 0 {
			args = append(args, uuid.NewString())
		}
		// Same user hashes to the same Redis Cluster slot. Never include a group,
		// API key, host or upstream account in this quota.
		keys = append(keys, "quya:model-rpm:{"+strconv.FormatInt(userID, 10)+"}:"+rule.ID)
		args = append(args, rule.WindowSeconds, rule.MaxRequests)
	}
	if len(keys) == 0 {
		return nil
	}
	wait, err := modelRequestWindow.Run(ctx, l.rdb, keys, args...).Int()
	if err != nil {
		return &ModelRequestLimitError{RetryAfter: 1, unavailable: true}
	}
	if wait > 0 {
		name := "该模型"
		for _, model := range models {
			switch strings.ToLower(strings.TrimSpace(model)) {
			case "gpt-6-luna", "gpt-5.6-luna":
				name = "Luna"
			}
		}
		return &ModelRequestLimitError{RetryAfter: wait, model: name}
	}
	return nil
}

func matchesRequestModel(rule, models []string) bool {
	for _, m := range models {
		m = strings.TrimSpace(m)
		for _, allowed := range rule {
			if strings.EqualFold(m, allowed) {
				return true
			}
		}
	}
	return false
}
