//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestOpenAIGatewayServiceRecordUsage_EmptyResponseBilling(t *testing.T) {
	for _, tc := range []struct {
		name         string
		empty        bool
		waiver       bool
		subscription bool
		charged      bool
	}{
		{name: "waive_balance", empty: true, waiver: true},
		{name: "waive_subscription", empty: true, waiver: true, subscription: true},
		{name: "waiver_off_balance", empty: true, charged: true},
		{name: "waiver_off_subscription", empty: true, subscription: true, charged: true},
		{name: "nonempty_with_waiver_enabled", waiver: true, charged: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
			billingRepo := &openAIRecordUsageBillingRepoStub{}
			svc := newOpenAIRecordUsageServiceWithBillingRepoForTest(usageRepo, billingRepo,
				&openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
			group := &Group{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 1.25}
			var sub *UserSubscription
			if tc.subscription {
				group.SubscriptionType = SubscriptionTypeSubscription
				sub = &UserSubscription{ID: 99}
			}
			result := &OpenAIForwardResult{
				RequestID: tc.name, Model: "gpt-5.1", Stream: true,
				Usage:         OpenAIUsage{InputTokens: 1200, CacheReadInputTokens: 400, OutputTokens: 11},
				EmptyResponse: tc.empty, EmptyResponseFree: tc.waiver,
			}
			err := svc.RecordUsage(context.Background(), &OpenAIRecordUsageInput{
				Result: result, InboundEndpoint: "/v1/responses", Subscription: sub,
				User: &User{ID: 1}, APIKeyService: &openAIRecordUsageAPIKeyQuotaStub{},
				APIKey: &APIKey{ID: 2, GroupID: &group.ID, Group: group, Quota: 100, RateLimit5h: 10},
				Account: &Account{ID: 3, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
					Extra: map[string]any{"quota_limit": 100.0}, RateMultiplier: f64p(0.5)},
			})
			require.NoError(t, err)
			require.Equal(t, 1, usageRepo.calls)
			require.Equal(t, 1, billingRepo.calls)
			log, cmd := usageRepo.lastLog, billingRepo.lastCmd
			require.NotNil(t, log)
			require.NotNil(t, cmd)
			require.Equal(t, log.RequestID, cmd.RequestID)
			require.Equal(t, 800, log.InputTokens)
			require.Equal(t, 400, log.CacheReadTokens)
			require.Equal(t, 11, log.OutputTokens)
			expected := expectedOpenAICost(t, svc, result.Model, result.Usage, group.RateMultiplier)
			require.Positive(t, expected.TotalCost)
			require.InDelta(t, expected.TotalCost, log.TotalCost, 1e-12)
			require.InDelta(t, expected.TotalCost*0.5, cmd.AccountQuotaCost, 1e-12)
			charge := 0.0
			if tc.charged {
				charge = expected.ActualCost
				require.Positive(t, charge)
			}
			require.InDelta(t, charge, log.ActualCost, 1e-12)
			require.InDelta(t, charge, cmd.APIKeyQuotaCost, 1e-12)
			require.InDelta(t, charge, cmd.APIKeyRateLimitCost, 1e-12)
			if tc.subscription {
				require.Equal(t, BillingTypeSubscription, log.BillingType)
				require.Equal(t, &sub.ID, cmd.SubscriptionID)
				require.InDelta(t, charge, cmd.SubscriptionCost, 1e-12)
				require.Zero(t, cmd.BalanceCost)
			} else {
				require.Equal(t, BillingTypeBalance, log.BillingType)
				require.InDelta(t, charge, cmd.BalanceCost, 1e-12)
				require.Zero(t, cmd.SubscriptionCost)
			}
		})
	}
}

func TestOpenAIGatewayServiceRecordUsage_EmptyResponseFreeAlternatePaths(t *testing.T) {
	for _, mode := range []string{"legacy", "simple_key_limits"} {
		t.Run(mode, func(t *testing.T) {
			usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
			userRepo := &openAIRecordUsageUserRepoStub{}
			subRepo := &openAIRecordUsageSubRepoStub{}
			keyService := &openAIRecordUsageAPIKeyQuotaStub{}
			svc := newOpenAIRecordUsageServiceForTest(usageRepo, userRepo, subRepo, nil)
			billingRepo := &openAIRecordUsageBillingRepoStub{}
			if mode == "simple_key_limits" {
				svc.cfg.RunMode = config.RunModeSimple
				svc.cfg.SimpleModeKeyRateLimitEnabled = true
				svc.usageBillingRepo = billingRepo
			}
			err := svc.RecordUsage(context.Background(), &OpenAIRecordUsageInput{
				Result: &OpenAIForwardResult{
					RequestID: mode, Model: "gpt-5.1", EmptyResponse: true, EmptyResponseFree: true,
					Usage: OpenAIUsage{InputTokens: 123},
				},
				InboundEndpoint: "/v1/responses", User: &User{ID: 1}, APIKeyService: keyService,
				APIKey:  &APIKey{ID: 2, Quota: 100, RateLimit5h: 10},
				Account: &Account{ID: 3, Platform: PlatformOpenAI, Type: AccountTypeOAuth},
			})
			require.NoError(t, err)
			require.NotNil(t, usageRepo.lastLog)
			require.Positive(t, usageRepo.lastLog.TotalCost)
			require.Zero(t, usageRepo.lastLog.ActualCost)
			require.Zero(t, userRepo.deductCalls)
			require.Zero(t, subRepo.incrementCalls)
			require.Zero(t, keyService.quotaCalls)
			require.Zero(t, keyService.rateLimitCalls)
			if mode == "simple_key_limits" {
				require.NotNil(t, billingRepo.lastCmd)
				require.Zero(t, billingRepo.lastCmd.APIKeyRateLimitCost)
			}
		})
	}
}
