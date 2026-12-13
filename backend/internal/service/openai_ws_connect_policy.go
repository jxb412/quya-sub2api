package service

import (
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	OpenAIWSConnectTimeoutMSExtraKey           = "openai_ws_connect_timeout_ms"
	OpenAIWSConnectRetryCountExtraKey          = "openai_ws_connect_retry_count"
	OpenAIWSDialRateExtraKey                   = "openai_ws_dial_rate"
	OpenAIWSDialBurstExtraKey                  = "openai_ws_dial_burst"
	OpenAIWSDialConcurrentExtraKey             = "openai_ws_dial_concurrent"
	OpenAIWSHTTPReplayEnabledExtraKey          = "openai_ws_http_replay_enabled"
	OpenAIWSUnsupportedCacheEnabledExtraKey    = "openai_ws_unsupported_cache_enabled"
	OpenAIWSUnsupportedCacheTTLSecondsExtraKey = "openai_ws_unsupported_cache_ttl_seconds"
	OpenAIWS403BackoffEnabledExtraKey          = "openai_ws_403_backoff_enabled"
	OpenAIWS403ThresholdExtraKey               = "openai_ws_403_threshold"
	OpenAIWS403WindowMSExtraKey                = "openai_ws_403_window_ms"
	OpenAIWS403BackoffMSExtraKey               = "openai_ws_403_backoff_ms"
)

var openAIWSConnectPolicyExtraKeys = [...]string{
	OpenAIWSConnectTimeoutMSExtraKey,
	OpenAIWSConnectRetryCountExtraKey,
	OpenAIWSDialRateExtraKey,
	OpenAIWSDialBurstExtraKey,
	OpenAIWSDialConcurrentExtraKey,
	OpenAIWSHTTPReplayEnabledExtraKey,
	OpenAIWSUnsupportedCacheEnabledExtraKey,
	OpenAIWSUnsupportedCacheTTLSecondsExtraKey,
}

var openAIWS403PolicyExtraKeys = [...]string{
	OpenAIWS403BackoffEnabledExtraKey,
	OpenAIWS403ThresholdExtraKey,
	OpenAIWS403WindowMSExtraKey,
	OpenAIWS403BackoffMSExtraKey,
}

// The HTTP ctx_pool adapter owns the route check. Keeping settings when
// switching transports lets administrators restore the same policy later.
func (a *Account) OpenAIWS403BackoffEnabled() bool {
	if !a.IsOpenAIOAuthLike() {
		return false
	}
	enabled, ok := a.Extra[OpenAIWS403BackoffEnabledExtraKey].(bool)
	return !ok || enabled
}

func (a *Account) OpenAIWS403Threshold() int {
	if a.IsOpenAIOAuthLike() {
		if count, ok := openAIRetryPolicyInt(a.Extra[OpenAIWS403ThresholdExtraKey], 1, 100); ok {
			return count
		}
	}
	return 2
}

func (a *Account) openAIWS403Duration(key string, fallback time.Duration) time.Duration {
	if a.IsOpenAIOAuthLike() {
		if ms, ok := openAIRetryPolicyInt(a.Extra[key], 1, 600000); ok {
			return time.Duration(ms) * time.Millisecond
		}
	}
	return fallback
}

func (a *Account) OpenAIWS403Window() time.Duration {
	return a.openAIWS403Duration(OpenAIWS403WindowMSExtraKey, 5*time.Second)
}

func (a *Account) OpenAIWS403Backoff() time.Duration {
	return a.openAIWS403Duration(OpenAIWS403BackoffMSExtraKey, 3*time.Second)
}

func supportsOpenAIWSConnectPolicy(platform, accountType string) bool {
	return platform == PlatformOpenAI && (accountType == AccountTypeOAuth || accountType == AccountTypeSetupToken || accountType == AccountTypeAPIKey)
}

func (a *Account) OpenAIWSConnectTimeout() time.Duration {
	if a != nil && supportsOpenAIWSConnectPolicy(a.Platform, a.Type) {
		if ms, ok := openAIRetryPolicyInt(a.Extra[OpenAIWSConnectTimeoutMSExtraKey], 1, 60000); ok {
			return time.Duration(ms) * time.Millisecond
		}
	}
	return 5 * time.Second
}

// OpenAIWSConnectRetryCount excludes the first acquisition attempt.
func (a *Account) OpenAIWSConnectRetryCount() int {
	if a != nil && supportsOpenAIWSConnectPolicy(a.Platform, a.Type) {
		if n, ok := openAIRetryPolicyInt(a.Extra[OpenAIWSConnectRetryCountExtraKey], 0, 10); ok {
			return n
		}
	}
	return 3
}

func openAIWSDialRateValue(raw any) (float64, bool) {
	// Keep fractional JSON numbers, but don't coerce numeric strings.
	if _, isString := raw.(string); isString {
		return 0, false
	}
	rate := parseExtraFloat64(raw)
	return rate, rate >= 0.1 && rate <= 100
}

func (a *Account) OpenAIWSDialRate() float64 {
	if a != nil && supportsOpenAIWSConnectPolicy(a.Platform, a.Type) {
		if rate, ok := openAIWSDialRateValue(a.Extra[OpenAIWSDialRateExtraKey]); ok {
			return rate
		}
	}
	return 0.9
}

func (a *Account) openAIWSDialLimit(key string) int {
	if a != nil && supportsOpenAIWSConnectPolicy(a.Platform, a.Type) {
		if count, ok := openAIRetryPolicyInt(a.Extra[key], 1, 100); ok {
			return count
		}
	}
	return 2
}

func (a *Account) OpenAIWSDialBurst() int {
	return a.openAIWSDialLimit(OpenAIWSDialBurstExtraKey)
}

func (a *Account) OpenAIWSDialConcurrent() int {
	return a.openAIWSDialLimit(OpenAIWSDialConcurrentExtraKey)
}

func (a *Account) OpenAIWSHTTPReplayEnabled() bool {
	if a == nil || !supportsOpenAIWSConnectPolicy(a.Platform, a.Type) {
		return false
	}
	enabled, _ := a.Extra[OpenAIWSHTTPReplayEnabledExtraKey].(bool)
	return enabled
}

// OpenAIWSUnsupportedCacheTTL returns zero when the account opts out of
// caching rejected WebSocket upgrades. A missing policy defaults to one minute.
func (a *Account) OpenAIWSUnsupportedCacheTTL() time.Duration {
	if a == nil || !supportsOpenAIWSConnectPolicy(a.Platform, a.Type) {
		return 0
	}
	if enabled, ok := a.Extra[OpenAIWSUnsupportedCacheEnabledExtraKey].(bool); ok && !enabled {
		return 0
	}
	if secs, ok := openAIRetryPolicyInt(a.Extra[OpenAIWSUnsupportedCacheTTLSecondsExtraKey], 1, 86400); ok {
		return time.Duration(secs) * time.Second
	}
	return time.Minute
}

func hasOpenAIRetryPolicyExtra(extra map[string]any) bool {
	for _, key := range openAIWS403PolicyExtraKeys {
		if _, ok := extra[key]; ok {
			return true
		}
	}
	for _, key := range openAIWSConnectPolicyExtraKeys {
		if _, ok := extra[key]; ok {
			return true
		}
	}
	return hasOpenAIOAuth429PolicyExtra(extra)
}

func validateOpenAIRetryPolicyExtra(platform, accountType string, extra map[string]any) error {
	if err := ValidateOpenAIOAuth429Extra(platform, accountType, extra); err != nil {
		return err
	}
	for _, key := range openAIWS403PolicyExtraKeys {
		raw, exists := extra[key]
		if !exists {
			continue
		}
		if platform != PlatformOpenAI || (accountType != AccountTypeOAuth && accountType != AccountTypeSetupToken) {
			return infraerrors.BadRequest("OPENAI_WS_403_TARGET_INVALID", "WS 403 settings require an OpenAI OAuth or setup-token account")
		}
		switch key {
		case OpenAIWS403BackoffEnabledExtraKey:
			if _, ok := raw.(bool); !ok {
				return infraerrors.BadRequest("OPENAI_WS_403_POLICY_INVALID", key+" must be a boolean")
			}
		case OpenAIWS403ThresholdExtraKey:
			if _, ok := openAIRetryPolicyInt(raw, 1, 100); !ok {
				return infraerrors.BadRequest("OPENAI_WS_403_POLICY_INVALID", key+" must be an integer from 1 to 100")
			}
		case OpenAIWS403WindowMSExtraKey, OpenAIWS403BackoffMSExtraKey:
			if _, ok := openAIRetryPolicyInt(raw, 1, 600000); !ok {
				return infraerrors.BadRequest("OPENAI_WS_403_POLICY_INVALID", key+" must be an integer from 1 to 600000")
			}
		}
	}
	for _, key := range openAIWSConnectPolicyExtraKeys {
		raw, exists := extra[key]
		if !exists {
			continue
		}
		if !supportsOpenAIWSConnectPolicy(platform, accountType) {
			return infraerrors.BadRequest("OPENAI_WS_TARGET_INVALID", "WS settings require an OpenAI OAuth, setup-token or API key account")
		}
		switch key {
		case OpenAIWSConnectTimeoutMSExtraKey:
			if _, ok := openAIRetryPolicyInt(raw, 1, 60000); !ok {
				return infraerrors.BadRequest("OPENAI_WS_POLICY_INVALID", key+" must be an integer from 1 to 60000")
			}
		case OpenAIWSConnectRetryCountExtraKey:
			if _, ok := openAIRetryPolicyInt(raw, 0, 10); !ok {
				return infraerrors.BadRequest("OPENAI_WS_POLICY_INVALID", key+" must be an integer from 0 to 10")
			}
		case OpenAIWSDialRateExtraKey:
			if _, ok := openAIWSDialRateValue(raw); !ok {
				return infraerrors.BadRequest("OPENAI_WS_POLICY_INVALID", key+" must be a number from 0.1 to 100")
			}
		case OpenAIWSDialBurstExtraKey, OpenAIWSDialConcurrentExtraKey:
			if _, ok := openAIRetryPolicyInt(raw, 1, 100); !ok {
				return infraerrors.BadRequest("OPENAI_WS_POLICY_INVALID", key+" must be an integer from 1 to 100")
			}
		case OpenAIWSUnsupportedCacheTTLSecondsExtraKey:
			if _, ok := openAIRetryPolicyInt(raw, 1, 86400); !ok {
				return infraerrors.BadRequest("OPENAI_WS_POLICY_INVALID", key+" must be an integer from 1 to 86400")
			}
		case OpenAIWSHTTPReplayEnabledExtraKey, OpenAIWSUnsupportedCacheEnabledExtraKey:
			if _, ok := raw.(bool); !ok {
				return infraerrors.BadRequest("OPENAI_WS_POLICY_INVALID", key+" must be a boolean")
			}
		}
	}
	return nil
}
