package service

import (
	"context"
	"encoding/json"
	"math"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	OpenAIOAuth429RetryEnabledExtraKey          = "openai_oauth_429_retry_enabled"
	OpenAIOAuth429RetryCountExtraKey            = "openai_oauth_429_retry_count"
	OpenAIOAuth429RetryIntervalMSExtraKey       = "openai_oauth_429_retry_interval_ms"
	OpenAIOAuth429APIKeyFallbackEnabledExtraKey = "openai_oauth_429_api_key_fallback_enabled"
)

var openAIOAuth429PolicyExtraKeys = [...]string{
	OpenAIOAuth429RetryEnabledExtraKey,
	OpenAIOAuth429RetryCountExtraKey,
	OpenAIOAuth429RetryIntervalMSExtraKey,
	OpenAIOAuth429APIKeyFallbackEnabledExtraKey,
}

// OpenAIOAuth429RetryLimit implements Quya's per-account ordinary 429 policy
// (2026-12-02). Missing settings preserve three retries; disabling retries
// affects only this request and never introduces an account cooldown.
func (a *Account) OpenAIOAuth429RetryLimit() int {
	if !a.IsOpenAIOAuthLike() {
		return 0
	}
	if enabled, ok := a.Extra[OpenAIOAuth429RetryEnabledExtraKey].(bool); ok && !enabled {
		return 0
	}
	if count, ok := openAIOAuth429RetryCount(a.Extra[OpenAIOAuth429RetryCountExtraKey]); ok {
		return count
	}
	return openAIOAuth429MaxSameAccountRetries
}

func (a *Account) OpenAIOAuth429RetryInterval() time.Duration {
	if a.IsOpenAIOAuthLike() {
		if ms, ok := openAIRetryPolicyInt(a.Extra[OpenAIOAuth429RetryIntervalMSExtraKey], 0, 60000); ok {
			return time.Duration(ms) * time.Millisecond
		}
	}
	return openAIOAuth429SameAccountRetryDelay
}

func (a *Account) OpenAIOAuth429APIKeyFallbackEnabled() bool {
	if !a.IsOpenAIOAuthLike() {
		return false
	}
	enabled, _ := a.Extra[OpenAIOAuth429APIKeyFallbackEnabledExtraKey].(bool)
	return enabled
}

func openAIOAuth429RetryCount(raw any) (int, bool) {
	return openAIRetryPolicyInt(raw, 1, 10)
}

// Accept integral JSON numbers and the native integer forms used by internal
// callers. Reject fractional, string, nonfinite and out-of-range values rather
// than truncating/clamping them into a different operator policy.
func openAIRetryPolicyInt(raw any, minValue, maxValue int) (int, bool) {
	var value float64
	switch v := raw.(type) {
	case int:
		value = float64(v)
	case int64:
		value = float64(v)
	case float64:
		value = v
	case json.Number:
		parsed, err := v.Float64()
		if err != nil {
			return 0, false
		}
		value = parsed
	default:
		return 0, false
	}
	if math.IsNaN(value) || value < float64(minValue) || value > float64(maxValue) || math.Trunc(value) != value {
		return 0, false
	}
	return int(value), true
}

func hasOpenAIOAuth429PolicyExtra(extra map[string]any) bool {
	for _, key := range openAIOAuth429PolicyExtraKeys {
		if _, ok := extra[key]; ok {
			return true
		}
	}
	return false
}

// ValidateOpenAIOAuth429Extra validates only provided fields, so bulk/key-level
// patches cannot reset omitted settings. No schema migration is required.
func ValidateOpenAIOAuth429Extra(platform, accountType string, extra map[string]any) error {
	if !hasOpenAIOAuth429PolicyExtra(extra) {
		return nil
	}
	if platform != PlatformOpenAI || (accountType != AccountTypeOAuth && accountType != AccountTypeSetupToken) {
		return infraerrors.BadRequest("OPENAI_OAUTH_429_TARGET_INVALID", "OAuth 429 settings require an OpenAI OAuth or setup-token account")
	}
	for _, key := range []string{OpenAIOAuth429RetryEnabledExtraKey, OpenAIOAuth429APIKeyFallbackEnabledExtraKey} {
		if raw, exists := extra[key]; exists {
			if _, ok := raw.(bool); !ok {
				return infraerrors.BadRequest("OPENAI_OAUTH_429_POLICY_INVALID", key+" must be a boolean")
			}
		}
	}
	if raw, exists := extra[OpenAIOAuth429RetryIntervalMSExtraKey]; exists {
		if _, ok := openAIRetryPolicyInt(raw, 0, 60000); !ok {
			return infraerrors.BadRequest("OPENAI_OAUTH_429_POLICY_INVALID", OpenAIOAuth429RetryIntervalMSExtraKey+" must be an integer from 0 to 60000")
		}
	}
	if raw, exists := extra[OpenAIOAuth429RetryCountExtraKey]; exists {
		if _, ok := openAIOAuth429RetryCount(raw); !ok {
			return infraerrors.BadRequest("OPENAI_OAUTH_429_POLICY_INVALID", OpenAIOAuth429RetryCountExtraKey+" must be an integer from 1 to 10")
		}
	}
	return nil
}

func preserveOpenAIRetryPolicyExtra(current, incoming map[string]any, keys []string) {
	for _, key := range keys {
		if _, provided := incoming[key]; !provided {
			if value, exists := current[key]; exists {
				incoming[key] = value
			}
		}
	}
}

type openAIOAuth429APIKeyFallbackContextKey struct{}
type openAIOAuth429FallbackGroupKey struct{}

// WithOpenAIOAuth429APIKeyFallback restricts subsequent selection to OpenAI API
// Key accounts, after the handler exhausts the originating OAuth retry budget.
// It does not relax any group, model, capability, risk or concurrency checks.
func WithOpenAIOAuth429APIKeyFallback(ctx context.Context, enabled bool) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if openAIOAuth429APIKeyFallbackFromContext(ctx) == enabled {
		return ctx
	}
	return context.WithValue(ctx, openAIOAuth429APIKeyFallbackContextKey{}, enabled)
}

// WithOpenAIOAuth429FallbackGroup pins a key fallback to its request group,
// even if an installation normally shares the whole pool in simple mode.
func WithOpenAIOAuth429FallbackGroup(ctx context.Context, groupID *int64) context.Context {
	ctx = WithOpenAIOAuth429APIKeyFallback(ctx, true)
	var group int64
	if groupID != nil {
		group = *groupID
	}
	if existing, ok := ctx.Value(openAIOAuth429FallbackGroupKey{}).(int64); ok && existing == group {
		return ctx
	}
	return context.WithValue(ctx, openAIOAuth429FallbackGroupKey{}, group)
}

// OpenAIOAuth429FallbackMatchesGroup is also checked on the final refreshed
// account, after any scheduler snapshot or profit-control refresh.
func (a *Account) OpenAIOAuth429FallbackMatchesGroup(groupID *int64) bool {
	return a != nil && a.IsOpenAIApiKey() && a.matchesSchedulingGroup(groupID)
}

func openAIOAuth429APIKeyFallbackAllowsAccount(ctx context.Context, account *Account) bool {
	if !openAIOAuth429APIKeyFallbackFromContext(ctx) {
		return true
	}
	if account == nil || !account.IsOpenAIApiKey() {
		return false
	}
	if group, ok := ctx.Value(openAIOAuth429FallbackGroupKey{}).(int64); ok {
		if group == 0 {
			return account.OpenAIOAuth429FallbackMatchesGroup(nil)
		}
		return account.OpenAIOAuth429FallbackMatchesGroup(&group)
	}
	return true
}

func openAIOAuth429APIKeyFallbackFromContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	enabled, _ := ctx.Value(openAIOAuth429APIKeyFallbackContextKey{}).(bool)
	return enabled
}
