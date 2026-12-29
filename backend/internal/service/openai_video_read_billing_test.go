package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/stretchr/testify/require"
)

func TestVideoReadGroupRateSettlement(t *testing.T) {
	member, custom, free := 0.7, 1.5, 0.0
	usage := &openAIRecordUsageLogRepoStub{inserted: true}
	billing := &openAIRecordUsageBillingRepoStub{}
	svc := newOpenAIRecordUsageServiceWithBillingRepoForTest(usage, billing, &openAIRecordUsageUserRepoStub{},
		&openAIRecordUsageSubRepoStub{}, &openAIUserGroupRateRepoStub{rate: &member})
	group := &Group{ID: 22, Platform: PlatformOpenAI, RateMultiplier: 0.4,
		VideoRateIndependent: true, VideoRateMultiplier: 5, ImageRateIndependent: true, ImageRateMultiplier: 3}
	key := &APIKey{ID: 21, GroupID: &group.ID, Group: group, User: &User{ID: 20}, Quota: 100}
	usageSum := OpenAIUsage{InputTokens: 1200, OutputTokens: 60, CacheReadInputTokens: 200}
	turns := []OpenAIUsage{{InputTokens: 500, OutputTokens: 30}, {InputTokens: 700, OutputTokens: 30, CacheReadInputTokens: 200}}
	raw := expectedOpenAICost(t, svc, "gpt-5.1", usageSum, 1).TotalCost
	require.Positive(t, raw)
	for _, tc := range []struct {
		name        string
		rate        *float64
		accountType string
		turns       []OpenAIUsage
		want        float64
	}{
		{"follow_member", nil, AccountTypeOAuth, turns, member},
		{"oauth_multiturn", &custom, AccountTypeOAuth, turns, custom},
		{"api_relay_or_fallback", &custom, AccountTypeAPIKey, nil, custom},
		{"explicit_zero", &free, AccountTypeAPIKey, nil, 0},
		{"ordinary_after_video", nil, AccountTypeAPIKey, nil, member},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := WithVideoReadGroupRate(context.Background(), tc.rate)
			before := billing.calls
			require.NoError(t, svc.RecordUsage(ctx, &OpenAIRecordUsageInput{
				Result: &OpenAIForwardResult{RequestID: "resp_" + tc.name, Model: "gpt-5.1", Usage: usageSum, TurnUsages: tc.turns},
				APIKey: key, User: key.User, Account: &Account{ID: 23, Platform: PlatformOpenAI, Type: tc.accountType},
				APIKeyService: &openAIRecordUsageAPIKeyQuotaStub{},
			}))
			require.Equal(t, before+1, billing.calls)
			require.NotNil(t, usage.lastLog)
			require.InDelta(t, raw, usage.lastLog.TotalCost, 1e-12)
			require.Equal(t, tc.want, usage.lastLog.RateMultiplier)
			require.InDelta(t, raw*tc.want, usage.lastLog.ActualCost, 1e-12)
			require.InDelta(t, raw*tc.want, billing.lastCmd.BalanceCost, 1e-12)
			require.InDelta(t, raw*tc.want, billing.lastCmd.APIKeyQuotaCost, 1e-12)
			require.Zero(t, billing.lastCmd.SubscriptionCost)
		})
	}
}

func TestVideoReadGroupRatePricingSnapshot(t *testing.T) {
	usage := &openAIRecordUsageLogRepoStub{inserted: true}
	billing := &openAIRecordUsageBillingRepoStub{}
	svc := newOpenAIRecordUsageServiceWithBillingRepoForTest(usage, billing, &openAIRecordUsageUserRepoStub{},
		&openAIRecordUsageSubRepoStub{}, nil)
	group := &Group{ID: 10, Platform: PlatformOpenAI, Hydrated: true, Status: StatusActive,
		RateMultiplier: 0.5, ImageRateIndependent: true, ImageRateMultiplier: 4,
		SubscriptionType: SubscriptionTypeSubscription, PeakRateEnabled: true,
		PeakStart: "12:00", PeakEnd: "14:00", PeakRateMultiplier: 2,
		ProfitControlEnabled: true, ProfitMinMargin: 0.2}
	key := &APIKey{ID: 11, User: &User{ID: 12}, GroupID: &group.ID, Group: group}
	at := time.Date(2026, time.January, 15, 13, 0, 0, 0, timezone.Location())
	ctx := context.WithValue(context.Background(), ctxkey.Group, group)
	ctx = context.WithValue(ctx, ctxkey.UserID, key.User.ID)
	ctx = context.WithValue(ctx, openAIPricingAtCtxKey{}, at)
	req := InflightEstimateRequest{Model: "gpt-5.1", Kind: InflightEstimateToken, Turns: 5, BodyBytes: 512, ExtraTurnBodyBytes: 4096}
	base, priced := svc.EstimateInflightReservation(ctx, key, req)
	require.True(t, priced)
	require.Positive(t, base)
	custom := 1.5
	videoCtx := WithVideoReadGroupRate(ctx, &custom)
	custom = 0 // A later setting change must not reprice an admitted request.
	reserved, priced := svc.EstimateInflightReservation(videoCtx, key, req)
	require.True(t, priced)
	require.InDelta(t, base*3, reserved, 1e-12)
	free, priced := svc.EstimateInflightReservation(WithVideoReadGroupRate(ctx, &custom), key, req)
	require.True(t, priced, "zero rate is priced even with a nonzero image-generation rate")
	require.Zero(t, free)
	gate := svc.resolveOpenAIProfitControlGate(videoCtx, key.GroupID)
	require.NotNil(t, gate)
	require.InDelta(t, 3*0.8, gate.threshold, 1e-12)
	require.NoError(t, svc.RecordUsage(videoCtx, &OpenAIRecordUsageInput{
		Result: &OpenAIForwardResult{RequestID: "resp_peak", Model: req.Model, Usage: OpenAIUsage{InputTokens: 800, OutputTokens: 60}},
		APIKey: key, User: key.User, Account: &Account{ID: 13, Platform: PlatformOpenAI, Type: AccountTypeOAuth},
		PricingAt: at, Subscription: &UserSubscription{ID: 14},
	}))
	require.NotNil(t, usage.lastLog)
	require.Equal(t, 3.0, usage.lastLog.RateMultiplier)
	require.Positive(t, usage.lastLog.TotalCost)
	require.InDelta(t, 3*usage.lastLog.TotalCost, billing.lastCmd.SubscriptionCost, 1e-12)
	require.Zero(t, billing.lastCmd.BalanceCost)
}
