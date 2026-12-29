package service

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type degradeTestAccounts struct{ *degradeFakeDB }

func (f degradeTestAccounts) GetByID(_ context.Context, id int64) (*Account, error) {
	for _, row := range f.rows {
		if row.ID == id {
			return &row, nil
		}
	}
	return nil, ErrAccountNotFound
}

func (f *degradeFakeDB) ListGroupDegradeRecovery(ctx context.Context, id int64) ([]Account, error) {
	return f.ListByGroup(ctx, id)
}

func (f *degradeFakeDB) ApplyGroupDegradeRecovery(_ context.Context, a *Account, _ int64, g GroupDegradeGuard) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.guards == nil {
		f.guards = map[int64]GroupDegradeGuard{}
	}
	f.guards[a.ID] = g
	return f.applyErrors[a.ID]
}

func recoveryAccount(id int64) Account {
	return Account{ID: id, Status: StatusActive, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Schedulable: true,
		GroupIDs: []int64{8}, Extra: map[string]any{"fast_degrade_check": map[string]any{"degraded": true, "group_id": 8, "status": "degraded"}}}
}

func TestGroupDegradeRecoveryBatchAndSingle(t *testing.T) {
	ctx := t.Context()
	f := &degradeFakeDB{rows: []Account{recoveryAccount(1), recoveryAccount(2), recoveryAccount(3), recoveryAccount(4)}, applyErrors: map[int64]error{4: ErrGroupDegradeStale}}
	s, peer := newDegradeTestService(t, f), newDegradeTestService(t, f)
	_, err := s.Update(ctx, 8, GroupDegradePolicy{Mode: "quick", ConfirmRounds: 2, Enabled: true, IntervalMinutes: 60})
	require.NoError(t, err)
	before, _, err := s.load(ctx, 8)
	require.NoError(t, err)
	p := GroupDegradeRecoveryPolicy{Checks: []string{"answer", "dingdong", "quick", "knowledge_date"}, AnswerQuestion: "bag", AnswerRetryOnce: true,
		KnowledgeDateRetries: 2,
		CheckProfiles:        map[string]GroupDegradeProfile{"answer": {Model: "my-model", Effort: "high"}, "dingdong": {Model: "my-new-model", Effort: "xhigh"}}}
	saved, err := s.UpdateRecovery(ctx, 8, p)
	require.NoError(t, err)
	require.Equal(t, int64(1), saved.Policy.Revision)
	_, err = peer.UpdateRecovery(ctx, 8, p)
	require.ErrorIs(t, err, ErrGroupDegradeStale)
	var calls atomic.Int32
	normal := groupDegradeOutcome{verdict: groupDegradeNormal}
	peer.probe = func(context.Context, *Account) groupDegradeOutcome { calls.Add(1); return normal }
	peer.verify = func(_ context.Context, a *Account, q string, profile GroupDegradeProfile, retryOnce bool) groupDegradeOutcome {
		calls.Add(1)
		if !retryOnce || q != "bag" || profile != p.CheckProfiles["answer"] || a.ID == 2 {
			return groupDegradeOutcome{verdict: groupDegradeDegraded, message: "wrong"}
		}
		return normal
	}
	peer.textProbe = func(_ context.Context, a *Account, k string, profile GroupDegradeProfile, retries int) groupDegradeOutcome {
		calls.Add(1)
		if k == "dingdong" && (profile != p.CheckProfiles["dingdong"] || retries != 0) ||
			k == "knowledge_date" && (profile.Effort != "xhigh" || retries != 2 || a.ID == 3) {
			return groupProbeUnknown("timed_out")
		}
		return normal
	}
	req := GroupDegradeRecoveryRequest{Revision: 1, AccountIDs: []int64{1, 2, 3, 4}}
	started, err := peer.RunRecovery(ctx, 8, req)
	require.NoError(t, err)
	peer.wg.Wait()
	doc, _, err := s.load(ctx, 8)
	require.NoError(t, err)
	require.Equal(t, before.Policy, doc.Policy)
	require.Equal(t, before.NextRunAt, doc.NextRunAt)
	require.Nil(t, doc.LastRun)
	require.Equal(t, int32(16), calls.Load())
	report := doc.Recovery.LastRun
	require.Equal(t, started.Status.RunID, report.RunID)
	require.Equal(t, 1, report.Restored)
	require.Len(t, f.guards, 2)
	require.Equal(t, report.RunID, f.guards[1].RunID)
	for i, want := range []string{"restored", "degraded", "inconclusive", "skipped"} {
		require.Equal(t, want, report.Items[i].Status)
	}
	// Updating the regular policy cannot erase the saved recovery settings.
	_, err = s.Update(ctx, 8, GroupDegradePolicy{Mode: "quick", ConfirmRounds: 2, Revision: 1})
	require.NoError(t, err)
	req.AccountIDs = []int64{1}
	_, err = peer.RunRecovery(ctx, 8, req)
	require.NoError(t, err)
	peer.wg.Wait()
	require.Equal(t, int32(20), calls.Load())
	latest, err := peer.GetRecovery(ctx, 8)
	require.NoError(t, err)
	require.Equal(t, saved.Policy, latest.Policy)
	require.Equal(t, 1, latest.Status.LastRun.Restored)
}

func TestGroupDegradeRecoveryLegacyPreview(t *testing.T) {
	a := recoveryAccount(1)
	a.GroupIDs = []int64{21, 22}
	marker, ok := a.Extra["fast_degrade_check"].(map[string]any)
	require.True(t, ok)
	marker["reassigned_group_ids"] = []int64{21}
	groups := []int64{8, 9}
	f := &degradeFakeDB{rows: []Account{a}, groups: []Group{{ID: 8, Platform: PlatformOpenAI, Status: StatusActive}, {ID: 9, Platform: PlatformOpenAI, Status: StatusActive}}}
	ctx := t.Context()
	s := newDegradeTestService(t, f)
	p := GroupDegradeRecoveryPolicy{Checks: []string{"quick"}, LegacyGroupIDs: groups}
	saved, err := s.UpdateRecovery(ctx, 8, p)
	require.NoError(t, err)
	require.True(t, saved.Candidates[0].Legacy)
	require.Equal(t, groups, saved.Candidates[0].RestoreGroupIDs)
	for _, ids := range [][]int64{nil, {21}, {21, 21}, {21, 22, 24}} {
		_, err = s.RunRecovery(ctx, 8, GroupDegradeRecoveryRequest{Revision: 1, AccountIDs: []int64{1}, LegacyCurrentGroups: map[int64][]int64{1: ids}})
		require.ErrorIs(t, err, ErrGroupDegradeStale)
	}
	started, finish := make(chan struct{}), make(chan struct{})
	s.probe = func(ctx context.Context, _ *Account) groupDegradeOutcome {
		close(started)
		select {
		case <-ctx.Done():
		case <-finish:
		}
		return groupDegradeOutcome{verdict: groupDegradeNormal}
	}
	req := GroupDegradeRecoveryRequest{Revision: 1, AccountIDs: []int64{1}, LegacyCurrentGroups: map[int64][]int64{1: {22, 21}}}
	_, err = s.RunRecovery(ctx, 8, req)
	require.NoError(t, err)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("recovery did not start")
	}
	peer := newDegradeTestService(t, f)
	_, err = peer.RunRecovery(ctx, 8, req)
	require.ErrorIs(t, err, errDegradeRunning)
	_, err = peer.UpdateRecovery(ctx, 8, saved.Policy)
	require.ErrorIs(t, err, errDegradeRunning)
	close(finish)
	s.wg.Wait()
	require.Equal(t, groups, f.guards[1].LegacyGroupIDs)
}
