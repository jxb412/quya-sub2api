package service

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// ModelRequestCounter admits every matching rule atomically and reports the
// seconds remaining until the next available slot (zero when accepted).
type ModelRequestCounter interface {
	Admit(ctx context.Context, userID int64, rules []ModelRequestLimitRule) (int, error)
}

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
	counter  ModelRequestCounter
}

// SetModelRequestLimiter is called once when wiring the gateway.
func (s *BillingCacheService) SetModelRequestLimiter(settings *SettingService, counter ModelRequestCounter) {
	s.modelLimiter = &modelRequestLimiter{settings: settings, counter: counter}
}

// Call once per client request or WS turn, outside account selection and retries.
func (s *BillingCacheService) CheckModelRequestLimit(ctx context.Context, userID int64, models ...string) *ModelRequestLimitError {
	if s == nil || s.modelLimiter == nil || userID <= 0 {
		return nil
	}
	l := s.modelLimiter
	rules := l.settings.GetModelRequestLimits(ctx)
	var matched []ModelRequestLimitRule
	for _, rule := range rules {
		if rule.Enabled && matchesRequestModel(rule.Models, models) {
			matched = append(matched, rule)
		}
	}
	if len(matched) == 0 {
		return nil
	}
	wait, err := l.counter.Admit(ctx, userID, matched)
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
