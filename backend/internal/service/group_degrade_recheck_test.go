package service

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestGroupDegradeRecheckPolicy(t *testing.T) {
	f := &degradeFakeDB{}
	s := newDegradeTestService(t, f)
	ctx := t.Context()
	p := GroupDegradePolicy{Enabled: true, Mode: "quick", ConfirmRounds: 1, AutoPause: true, RecheckMinutes: 30}
	for _, minutes := range []int{-1, 1441} {
		bad := p
		bad.RecheckMinutes = minutes
		_, err := s.Update(ctx, 8, bad)
		require.Error(t, err)
	}
	for _, targets := range [][]int64{nil, {4}} {
		bad := p
		bad.AutoPause = false
		bad.ReassignGroupIDs = targets
		_, err := s.Update(ctx, 8, bad)
		require.Error(t, err)
	}
	save := func() degradeDocument {
		t.Helper()
		state, err := s.Update(ctx, 8, p)
		require.NoError(t, err)
		p = state.Policy
		doc, _, err := s.load(ctx, 8)
		require.NoError(t, err)
		return doc
	}
	first := save()
	require.NotEmpty(t, first.RecheckEpoch)
	require.Nil(t, first.NextRecheckAt)
	require.Nil(t, first.NextRunAt)
	p.RecheckMinutes = 1
	require.Equal(t, first.RecheckEpoch, save().RecheckEpoch)
	p.RecheckMinutes = 0
	require.Empty(t, save().RecheckEpoch)
	p.RecheckMinutes = 1440
	second := save()
	require.NotEqual(t, first.RecheckEpoch, second.RecheckEpoch)
	p.Enabled = false
	require.Empty(t, save().RecheckEpoch)
	p.Enabled = true
	require.NotEqual(t, second.RecheckEpoch, save().RecheckEpoch)
}

func TestGroupDegradeRecheckInterruptedPause(t *testing.T) {
	ctx := t.Context()
	s := newDegradeTestService(t, &degradeFakeDB{})
	p := GroupDegradePolicy{Mode: "quick", Enabled: true, AutoPause: true, ConfirmRounds: 2, IntervalMinutes: 60}
	state, err := s.Update(ctx, 8, p)
	require.NoError(t, err)
	d, prev, err := s.load(ctx, 8)
	require.NoError(t, err)
	d.Streaks = map[int64]degradeStreak{7: {Count: 1}}
	require.NoError(t, s.save(ctx, 8, prev, d))
	p = state.Policy
	p.RecheckMinutes = 5
	_, err = s.Update(ctx, 8, p)
	require.NoError(t, err)
	now, prev, err := s.load(ctx, 8)
	require.NoError(t, err)
	require.Equal(t, d.NextRunAt, now.NextRunAt)
	require.Equal(t, d.Streaks, now.Streaks)
	now.RunID, now.Trigger, now.LeaseUntil = "lost", "scheduled", 1
	require.NoError(t, s.save(ctx, 8, prev, now))
	_, err = s.Run(ctx, 8, now.Policy.Revision, false)
	require.NoError(t, err)
	s.wg.Wait()
	got, _, err := s.load(ctx, 8)
	require.NoError(t, err)
	require.True(t, got.recheckDue(time.Now()))
	s.tick(ctx)
	s.wg.Wait()
	after, _, err := s.load(ctx, 8)
	require.NoError(t, err)
	require.Nil(t, after.NextRecheckAt)
	require.Equal(t, got.NextRunAt, after.NextRunAt)
}

func TestGroupDegradeCustomRecheck(t *testing.T) {
	now := time.Now()
	old := degradeDocument{Policy: GroupDegradePolicy{Enabled: true, Mode: "custom", Checks: []string{"answer", "dingdong"}, AnswerQuestion: "bag", ConfirmRounds: 2, AutoPause: true, RecheckMinutes: 5},
		Streaks: map[int64]degradeStreak{1: {Count: 1}}, RecheckEpoch: "owned"}
	for _, q := range []string{"arithmetic", "bag"} {
		d := degradeDocument{Policy: old.Policy}
		d.Policy.AnswerQuestion = q
		d.Policy.RecheckMinutes = 10
		d.configureRecheck(old, now)
		require.Equal(t, q == "bag", len(d.Streaks) > 0)
		require.Equal(t, old.RecheckEpoch, d.RecheckEpoch)
	}
	f := &degradeFakeDB{}
	s := newDegradeTestService(t, f)
	s.verify = func(context.Context, *Account, string, GroupDegradeProfile, bool) groupDegradeOutcome {
		return groupDegradeOutcome{verdict: groupDegradeNormal}
	}
	for _, verdict := range []string{groupDegradeInconclusive, groupDegradeDegraded, groupDegradeNormal} {
		s.textProbe = func(context.Context, *Account, string, GroupDegradeProfile, int) groupDegradeOutcome {
			return groupDegradeOutcome{verdict: verdict}
		}
		out, asked := s.checkAccount(t.Context(), &Account{}, old.Policy, old.Policy.selectedChecks())
		require.True(t, asked)
		require.Equal(t, verdict, out.verdict)
	}
}

func TestGroupDegradeRecheckExplicitDefaults(t *testing.T) {
	now := time.Now()
	for _, mode := range []string{"answer", "quick"} {
		old := degradeDocument{
			Policy: GroupDegradePolicy{
				Enabled: true, Mode: "profiled", Checks: []string{mode}, VerifyAnswer: mode == "quick",
				CheckProfiles: map[string]GroupDegradeProfile{"answer": {Model: GroupDegradeAnswerModel, Effort: "low"}},
				AutoPause:     true, ConfirmRounds: 2, IntervalMinutes: 5, RecheckMinutes: 7,
			},
			NextRunAt: &now, Streaks: map[int64]degradeStreak{7: {Count: 1}},
		}
		web := degradeDocument{Policy: old.Policy}
		web.Policy.Mode, web.Policy.Checks, web.Policy.CheckProfiles = mode, nil, nil
		web.Policy.RecheckMinutes = 12
		web.configureRecheck(old, now)
		require.Equal(t, old.Streaks, web.Streaks)
		require.Equal(t, old.NextRunAt, web.NextRunAt)

		changed := degradeDocument{Policy: old.Policy}
		changed.Policy.RecheckMinutes = 12
		changed.Policy.CheckProfiles = map[string]GroupDegradeProfile{"answer": {Model: GroupDegradeAnswerModel, Effort: "high"}}
		changed.configureRecheck(old, now)
		require.Empty(t, changed.Streaks)
	}
}

func TestGroupDegradeRecheckTimer(t *testing.T) {
	ctx := t.Context()
	a := Account{ID: 1, Status: StatusActive, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Schedulable: true}
	f := &degradeFakeDB{rows: []Account{a}}
	s := newDegradeTestService(t, f)
	profile := GroupDegradeProfile{Model: "gpt-6-luna", Effort: "medium"}
	p := GroupDegradePolicy{Mode: "profiled", Checks: []string{"answer"}, Enabled: true, AutoPause: true, ConfirmRounds: 1, RecheckMinutes: 2,
		CheckProfiles: map[string]GroupDegradeProfile{"answer": profile}}
	_, err := s.Update(ctx, 8, p)
	require.NoError(t, err)
	s.verify = func(context.Context, *Account, string, GroupDegradeProfile, bool) groupDegradeOutcome {
		return groupDegradeOutcome{verdict: groupDegradeDegraded}
	}
	_, err = s.Run(ctx, 8, 1, false)
	require.NoError(t, err)
	s.wg.Wait()
	d, prev, err := s.load(ctx, 8)
	require.NoError(t, err)
	require.Equal(t, 1, d.LastRun.Paused)
	require.NotNil(t, d.NextRecheckAt)
	require.Nil(t, d.NextRunAt)
	require.False(t, d.recheckDue(time.Now()))
	past := time.Now().UTC().Add(-3 * time.Minute)
	d.NextRecheckAt = &past
	d.Streaks[19] = degradeStreak{Count: 1}
	require.NoError(t, s.save(ctx, 8, prev, d))
	account := func(id, group int64, since time.Time, epoch string) Account {
		c := a
		c.ID = id
		c.Schedulable = false
		c.Extra = map[string]any{"fast_degrade_check": map[string]any{
			"group_id": group, "degraded": true, "auto_paused": true, "recheck_since": since, "recheck_epoch": epoch,
		}}
		return c
	}
	newPause := time.Now().UTC()
	epoch := d.RecheckEpoch
	cooling := account(6, 8, past, epoch)
	future := newPause.Add(time.Hour)
	cooling.RateLimitResetAt = &future
	manual := a
	manual.Schedulable = false
	f.rows = []Account{account(1, 8, past, epoch), account(2, 8, past, epoch), account(3, 8, past, epoch),
		account(4, 9, past, epoch), account(5, 8, newPause, epoch), cooling, account(7, 8, past, "old"), manual, a}
	var calls atomic.Int32
	s.verify = func(_ context.Context, acc *Account, _ string, actual GroupDegradeProfile, _ bool) groupDegradeOutcome {
		if actual != profile {
			t.Errorf("recheck used %+v instead of %+v", actual, profile)
		}
		calls.Add(1)
		switch acc.ID {
		case 1:
			return groupDegradeOutcome{verdict: groupDegradeNormal}
		case 2:
			return groupDegradeOutcome{verdict: groupDegradeDegraded}
		default:
			return groupDegradeOutcome{verdict: groupDegradeInconclusive}
		}
	}
	s.tick(ctx)
	s.wg.Wait()
	s.tick(ctx)
	s.wg.Wait()
	got, _, err := s.load(ctx, 8)
	require.NoError(t, err)
	require.Equal(t, int32(3), calls.Load())
	require.Equal(t, d.LastRun, got.LastRun)
	require.Equal(t, d.Streaks, got.Streaks)
	require.Nil(t, got.NextRunAt)
	require.NotNil(t, got.NextRecheckAt)
	require.True(t, got.NextRecheckAt.Equal(newPause.Add(2*time.Minute)))
	require.NotNil(t, got.LastRecheck)
	require.Equal(t, 1, got.LastRecheck.Resumed)
	require.Equal(t, 2, got.LastRecheck.Waiting)
	require.Equal(t, 1, got.LastRecheck.Inconclusive)
	require.Equal(t, 1, got.LastRecheck.Degraded)
	require.True(t, f.guards[1].Recheck)
	require.True(t, f.guards[3].Recheck)
}
