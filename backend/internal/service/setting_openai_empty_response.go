package service

import (
	"context"
	"strconv"
	"strings"
)

// OpenAIEmptyResponsePolicy keeps the configured switches independent.
// Retrying requires Enabled, RetryEnabled and a positive MaxRetries.
type OpenAIEmptyResponsePolicy struct {
	Enabled      bool
	RetryEnabled bool
	MaxRetries   int
	Free         bool
	LogEnabled   bool
}

const openAIEmptyResponseRetryLimit = 3

func parseOpenAIEmptyResponsePolicy(values map[string]string) OpenAIEmptyResponsePolicy {
	retries, err := strconv.Atoi(strings.TrimSpace(values[SettingKeyOpenAIEmptyResponseMaxRetries]))
	if err != nil || retries < 0 || retries > openAIEmptyResponseRetryLimit {
		retries = 1
	}
	return OpenAIEmptyResponsePolicy{
		Enabled:      !isFalseSettingValue(values[SettingKeyOpenAIEmptyResponseEnabled]),
		RetryEnabled: !isFalseSettingValue(values[SettingKeyOpenAIEmptyResponseRetryEnabled]),
		MaxRetries:   retries,
		Free:         !isFalseSettingValue(values[SettingKeyOpenAIEmptyResponseFree]),
		LogEnabled:   !isFalseSettingValue(values[SettingKeyOpenAIEmptyResponseLogEnabled]),
	}
}

// GetOpenAIEmptyResponsePolicy shares the forwarding cache and its short
// failure TTL. Return a value so a request cannot mutate the shared snapshot.
func (s *SettingService) GetOpenAIEmptyResponsePolicy(ctx context.Context) OpenAIEmptyResponsePolicy {
	if s != nil && s.settingRepo != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		if policy := s.getGatewayForwardingSettingsCached(ctx).openAIEmptyResponse; policy != nil {
			return *policy
		}
	}
	return parseOpenAIEmptyResponsePolicy(nil)
}
