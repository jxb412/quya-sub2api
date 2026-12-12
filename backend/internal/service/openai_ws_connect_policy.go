package service

import (
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	OpenAIWSConnectTimeoutMSExtraKey           = "openai_ws_connect_timeout_ms"
	OpenAIWSConnectRetryCountExtraKey          = "openai_ws_connect_retry_count"
	OpenAIWSHTTPReplayEnabledExtraKey          = "openai_ws_http_replay_enabled"
	OpenAIWSUnsupportedCacheEnabledExtraKey    = "openai_ws_unsupported_cache_enabled"
	OpenAIWSUnsupportedCacheTTLSecondsExtraKey = "openai_ws_unsupported_cache_ttl_seconds"
)

var openAIWSConnectPolicyExtraKeys = [...]string{
	OpenAIWSConnectTimeoutMSExtraKey,
	OpenAIWSConnectRetryCountExtraKey,
	OpenAIWSHTTPReplayEnabledExtraKey,
	OpenAIWSUnsupportedCacheEnabledExtraKey,
	OpenAIWSUnsupportedCacheTTLSecondsExtraKey,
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
