package service

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type degradeFakeDB struct {
	GroupRepository
	mu      sync.Mutex
	raw     string
	rows    []Account
	applied []GroupDegradeResult
}

func (f *degradeFakeDB) GetByIDLite(_ context.Context, id int64) (*Group, error) {
	return &Group{ID: id, Status: StatusActive, Platform: PlatformOpenAI}, nil
}
func (f *degradeFakeDB) GetValue(context.Context, string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.raw == "" {
		return "", ErrSettingNotFound
	}
	return f.raw, nil
}
func (f *degradeFakeDB) ListGroupDegradeSettings(ctx context.Context) (map[string]string, error) {
	v, err := f.GetValue(ctx, "")
	return map[string]string{GroupDegradePrefix + "8": v}, err
}
func (f *degradeFakeDB) CompareAndSwapGroupDegradeSetting(_ context.Context, _ int64, prev *string, next string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if prev == nil && f.raw != "" || prev != nil && *prev != f.raw {
		return false, nil
	}
	f.raw = next
	return true, nil
}
func (f *degradeFakeDB) GroupDegradeInterceptionStats(context.Context, int64) (GroupDegradeInterceptionStats, error) {
	return GroupDegradeInterceptionStats{}, nil
}
func (f *degradeFakeDB) ListByGroup(context.Context, int64) ([]Account, error) {
	return append([]Account(nil), f.rows...), nil
}
func (f *degradeFakeDB) ApplyGroupDegradeResult(_ context.Context, _ *Account, _ int64, g GroupDegradeGuard, r GroupDegradeResult) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var doc degradeDocument
	if json.Unmarshal([]byte(f.raw), &doc) != nil || doc.RunID != g.RunID || doc.Policy.Revision != g.Revision {
		return false, ErrGroupDegradeStale
	}
	f.applied = append(f.applied, r)
	return r.Degraded && doc.Policy.AutoPause, nil
}

func newDegradeTestService(t *testing.T, f *degradeFakeDB) *GroupDegradeService {
	ctx, cancel := context.WithCancel(context.Background())
	s := &GroupDegradeService{ctx: ctx, cancel: cancel, accounts: f, settings: f, groups: f, slots: make(chan struct{}, 2)}
	t.Cleanup(s.Stop)
	return s
}
func TestGroupDegradeModesAndConfirmation(t *testing.T) {
	ctx := t.Context()
	now := time.Now()
	a := Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true}
	inactive := a
	inactive.ID = 2
	inactive.Schedulable = false
	key := a
	key.ID = 3
	key.Type = AccountTypeAPIKey
	cooldown := a
	until := now.Add(time.Hour)
	cooldown.RateLimitResetAt = &until
	f := &degradeFakeDB{rows: []Account{a, key, inactive, cooldown}}
	s := newDegradeTestService(t, f)
	state, err := s.Get(ctx, 8)
	require.NoError(t, err)
	require.Equal(t, GroupDegradePolicy{Mode: "quick", ConfirmRounds: 2}, state.Policy)
	_, err = s.Run(ctx, 8, 0, false)
	require.Error(t, err)
	p := GroupDegradePolicy{Enabled: true, Mode: "answer", ConfirmRounds: 2, AutoPause: true}
	_, err = s.Update(ctx, 8, p)
	require.NoError(t, err)
	_, err = s.Update(ctx, 8, p)
	require.ErrorIs(t, err, ErrGroupDegradeStale)
	doc, _, err := s.load(ctx, 8)
	require.NoError(t, err)
	doc.StartedAt = &now
	doc.RunID = ""
	answer := groupDegradeDegraded
	var probes atomic.Int32
	s.probe = func(context.Context, *Account) groupDegradeOutcome {
		probes.Add(1)
		return groupDegradeOutcome{verdict: groupDegradeDegraded, usedWS: true}
	}
	s.verify = func(context.Context, *Account) groupDegradeOutcome { return groupDegradeOutcome{verdict: answer} }
	run := func(include bool) *GroupDegradeSummary {
		t.Helper()
		result, err := s.check(ctx, 8, doc, include)
		require.NoError(t, err)
		doc.Streaks = result.nextStreaks
		return result
	}
	first := run(false)
	require.Equal(t, 1, first.Total)
	require.Equal(t, 1, first.Pending)
	require.Equal(t, 1, first.AnswerChecks)
	require.Empty(t, f.applied)
	answer = groupDegradeInconclusive
	require.Equal(t, 1, run(false).Inconclusive)
	answer = groupDegradeDegraded
	require.Equal(t, 1, run(false).Pending)
	f.rows[0].Extra = map[string]any{"quya_degrade_resume_epoch": "after-manual-resume"}
	require.Equal(t, 1, run(false).Pending)
	require.Empty(t, f.applied)
	require.Equal(t, 1, run(false).Paused)
	require.Equal(t, int32(0), probes.Load())
	require.Len(t, f.applied, 1)
	doc.Policy.Mode = "quick"
	doc.Policy.VerifyAnswer = true
	answer = groupDegradeNormal
	r := run(true)
	require.Equal(t, 2, r.Normal)
	require.Equal(t, 2, r.AnswerChecks)
	require.Equal(t, 2, r.WSFallbacks)
	require.Empty(t, doc.Streaks)
	doc.Policy.VerifyAnswer = false
	r = run(false)
	require.Zero(t, r.AnswerChecks)
	require.Equal(t, 1, r.Pending)
}

func TestGroupDegradeMultipleReplicasAndStaleRun(t *testing.T) {
	ctx := t.Context()
	f := &degradeFakeDB{rows: []Account{{ID: 2, Status: StatusActive, Schedulable: true, Type: AccountTypeOAuth, Platform: PlatformOpenAI}}}
	s, peer := newDegradeTestService(t, f), newDegradeTestService(t, f)
	started := make(chan struct{}, 2)
	finish := make(chan struct{})
	s.probe = func(ctx context.Context, _ *Account) groupDegradeOutcome {
		started <- struct{}{}
		select {
		case <-ctx.Done():
		case <-finish:
		}
		return groupDegradeOutcome{verdict: groupDegradeDegraded}
	}
	peer.probe = s.probe
	policy := GroupDegradePolicy{Enabled: true, Mode: "quick", ConfirmRounds: 1, IntervalMinutes: 1}
	state, err := s.Update(ctx, 8, policy)
	require.NoError(t, err)
	require.NotNil(t, state.Status.NextRunAt)
	d, old, err := s.load(ctx, 8)
	require.NoError(t, err)
	d.reschedule(time.Now().Add(-2 * time.Minute))
	require.NoError(t, s.save(ctx, 8, old, d))
	s.tick(ctx)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timer did not claim due group")
	}
	peer.tick(ctx)
	_, err = peer.Run(ctx, 8, 1, false)
	require.ErrorIs(t, err, errDegradeRunning)
	p := state.Policy
	p.Enabled = false
	latest, err := peer.Update(ctx, 8, p)
	require.NoError(t, err)
	require.Nil(t, latest.Status.NextRunAt)
	close(finish)
	require.Eventually(t, func() bool { return len(s.slots) == 0 }, 2*time.Second, 10*time.Millisecond)
	state, err = s.Get(ctx, 8)
	require.NoError(t, err)
	require.False(t, state.Status.Running)
	require.Nil(t, state.Status.LastRun)
	require.Empty(t, f.applied)
	require.Empty(t, started)
}
