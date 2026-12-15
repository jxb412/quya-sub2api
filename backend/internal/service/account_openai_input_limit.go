package service

import infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"

const (
	OpenAIInputLimitEnabledExtraKey = "openai_input_limit_enabled"
	OpenAIMaxInputTokensExtraKey    = "openai_max_input_tokens"
	// GPT-6.3 Astra API maximum input, excluding the output allowance.
	defaultOpenAIMaxInputTokens = 922_000
	openAIMaxInputTokensCeiling = 10_000_000
)

var openAIInputLimitExtraKeys = [...]string{OpenAIInputLimitEnabledExtraKey, OpenAIMaxInputTokensExtraKey}

func hasOpenAIInputLimitExtra(extra map[string]any) bool {
	_, hasEnabled := extra[OpenAIInputLimitEnabledExtraKey]
	_, hasLimit := extra[OpenAIMaxInputTokensExtraKey]
	return hasEnabled || hasLimit
}

func supportsOpenAIInputLimit(platform, accountType string) bool {
	return platform == PlatformOpenAI && (accountType == AccountTypeOAuth || accountType == AccountTypeSetupToken || accountType == AccountTypeAPIKey)
}

// Old accounts and JSON imports inherit the default without rewriting extra.
func (a *Account) OpenAIMaxInputTokens() int {
	if a == nil || a.Extra[OpenAIInputLimitEnabledExtraKey] == false || !supportsOpenAIInputLimit(a.Platform, a.Type) {
		return 0
	}
	value, present := a.Extra[OpenAIMaxInputTokensExtraKey]
	if !present {
		return defaultOpenAIMaxInputTokens
	}
	n, ok := openAIRetryPolicyInt(value, 1, openAIMaxInputTokensCeiling)
	if !ok {
		return defaultOpenAIMaxInputTokens
	}
	return n
}

// When only the switch is supplied, use the saved cap or the default.
func ValidateOpenAIMaxInputTokensExtra(platform, accountType string, current, extra map[string]any) error {
	if !hasOpenAIInputLimitExtra(extra) {
		return nil
	}
	if !supportsOpenAIInputLimit(platform, accountType) {
		return infraerrors.BadRequest("OPENAI_INPUT_LIMIT_TARGET_INVALID", "input token limit requires an OpenAI OAuth, setup-token or API key account")
	}
	if raw, present := extra[OpenAIInputLimitEnabledExtraKey]; present {
		if _, ok := raw.(bool); !ok {
			return infraerrors.BadRequest("OPENAI_INPUT_LIMIT_INVALID", OpenAIInputLimitEnabledExtraKey+" must be a boolean")
		}
	}
	value, present := extra[OpenAIMaxInputTokensExtraKey]
	if !present {
		if extra[OpenAIInputLimitEnabledExtraKey] != true {
			return nil
		}
		value, present = current[OpenAIMaxInputTokensExtraKey]
		if !present {
			return nil
		}
	}
	if _, ok := openAIRetryPolicyInt(value, 1, openAIMaxInputTokensCeiling); !ok {
		return infraerrors.BadRequest("OPENAI_INPUT_LIMIT_INVALID", OpenAIMaxInputTokensExtraKey+" must be an integer from 1 to 10000000")
	}
	return nil
}
