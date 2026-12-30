//go:build unit

package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
)

func TestQuyaContentModerationUserScope(t *testing.T) {
	cfg := defaultContentModerationModelFilterTestConfig()
	cfg.AllGroups = false
	cfg.GroupIDs = []int64{7}
	cfg.AccountIDs = []int64{42}
	cfg.ExcludedAccountIDs = []int64{43}
	svc, _ := newContentModerationModelFilterTestService(t, cfg)
	ctx := t.Context()
	in := ContentModerationCheckInput{
		UserID: 11, GroupID: new(int64(7)), AccountID: 42,
		Protocol: ContentModerationProtocolOpenAIChat,
		Body:     []byte(`{"messages":[{"role":"user","content":"SECRET-TOKEN"}]}`),
	}
	check := func(blocked bool) {
		t.Helper()
		decision, err := svc.Check(ctx, in)
		require.NoError(t, err)
		require.Equal(t, blocked, decision.Blocked)
	}
	check(true) // Omitted user filter applies to everyone.
	_, err := svc.UpdateConfig(ctx, UpdateContentModerationConfigInput{UserIDs: &[]int64{12}})
	require.NoError(t, err)
	check(false)
	in.AccountID = 0
	require.False(t, svc.ShouldDeferForAccountExclusion(ctx, in))
	in.UserID = 12
	require.True(t, svc.ShouldDeferForAccountExclusion(ctx, in))
	in.AccountID = 43
	check(false)
	in.AccountID = 42
	check(true)
	in.GroupID = new(int64(8))
	check(false)
	in.GroupID = new(int64(7))
	in.UserID = 11
	_, err = svc.UpdateConfig(ctx, UpdateContentModerationConfigInput{UserIDs: &[]int64{0, -1}})
	require.Error(t, err)
	view, err := svc.UpdateConfig(ctx, UpdateContentModerationConfigInput{RecordNonHits: new(true)})
	require.NoError(t, err)
	require.Equal(t, []int64{12}, view.UserIDs, "invalid and legacy updates must preserve selection")
	check(false)
	view, err = svc.UpdateConfig(ctx, UpdateContentModerationConfigInput{UserIDs: &[]int64{}})
	require.NoError(t, err)
	require.Equal(t, []int64{}, view.UserIDs)
	check(true)
}

func TestQuyaContentModerationExcludedUserOverridesScope(t *testing.T) {
	cfg := defaultContentModerationModelFilterTestConfig()
	cfg.AccountIDs = []int64{42}
	cfg.ExcludedAccountIDs = []int64{43}
	cfg.ModelFilter = ContentModerationModelFilter{Type: ContentModerationModelFilterInclude, Models: []string{"gpt-test"}}
	svc, repo := newContentModerationModelFilterTestService(t, cfg)
	ctx := t.Context()
	in := ContentModerationCheckInput{
		UserID: 42, Model: "gpt-test", Protocol: ContentModerationProtocolOpenAIChat,
		Body: []byte(`{"messages":[{"role":"user","content":"SECRET-TOKEN"}]}`),
	}
	check := func(blocked bool) {
		t.Helper()
		decision, err := svc.Check(ctx, in)
		require.NoError(t, err)
		require.Equal(t, blocked, decision.Blocked)
		require.False(t, decision.AccountPlanTypePending)
	}
	view, err := svc.UpdateConfig(ctx, UpdateContentModerationConfigInput{ExcludedUserIDs: &[]int64{42}})
	require.NoError(t, err)
	require.Empty(t, view.UserIDs)
	require.False(t, svc.ShouldDeferForAccountExclusion(ctx, in))
	check(false)
	in.AccountID = 42
	require.False(t, svc.RequiresVideoFrameAudit(ctx, in))
	check(false)
	_, err = svc.UpdateConfig(ctx, UpdateContentModerationConfigInput{ExcludedUserIDs: &[]int64{-1, 0}})
	require.Error(t, err)
	view, err = svc.UpdateConfig(ctx, UpdateContentModerationConfigInput{UserIDs: &[]int64{42, 43}})
	require.NoError(t, err)
	require.Equal(t, []int64{42}, view.ExcludedUserIDs, "legacy updates must preserve the exclusion")
	check(false)
	svc.RecordOpenAISafetyEvent(ctx, OpenAISafetyRecordInput{UserID: 42, AccountID: 42, Model: in.Model})
	svc.RecordCyberPolicyEvent(ctx, CyberPolicyRecordInput{UserID: 42, AccountID: 42, Model: in.Model})
	svc.RecordImageSafetyEvent(ctx, ImageSafetyRecordInput{UserID: 42, Model: in.Model})
	require.Empty(t, repo.snapshotLogs())

	in.UserID = 43 // The excluded account ID is not a user exclusion.
	require.True(t, svc.RequiresVideoFrameAudit(ctx, in))
	check(true)
	in.AccountID = 43
	check(false)
	view, err = svc.UpdateConfig(ctx, UpdateContentModerationConfigInput{ExcludedUserIDs: &[]int64{}})
	require.NoError(t, err)
	require.Equal(t, []int64{}, view.ExcludedUserIDs)
	require.Equal(t, []int64{42, 43}, view.UserIDs)
	in.AccountID, in.UserID = 42, 42
	check(true)
	in.Model = "other-model"
	check(false)
}

func TestQuyaOpenAISafetyScope(t *testing.T) {
	cfg := defaultContentModerationModelFilterTestConfig()
	cfg.Enabled = false // Evidence is independent of the pre-request moderation switch.
	cfg.AllGroups = false
	cfg.GroupIDs = []int64{7}
	cfg.UserIDs = []int64{12}
	cfg.AccountIDs = []int64{42}
	cfg.AccountTypes = []string{AccountTypeAPIKey}
	cfg.AccountPlanTypes = []string{"pro"}
	svc, repo := newContentModerationModelFilterTestService(t, cfg)
	in := OpenAISafetyRecordInput{UserID: 11, GroupID: new(int64(7)), AccountID: 42, Model: "gpt-6.3-astra"}
	svc.RecordOpenAISafetyEvent(t.Context(), in) // Wrong user.
	in.UserID, in.GroupID = 12, new(int64(8))
	svc.RecordOpenAISafetyEvent(t.Context(), in) // Wrong group.
	in.GroupID, in.AccountID, in.AccountType = new(int64(7)), 43, AccountTypeOAuth
	svc.RecordOpenAISafetyEvent(t.Context(), in) // No account match.
	require.Empty(t, repo.snapshotLogs())

	in.AccountPlanType = "pro200"
	svc.RecordOpenAISafetyEvent(t.Context(), in)
	in.AccountPlanType, in.AccountType = "", AccountTypeAPIKey
	svc.RecordOpenAISafetyEvent(t.Context(), in)
	in.AccountID, in.AccountType = 42, AccountTypeOAuth
	svc.RecordOpenAISafetyEvent(t.Context(), in)
	require.Len(t, repo.snapshotLogs(), 3, "any of plan, type or ID suffices for an in-scope user and group")
}

func TestQuyaOpenAISafetyScopeExclusionsCannotTriggerLaterBan(t *testing.T) {
	repo := &contentModerationTestRepo{}
	users := &contentModerationTestUserRepo{user: &User{ID: 12, Role: RoleUser, Status: StatusActive}}
	svc := NewContentModerationService(
		&contentModerationTestSettingRepo{values: map[string]string{
			SettingKeyRiskControlEnabled:       "true",
			SettingKeyCyberPolicyUserAllowlist: "13",
			SettingKeyContentModerationConfig:  `{"all_groups":true,"user_ids":[12,13],"account_ids":[42,43],"excluded_account_ids":[42],"auto_ban_enabled":true,"ban_threshold":2,"violation_window_hours":24}`,
		}},
		repo, nil, nil, users, nil, nil, nil,
	)
	t.Cleanup(svc.Stop)

	record := func(userID, accountID int64) {
		svc.RecordOpenAISafetyEvent(t.Context(), OpenAISafetyRecordInput{
			UserID: userID, AccountID: accountID, Model: "gpt-6.3-astra",
			Category: "openai_safety:refusal", UpstreamCode: "refusal",
		})
	}
	record(11, 43)
	require.Empty(t, repo.snapshotLogs(), "outside selected users")
	record(12, 42)
	record(13, 43)
	evidence := repo.snapshotLogs()
	require.Len(t, evidence, 2)
	for _, row := range evidence {
		require.Equal(t, ContentModerationModeCyberLogOnly, row.Mode)
		require.Zero(t, row.ViolationCount)
		require.False(t, row.AutoBanned)
	}

	record(12, 43)
	require.Equal(t, StatusActive, users.user.Status, "excluded account must not contribute a historical violation")
	record(12, 43)
	logs := repo.snapshotLogs()
	require.Len(t, logs, 4)
	require.Equal(t, 1, logs[2].ViolationCount)
	require.Equal(t, 2, logs[3].ViolationCount)
	require.True(t, logs[3].AutoBanned, "in-scope refusals retain the configured threshold")
}

func TestQuyaContentModerationWorkerUsesUpdatedUserScope(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := defaultContentModerationModelFilterTestConfig()
		cfg.Mode = ContentModerationModeObserve
		cfg.WorkerCount = 1
		cfg.UserIDs = []int64{11}
		cfg.APIKeys = []string{"test-key"}
		svc, _ := newContentModerationModelFilterTestService(t, cfg)
		defer svc.Stop()
		calls := 0
		svc.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			calls++
			rec := httptest.NewRecorder()
			rec.Header().Set("Content-Type", "application/json")
			_, _ = rec.WriteString(`{"results":[{"flagged":false,"category_scores":{}}]}`)
			return rec.Result(), nil
		})}
		synctest.Wait() // Worker is waiting for work with the old selection.
		_, err := svc.UpdateConfig(t.Context(), UpdateContentModerationConfigInput{UserIDs: &[]int64{12}})
		require.NoError(t, err)
		in := ContentModerationCheckInput{
			UserID: 12, Protocol: ContentModerationProtocolOpenAIChat,
			Body: []byte(`{"messages":[{"role":"user","content":"sample text"}]}`),
		}
		_, err = svc.Check(t.Context(), in)
		require.NoError(t, err)
		synctest.Wait()
		require.Equal(t, 1, calls, "the first request after adding the user must be audited")

		_, err = svc.UpdateConfig(t.Context(), UpdateContentModerationConfigInput{UserIDs: &[]int64{11}})
		require.NoError(t, err)
		// Simulate an already accepted task for a user who has since been removed.
		svc.enqueueAsync(in, cfg, ContentModerationInput{Text: "queued text"}, "queued")
		synctest.Wait()
		require.Equal(t, 1, calls, "a removed user's pending task must be skipped")

		_, err = svc.UpdateConfig(t.Context(), UpdateContentModerationConfigInput{
			UserIDs: &[]int64{12}, AccountIDs: &[]int64{42},
		})
		require.NoError(t, err)
		in.AccountID = 43
		svc.enqueueAsync(in, cfg, ContentModerationInput{Text: "out of scope"}, "account-43")
		synctest.Wait()
		require.Equal(t, 1, calls, "a removed account's pending task must be skipped")
		in.AccountID = 42
		svc.enqueueAsync(in, cfg, ContentModerationInput{Text: "in scope"}, "account-42")
		synctest.Wait()
		require.Equal(t, 2, calls)

		_, err = svc.UpdateConfig(t.Context(), UpdateContentModerationConfigInput{ExcludedUserIDs: &[]int64{12}})
		require.NoError(t, err)
		svc.enqueueAsync(in, cfg, ContentModerationInput{Text: "queued before user exclusion"}, "excluded-user")
		synctest.Wait()
		require.Equal(t, 2, calls, "a queued task must honor a new exclusion even for a selected user")
	})
}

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
