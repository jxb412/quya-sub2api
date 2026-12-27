package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestContentModerationAccountPlanScopeTeamFamily(t *testing.T) {
	cfg := &ContentModerationConfig{AccountPlanTypes: []string{" TEAM "}}
	for _, plan := range []string{
		"team", " Team ", "self_serve_business_usage_based", "self_serve_business_prolite",
		"SELF-SERVE-BUSINESS-USAGE-BASED", "Self Serve Business Pro Lite",
		"selfservebusinessusagebased", "selfservebusinessprolite", " SELF_serve\tBusiness--Pro_lite ",
	} {
		require.True(t, cfg.includesAccountPlanType(plan), plan)
		require.True(t, cfg.includesAccount(plan, AccountTypeOAuth, 128), plan)
	}
	for _, plan := range []string{
		"", "team_", "team-", "t eam", "business", "enterprise", "enterprise_cbp_usage_based",
		"edu", "edu_pro", "free", "plus", "pro", "pro20", "prolite", "pro_max", "chatgptpro",
		"self_serve_business", "self_serve_business_pro", "self_serve_business_prolite_extra",
	} {
		require.False(t, cfg.includesAccountPlanType(plan), plan)
		require.False(t, cfg.includesAccount(plan, AccountTypeOAuth, 128), plan)
	}
}

func TestContentModerationTeamScopeMatchesSelectedAccountAndSafetyEvents(t *testing.T) {
	cfg := defaultContentModerationModelFilterTestConfig()
	cfg.AccountPlanTypes = []string{"team"}
	svc, repo := newContentModerationModelFilterTestService(t, cfg)
	ctx := t.Context()
	for _, tc := range []struct {
		credential, extra string
		inScope           bool
	}{
		{"enterprise", "self_serve_business_usage_based", false},
		{"self_serve_business_usage_based", "pro", true},
		{"", "Self-Serve Business Pro_Lite", true},
	} {
		account := &Account{
			ID: 128, Type: AccountTypeOAuth, Platform: PlatformOpenAI,
			Credentials: map[string]any{"plan_type": tc.credential},
			Extra:       map[string]any{"plan_type": tc.extra},
		}
		plan := account.GetAccountPlanType()
		input := ContentModerationCheckInput{
			Model: "gpt-6.2-sol", AccountID: account.ID, AccountType: account.Type,
			AccountPlanType: plan, AccountSelectionResolved: true,
			Protocol: ContentModerationProtocolOpenAIChat,
			Body:     []byte(`{"messages":[{"role":"user","content":"SECRET-TOKEN"}]}`),
		}
		require.Equal(t, tc.inScope, svc.AccountPlanTypeInScope(ctx, plan))
		require.Equal(t, tc.inScope, svc.RequiresVideoFrameAudit(ctx, input))
		decision, err := svc.Check(ctx, input)
		require.NoError(t, err)
		require.Equal(t, tc.inScope, decision.Blocked)
		require.Equal(t, !tc.inScope, decision.AccountPlanTypeOutOfScope)
		svc.RecordOpenAISafetyEvent(ctx, OpenAISafetyRecordInput{
			Model: input.Model, AccountID: account.ID, AccountType: account.Type, AccountPlanType: plan,
		})
		svc.RecordCyberPolicyEvent(ctx, CyberPolicyRecordInput{
			Model: input.Model, AccountID: account.ID, AccountType: account.Type, AccountPlanType: plan,
		})
		require.Equal(t, tc.credential, account.Credentials["plan_type"])
		require.Equal(t, tc.extra, account.Extra["plan_type"])
	}
	requireContentModerationLogCount(t, repo, 6) // Two eligible accounts, three checks each.
}
