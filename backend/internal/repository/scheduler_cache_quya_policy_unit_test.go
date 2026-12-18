//go:build unit

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestSchedulerCacheOpenAIMaxInputTokens(t *testing.T) {
	ctx := t.Context()
	cache := newSchedulerCacheUnit(t)
	bucket := service.SchedulerBucket{GroupID: 26, Platform: service.PlatformOpenAI, Mode: service.SchedulerModeSingle}
	account := service.Account{ID: 2601, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Extra: map[string]any{service.OpenAIInputLimitEnabledExtraKey: true, service.OpenAIMaxInputTokensExtraKey: 180000}}
	token, err := cache.CaptureBucketWriteToken(ctx, bucket)
	require.NoError(t, err)
	require.NoError(t, cache.SetSnapshot(ctx, bucket, token, []service.Account{account}))
	load := func() service.Account {
		t.Helper()
		rows, hit, err := cache.GetSnapshotValues(ctx, bucket)
		require.NoError(t, err)
		require.True(t, hit)
		require.Len(t, rows, 1)
		return rows[0]
	}
	before := load()
	require.Equal(t, 180000, before.OpenAIMaxInputTokens())
	account.Extra = map[string]any{service.OpenAIInputLimitEnabledExtraKey: false, service.OpenAIMaxInputTokensExtraKey: 180000}
	require.True(t, shouldEnqueueSchedulerOutboxForExtraUpdates(map[string]any{service.OpenAIInputLimitEnabledExtraKey: false}))
	require.True(t, shouldEnqueueSchedulerOutboxForExtraUpdates(map[string]any{service.OpenAIMaxInputTokensExtraKey: 180000}))
	require.NoError(t, cache.SetAccount(ctx, &account))
	after := load()
	require.Contains(t, after.Extra, service.OpenAIMaxInputTokensExtraKey)
	require.Equal(t, false, after.Extra[service.OpenAIInputLimitEnabledExtraKey])
	require.Zero(t, after.OpenAIMaxInputTokens())
	require.Equal(t, 180000, before.OpenAIMaxInputTokens())
}

func TestSchedulerCacheSnapshotPreservesQuyaWS403Policy(t *testing.T) {
	ctx := t.Context()
	cache := newSchedulerCacheUnit(t)
	bucket := service.SchedulerBucket{GroupID: 26, Platform: service.PlatformOpenAI, Mode: service.SchedulerModeSingle}
	account := service.Account{ID: 2601, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth}
	token, err := cache.CaptureBucketWriteToken(ctx, bucket)
	require.NoError(t, err)
	require.NoError(t, cache.SetSnapshot(ctx, bucket, token, []service.Account{account}))

	read := func() service.Account {
		t.Helper()
		accounts, hit, err := cache.GetSnapshotValues(ctx, bucket)
		require.NoError(t, err)
		require.True(t, hit)
		require.Len(t, accounts, 1)
		return accounts[0]
	}
	before := read()
	account.Extra = map[string]any{
		service.OpenAIWS403BackoffEnabledExtraKey: false,
		service.OpenAIWS403ThresholdExtraKey:      6,
		service.OpenAIWS403WindowMSExtraKey:       4100,
		service.OpenAIWS403BackoffMSExtraKey:      1500,
	}
	for key, value := range account.Extra {
		require.True(t, shouldEnqueueSchedulerOutboxForExtraUpdates(map[string]any{key: value}), "%s", key)
	}
	require.NoError(t, cache.SetAccount(ctx, &account))
	after := read()
	require.False(t, after.OpenAIWS403BackoffEnabled())
	require.Equal(t, 6, after.OpenAIWS403Threshold())
	require.Equal(t, 4100*time.Millisecond, after.OpenAIWS403Window())
	require.Equal(t, 1500*time.Millisecond, after.OpenAIWS403Backoff())
	require.True(t, before.OpenAIWS403BackoffEnabled(), "refresh must not mutate a previous snapshot")
}

func TestSchedulerCacheSnapshotPreservesQuyaInboundAndCodexPolicies(t *testing.T) {
	for _, accountType := range []string{service.AccountTypeOAuth, service.AccountTypeSetupToken, service.AccountTypeAPIKey} {
		t.Run(accountType, func(t *testing.T) {
			ctx := context.Background()
			cache := newSchedulerCacheUnit(t)
			bucket := service.SchedulerBucket{GroupID: 26, Platform: service.PlatformOpenAI, Mode: service.SchedulerModeSingle}
			account := service.Account{
				ID:       2601,
				Platform: service.PlatformOpenAI,
				Type:     accountType,
				Credentials: map[string]any{
					"model_mapping":       map[string]any{"gpt-6.2-sol": "gpt-6.2-sol"},
					"openai_capabilities": []string{"seedance"},
					"base_url":            "https://relay.example.com/api/v3",
				},
				Extra: map[string]any{
					service.OpenAIOAuth429RetryEnabledExtraKey:          true,
					service.OpenAIOAuth429RetryCountExtraKey:            10,
					service.OpenAIOAuth429RetryIntervalMSExtraKey:       321,
					service.OpenAIWSConnectTimeoutMSExtraKey:            250,
					service.OpenAIWSConnectRetryCountExtraKey:           2,
					service.OpenAIWSDialRateExtraKey:                    0.75,
					service.OpenAIWSDialBurstExtraKey:                   4,
					service.OpenAIWSDialConcurrentExtraKey:              3,
					service.OpenAIWSHTTPReplayEnabledExtraKey:           true,
					service.OpenAIWSUnsupportedCacheEnabledExtraKey:     true,
					service.OpenAIWSUnsupportedCacheTTLSecondsExtraKey:  120,
					service.OpenAIOAuth429APIKeyFallbackEnabledExtraKey: true,
					"openai_responses_only":                             true,
					"openai_disable_sync":                               true,
					"openai_sync_upstream_stream":                       true,
					"openai_api_key_zstd":                               true,
					"codex_cli_only":                                    true,
					"codex_cli_only_allow_app_server":                   true,
					"openai_passthrough":                                true,
					"openai_oauth_passthrough":                          true,
					"openai_passthrough_model_filter":                   true,
					"unlisted_private_setting":                          "must-be-dropped",
				},
			}
			token, err := cache.CaptureBucketWriteToken(ctx, bucket)
			require.NoError(t, err)
			require.NoError(t, cache.SetSnapshot(ctx, bucket, token, []service.Account{account}))

			read := func() service.Account {
				t.Helper()
				accounts, hit, err := cache.GetSnapshotValues(ctx, bucket)
				require.NoError(t, err)
				require.True(t, hit)
				require.Len(t, accounts, 1)
				got := accounts[0]
				// The custom projection must retain the official capability and
				// opt-in passthrough whitelist semantics at the same time.
				require.Equal(t, []any{"seedance"}, got.Credentials["openai_capabilities"])
				require.Equal(t, accountType == service.AccountTypeAPIKey,
					got.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilitySeedance))
				require.True(t, got.IsOpenAIPassthroughModelFilterEnabled())
				require.True(t, got.IsModelSupported("gpt-6.2-sol"))
				require.False(t, got.IsModelSupported("gpt-6.2-astra"))
				require.NotContains(t, got.Extra, "unlisted_private_setting")
				return got
			}

			before := read()
			require.Equal(t, 250*time.Millisecond, before.OpenAIWSConnectTimeout())
			require.Equal(t, 2, before.OpenAIWSConnectRetryCount())
			require.Equal(t, 0.75, before.OpenAIWSDialRate())
			require.Equal(t, 4, before.OpenAIWSDialBurst())
			require.Equal(t, 3, before.OpenAIWSDialConcurrent())
			require.True(t, before.OpenAIWSHTTPReplayEnabled())
			require.Equal(t, 120*time.Second, before.OpenAIWSUnsupportedCacheTTL())
			if before.IsOpenAIOAuthLike() {
				require.Equal(t, 10, before.OpenAIOAuth429RetryLimit())
				require.Equal(t, 321*time.Millisecond, before.OpenAIOAuth429RetryInterval())
				require.True(t, before.OpenAIOAuth429APIKeyFallbackEnabled())
			} else {
				require.Zero(t, before.OpenAIOAuth429RetryLimit())
				require.False(t, before.OpenAIOAuth429APIKeyFallbackEnabled())
			}
			require.Equal(t, accountType == service.AccountTypeAPIKey, before.IsOpenAISyncUpstreamStreamEnabled())
			require.True(t, before.IsOpenAISyncDisabled())
			require.True(t, before.IsCodexCLIOnlyEnabled())
			require.True(t, before.IsCodexCLIOnlyAppServerAllowed())
			require.True(t, before.SupportsOpenAIInboundProtocol(service.OpenAIInboundProtocolResponses))
			require.False(t, before.SupportsOpenAIInboundProtocol(service.OpenAIInboundProtocolChatCompletions))
			require.False(t, before.SupportsOpenAIInboundProtocol(service.OpenAIInboundProtocolMessages))

			// An account edit must invalidate the memoized projection without a
			// whole-bucket rebuild, including false values and a new allowlist.
			account.Extra = map[string]any{
				service.OpenAIOAuth429RetryEnabledExtraKey:          false,
				service.OpenAIOAuth429RetryCountExtraKey:            1,
				service.OpenAIOAuth429RetryIntervalMSExtraKey:       0,
				service.OpenAIWSConnectTimeoutMSExtraKey:            700,
				service.OpenAIWSConnectRetryCountExtraKey:           0,
				service.OpenAIWSDialRateExtraKey:                    1.25,
				service.OpenAIWSDialBurstExtraKey:                   1,
				service.OpenAIWSDialConcurrentExtraKey:              5,
				service.OpenAIWSHTTPReplayEnabledExtraKey:           false,
				service.OpenAIWSUnsupportedCacheEnabledExtraKey:     false,
				service.OpenAIWSUnsupportedCacheTTLSecondsExtraKey:  180,
				service.OpenAIOAuth429APIKeyFallbackEnabledExtraKey: false,
				"openai_inbound_capabilities":                       []string{"chat_completions"},
				"openai_responses_only":                             false,
				"openai_disable_sync":                               false,
				"openai_sync_upstream_stream":                       false,
				"openai_api_key_zstd":                               false,
				"codex_cli_only":                                    false,
				"codex_cli_only_allow_app_server":                   false,
				"openai_passthrough":                                true,
				"openai_oauth_passthrough":                          true,
				"openai_passthrough_model_filter":                   true,
			}
			for _, key := range []string{service.OpenAIWSDialRateExtraKey, service.OpenAIWSDialBurstExtraKey, service.OpenAIWSDialConcurrentExtraKey} {
				require.True(t, shouldEnqueueSchedulerOutboxForExtraUpdates(map[string]any{key: account.Extra[key]}), "%s", key)
			}
			require.NoError(t, cache.SetAccount(ctx, &account))
			after := read()
			require.Equal(t, 700*time.Millisecond, after.OpenAIWSConnectTimeout())
			require.Zero(t, after.OpenAIWSConnectRetryCount())
			require.Equal(t, 1.25, after.OpenAIWSDialRate())
			require.Equal(t, 1, after.OpenAIWSDialBurst())
			require.Equal(t, 5, after.OpenAIWSDialConcurrent())
			require.Equal(t, false, after.Extra[service.OpenAIWSHTTPReplayEnabledExtraKey])
			require.True(t, before.OpenAIWSHTTPReplayEnabled())
			require.Zero(t, after.OpenAIWSUnsupportedCacheTTL())
			require.Equal(t, float64(180), after.Extra[service.OpenAIWSUnsupportedCacheTTLSecondsExtraKey])
			if after.IsOpenAIOAuthLike() {
				require.Zero(t, after.OpenAIOAuth429RetryInterval())
			}
			require.Zero(t, after.OpenAIOAuth429RetryLimit())
			require.Equal(t, false, after.Extra[service.OpenAIOAuth429RetryEnabledExtraKey])
			require.Equal(t, float64(1), after.Extra[service.OpenAIOAuth429RetryCountExtraKey])
			require.False(t, after.OpenAIOAuth429APIKeyFallbackEnabled())
			require.False(t, after.IsOpenAISyncUpstreamStreamEnabled())
			require.False(t, after.IsOpenAISyncDisabled())
			require.True(t, before.IsOpenAISyncDisabled(), "refresh must not mutate a previous snapshot")
			require.False(t, after.IsCodexCLIOnlyEnabled())
			require.False(t, after.IsCodexCLIOnlyAppServerAllowed())
			require.False(t, after.SupportsOpenAIInboundProtocol(service.OpenAIInboundProtocolResponses))
			require.True(t, after.SupportsOpenAIInboundProtocol(service.OpenAIInboundProtocolChatCompletions))
			require.False(t, after.SupportsOpenAIInboundProtocol(service.OpenAIInboundProtocolMessages))
			require.True(t, before.IsCodexCLIOnlyEnabled(), "refresh must not mutate a previous snapshot")
			require.True(t, before.IsOpenAIResponsesOnly(), "refresh must not mutate a previous snapshot")
		})
	}
}
