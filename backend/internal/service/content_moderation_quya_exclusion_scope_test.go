//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestQuyaContentModerationInclusionAndExclusionRoundTrip(t *testing.T) {
	cfg := defaultContentModerationModelFilterTestConfig()
	cfg.AccountPlanTypes = []string{"pro"}
	cfg.AccountTypes = []string{AccountTypeAPIKey}
	cfg.AccountIDs = []int64{42}
	svc, _ := newContentModerationModelFilterTestService(t, cfg)
	excluded := []int64{42, 101, 101, -1}
	view, err := svc.UpdateConfig(context.Background(), UpdateContentModerationConfigInput{ExcludedAccountIDs: &excluded})
	require.NoError(t, err)
	require.Equal(t, []string{"pro"}, view.AccountPlanTypes)
	require.Equal(t, []string{AccountTypeAPIKey}, view.AccountTypes)
	require.Equal(t, []int64{42}, view.AccountIDs)
	require.Equal(t, []int64{42, 101}, view.ExcludedAccountIDs)
	view, err = svc.GetConfig(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{"pro"}, view.AccountPlanTypes)
	require.Equal(t, []string{AccountTypeAPIKey}, view.AccountTypes)
	require.Equal(t, []int64{42}, view.AccountIDs)
	require.Equal(t, []int64{42, 101}, view.ExcludedAccountIDs)

	input := ContentModerationCheckInput{
		AccountID: 42, AccountType: AccountTypeAPIKey, AccountPlanType: "pro200", AccountSelectionResolved: true,
		Protocol: ContentModerationProtocolOpenAIChat,
		Body:     []byte(`{"messages":[{"role":"user","content":"SECRET-TOKEN"}]}`),
	}
	decision, err := svc.Check(context.Background(), input)
	require.NoError(t, err)
	require.True(t, decision.Allowed, "exclusion overrides all inclusion dimensions")
	require.False(t, decision.Blocked)
	excluded = []int64{}
	_, err = svc.UpdateConfig(context.Background(), UpdateContentModerationConfigInput{ExcludedAccountIDs: &excluded})
	require.NoError(t, err)
	decision, err = svc.Check(context.Background(), input)
	require.NoError(t, err)
	require.True(t, decision.Blocked, "removing exclusion restores the preserved inclusion scope")
}
