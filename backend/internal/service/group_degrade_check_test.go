package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

type degradeFakeDB struct {
	GroupRepository
	mu            sync.Mutex
	raw           string
	rows          []Account
	applied       []GroupDegradeResult
	groups        []Group
	otherSettings map[string]string
	guards        map[int64]GroupDegradeGuard
	applyErrors   map[int64]error
}

func (f *degradeFakeDB) GetByIDLite(_ context.Context, id int64) (*Group, error) {
	return &Group{ID: id, Status: StatusActive, Platform: PlatformOpenAI}, nil
}
func (f *degradeFakeDB) ListActiveByPlatform(context.Context, string) ([]Group, error) {
	return f.groups, nil
}
func (f *degradeFakeDB) GetValue(context.Context, string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.raw == "" {
		return "", ErrSettingNotFound
	}
	return f.raw, nil
}
func (f *degradeFakeDB) ListGroupDegradeSettings(context.Context) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rows := make(map[string]string, len(f.otherSettings)+1)
	for key, raw := range f.otherSettings {
		rows[key] = raw
	}
	if f.raw != "" {
		rows[GroupDegradePrefix+"8"] = f.raw
	}
	return rows, nil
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
func (f *degradeFakeDB) ApplyGroupDegradeResult(_ context.Context, a *Account, _ int64, g GroupDegradeGuard, r GroupDegradeResult) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var doc degradeDocument
	if json.Unmarshal([]byte(f.raw), &doc) != nil || doc.RunID != g.RunID || doc.Policy.Revision != g.Revision {
		return false, ErrGroupDegradeStale
	}
	if f.guards == nil {
		f.guards = make(map[int64]GroupDegradeGuard)
	}
	f.guards[a.ID] = g
	if err := f.applyErrors[a.ID]; err != nil {
		return false, err
	}
	f.applied = append(f.applied, r)
	return r.Degraded && doc.Policy.AutoPause, nil
}

func newDegradeTestService(t *testing.T, f *degradeFakeDB) *GroupDegradeService {
	ctx, cancel := context.WithCancel(context.Background())
	s := &GroupDegradeService{ctx: ctx, cancel: cancel, accounts: degradeTestAccounts{f}, settings: f, groups: f, slots: make(chan struct{}, 2)}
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
	s.verify = func(context.Context, *Account, string, GroupDegradeProfile, bool) groupDegradeOutcome {
		return groupDegradeOutcome{verdict: answer}
	}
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

func TestGroupDegradeBoth(t *testing.T) {
	ctx := t.Context()
	p := GroupDegradePolicy{Enabled: true, Mode: "both", ConfirmRounds: 1, AutoPause: true}
	for _, tc := range []struct{ quick, answer, want, reason string }{
		{"normal", "normal", "normal", "both_normal"},
		{"normal", "degraded", "degraded", "answer_wrong_twice"},
		{"degraded", "normal", "degraded", "silent_model_rewrite"},
		{"degraded", "degraded", "degraded", "silent_model_rewrite"},
		{"inconclusive", "degraded", "degraded", "answer_wrong_twice"},
		{"degraded", "inconclusive", "degraded", "silent_model_rewrite"},
		{"normal", "inconclusive", "inconclusive", ""},
		{"inconclusive", "normal", "inconclusive", ""},
		{"inconclusive", "inconclusive", "inconclusive", ""},
	} {
		t.Run(tc.quick+"_"+tc.answer, func(t *testing.T) {
			f := &degradeFakeDB{rows: []Account{{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true}}}
			s := newDegradeTestService(t, f)
			conflict := p
			conflict.VerifyAnswer = true
			_, err := s.Update(ctx, 8, conflict)
			require.ErrorIs(t, err, errDegradeInvalid)
			_, err = s.Update(ctx, 8, p)
			require.NoError(t, err)
			var probes, answers atomic.Int32
			s.probe = func(context.Context, *Account) groupDegradeOutcome {
				probes.Add(1)
				return groupDegradeOutcome{verdict: tc.quick, usedWS: true, reason: "silent_model_rewrite", message: "模型异常"}
			}
			s.verify = func(context.Context, *Account, string, GroupDegradeProfile, bool) groupDegradeOutcome {
				answers.Add(1)
				return groupDegradeOutcome{verdict: tc.answer, reason: "answer_wrong_twice"}
			}
			_, err = s.Run(ctx, 8, 1, false)
			require.NoError(t, err)
			s.wg.Wait()
			d, _, err := s.load(ctx, 8)
			require.NoError(t, err)
			r := d.LastRun
			require.NotNil(t, r)
			require.EqualValues(t, 1, probes.Load())
			require.EqualValues(t, 1, answers.Load())
			require.Equal(t, 1, r.Total)
			require.Equal(t, 1, r.AnswerChecks)
			require.Equal(t, 1, r.WSFallbacks)
			require.Equal(t, 1, r.Normal+r.Inconclusive+r.Degraded)
			if tc.want == "inconclusive" {
				require.Equal(t, 1, r.Inconclusive)
				require.Empty(t, f.applied)
				return
			}
			require.Len(t, f.applied, 1)
			require.Equal(t, tc.reason, f.applied[0].Reason)
			require.Equal(t, tc.want == "degraded", f.applied[0].Degraded)
			if tc.want == "degraded" {
				require.Equal(t, 1, r.Paused)
				require.Equal(t, 1, r.Degraded)
			} else {
				require.Equal(t, 1, r.Normal)
				require.Zero(t, r.Paused)
			}
		})
	}
}

func TestGroupDegradeCustomSelection(t *testing.T) {
	f := &degradeFakeDB{}
	s := newDegradeTestService(t, f)
	for _, tc := range []struct {
		mode     string
		keys     []string
		question string
		verify   bool
	}{
		{"custom", nil, "", false},
		{"custom", []string{"dingdong", "dingdong"}, "", false},
		{"custom", []string{"knowledge_date", "other"}, "", false},
		{"custom", []string{"knowledge_date"}, "bag", false},
		{"custom", []string{"answer"}, "other", false},
		{"custom", []string{"quick", "dingdong"}, "", true},
		{"answer", nil, "bag", false},
		{"both", []string{"knowledge_date"}, "", false},
	} {
		_, err := s.Update(t.Context(), 8, GroupDegradePolicy{
			Mode: tc.mode, Checks: tc.keys, AnswerQuestion: tc.question,
			VerifyAnswer: tc.verify, ConfirmRounds: 1,
		})
		require.ErrorIs(t, err, errDegradeInvalid, "%+v", tc)
	}
	require.Empty(t, f.raw)
}

func TestGroupDegradeProfilePolicy(t *testing.T) {
	ctx := t.Context()
	s := newDegradeTestService(t, &degradeFakeDB{})
	profile := GroupDegradeProfile{Model: "org/model:128k", Effort: "medium"}
	p := GroupDegradePolicy{Mode: "profiled", Checks: []string{"quick"}, VerifyAnswer: true, ConfirmRounds: 2,
		CheckProfiles: map[string]GroupDegradeProfile{"answer": profile}}
	state, err := s.Update(ctx, 8, p)
	require.NoError(t, err)
	stored, err := s.Get(ctx, 8)
	require.NoError(t, err)
	require.Equal(t, state.Policy, stored.Policy)
	require.Equal(t, profile, stored.Policy.CheckProfile("answer"))
	s.probe = func(context.Context, *Account) groupDegradeOutcome {
		return groupDegradeOutcome{verdict: groupDegradeDegraded}
	}
	s.verify = func(_ context.Context, _ *Account, key string, actual GroupDegradeProfile, retryOnce bool) groupDegradeOutcome {
		require.False(t, retryOnce)
		require.Empty(t, key)
		require.Equal(t, profile, actual)
		return groupDegradeOutcome{verdict: groupDegradeNormal}
	}
	out, asked := s.checkAccount(ctx, &Account{}, stored.Policy, stored.Policy.selectedChecks())
	require.True(t, asked)
	require.Equal(t, groupDegradeNormal, out.verdict)
	for _, bad := range []GroupDegradeProfile{
		{Model: "", Effort: "low"}, {Model: "model", Effort: ""}, {Model: "model", Effort: "turbo"},
		{Model: "a\nb", Effort: "low"}, {Model: strings.Repeat("a", 129), Effort: "high"},
	} {
		p.CheckProfiles["answer"] = bad
		require.False(t, p.valid())
	}
	for _, key := range []string{"unknown", "quick", "knowledge_date", "dingdong"} {
		p.CheckProfiles = map[string]GroupDegradeProfile{key: profile}
		require.False(t, p.valid())
	}
	p.CheckProfiles = nil
	require.False(t, p.valid())
	p = stored.Policy
	p.VerifyAnswer = false
	require.False(t, p.valid())
	p.Mode, p.Checks = "answer", nil
	require.False(t, p.valid())
	p.CheckProfiles = nil
	_, err = s.Update(ctx, 8, p)
	require.NoError(t, err)
	reset, err := s.Get(ctx, 8)
	require.NoError(t, err)
	require.Empty(t, reset.Policy.CheckProfiles)
	require.Equal(t, GroupDegradeProfile{Model: "gpt-6.3-astra", Effort: "low"}, reset.Policy.CheckProfile("answer"))
}

func TestGroupDegradeCustomRound(t *testing.T) {
	ctx := t.Context()
	f := &degradeFakeDB{rows: []Account{{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true}}}
	s := newDegradeTestService(t, f)
	p := GroupDegradePolicy{Enabled: true, Mode: "custom", Checks: []string{"dingdong", "answer", "knowledge_date", "quick"},
		AnswerQuestion: "bag", ConfirmRounds: 2, AutoPause: true, RecheckMinutes: 10}
	_, err := s.Update(ctx, 8, p)
	require.NoError(t, err)
	var calls []string
	s.probe = func(context.Context, *Account) groupDegradeOutcome {
		calls = append(calls, "quick")
		return groupDegradeOutcome{verdict: groupDegradeInconclusive, usedWS: true}
	}
	s.verify = func(_ context.Context, _ *Account, key string, _ GroupDegradeProfile, _ bool) groupDegradeOutcome {
		calls = append(calls, key)
		return groupDegradeOutcome{verdict: groupDegradeNormal}
	}
	s.textProbe = func(_ context.Context, _ *Account, key string, _ GroupDegradeProfile, _ int) groupDegradeOutcome {
		calls = append(calls, key)
		return groupDegradeOutcome{verdict: groupDegradeDegraded, reason: key, message: "异常"}
	}
	for round := 1; round <= 2; round++ {
		calls = nil
		_, err = s.Run(ctx, 8, 1, false)
		require.NoError(t, err)
		s.wg.Wait()
		doc, _, err := s.load(ctx, 8)
		require.NoError(t, err)
		require.Equal(t, []string{"quick", "bag", "knowledge_date", "dingdong"}, calls)
		require.Equal(t, 1, doc.LastRun.AnswerChecks)
		require.Equal(t, 1, doc.LastRun.WSFallbacks)
		if round == 1 {
			require.Equal(t, 1, doc.LastRun.Pending)
			require.Empty(t, f.applied)
		} else {
			require.Equal(t, 1, doc.LastRun.Paused)
			require.Len(t, f.applied, 1)
			require.Contains(t, f.applied[0].Message, "知识库日期")
			require.Contains(t, f.applied[0].Message, "叮咚鸡")
		}
	}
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

func TestGroupDegradeReassignmentTargets(t *testing.T) {
	f := &degradeFakeDB{groups: []Group{
		{ID: 8, Status: StatusActive, Platform: PlatformOpenAI},
		{ID: 9, Status: StatusDisabled, Platform: PlatformOpenAI},
		{ID: 10, Status: StatusActive, Platform: PlatformAnthropic},
	}}
	ids := make([]int64, 51)
	for i := range ids {
		ids[i] = int64(i + 11)
		f.groups = append(f.groups, Group{ID: ids[i], Status: StatusActive, Platform: PlatformOpenAI})
	}
	s := newDegradeTestService(t, f)
	for _, tc := range []struct {
		name    string
		targets []int64
		pause   bool
	}{
		{"pause and move", []int64{11}, true},
		{"source included", []int64{11, 8}, false},
		{"duplicate", []int64{11, 12, 11}, false},
		{"zero", []int64{0}, false},
		{"negative", []int64{-1}, false},
		{"missing", []int64{11, 100}, false},
		{"inactive", []int64{11, 9}, false},
		{"wrong platform", []int64{10}, false},
		{"too many", ids, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := s.Update(t.Context(), 8, GroupDegradePolicy{Enabled: true, Mode: "quick", ConfirmRounds: 1, AutoPause: tc.pause, ReassignGroupIDs: tc.targets})
			require.ErrorIs(t, err, ErrGroupDegradeTargets)
			require.Empty(t, f.raw)
		})
	}
	for _, pause := range []bool{false, true} {
		_, err := s.Update(t.Context(), 8, GroupDegradePolicy{
			Enabled: true, Mode: "quick", ConfirmRounds: 1, AutoPause: pause, EnableSyncOnReassign: true,
		})
		require.ErrorIs(t, err, ErrGroupDegradeTargets)
		require.Empty(t, f.raw)
	}
	state, err := s.Update(t.Context(), 8, GroupDegradePolicy{Enabled: true, Mode: "quick", ConfirmRounds: 1, ReassignGroupIDs: ids[:50]})
	require.NoError(t, err)
	require.Equal(t, ids[:50], state.Policy.ReassignGroupIDs)
	require.False(t, state.Policy.EnableSyncOnReassign)
}

func TestGroupDegradeReassignmentCycle(t *testing.T) {
	ctx := t.Context()
	f := &degradeFakeDB{groups: []Group{
		{ID: 9, Status: StatusActive, Platform: PlatformOpenAI},
		{ID: 10, Status: StatusActive, Platform: PlatformOpenAI},
		{ID: 11, Status: StatusActive, Platform: PlatformOpenAI},
	}, otherSettings: map[string]string{
		GroupDegradePrefix + "10": `{"policy":{"enabled":true,"mode":"quick","revision":1,"confirm_rounds":2,"reassign_group_ids":[11]}}`,
		GroupDegradePrefix + "11": `{"policy":{"enabled":true,"mode":"quick","revision":1,"confirm_rounds":2,"reassign_group_ids":[8]}}`,
	}}
	s := newDegradeTestService(t, f)
	p := GroupDegradePolicy{Enabled: true, Mode: "quick", ConfirmRounds: 2, ReassignGroupIDs: []int64{9, 10}}
	_, err := s.Update(ctx, 8, p)
	require.Equal(t, "GROUP_DEGRADE_CYCLE", infraerrors.Reason(err))
	require.Empty(t, f.raw)

	// A disabled intermediate policy stops the path back to the source.
	backEdge := f.otherSettings[GroupDegradePrefix+"11"]
	f.otherSettings[GroupDegradePrefix+"11"] = `{"policy":{"enabled":false,"mode":"quick","revision":2,"confirm_rounds":2,"reassign_group_ids":[8]}}`
	state, err := s.Update(ctx, 8, p)
	require.NoError(t, err)
	// Another replica may have committed the other half after validation.
	f.otherSettings[GroupDegradePrefix+"11"] = backEdge
	_, err = s.Run(ctx, 8, state.Policy.Revision, false)
	require.Equal(t, "GROUP_DEGRADE_CYCLE", infraerrors.Reason(err))
	require.Empty(t, s.slots)
	require.Empty(t, f.applied)
}

func TestGroupDegradeReassignmentResults(t *testing.T) {
	ctx := t.Context()
	f := &degradeFakeDB{
		groups: []Group{
			{ID: 9, Status: StatusActive, Platform: PlatformOpenAI},
			{ID: 10, Status: StatusActive, Platform: PlatformOpenAI},
		},
		applyErrors: map[int64]error{2: errors.New("private storage error"), 3: ErrGroupDegradeStale},
	}
	for id := int64(1); id <= 4; id++ {
		f.rows = append(f.rows, Account{ID: id, Status: StatusActive, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Schedulable: id != 4, GroupIDs: []int64{8, 9, 15}})
	}
	s := newDegradeTestService(t, f)
	s.probe = func(context.Context, *Account) groupDegradeOutcome {
		return groupDegradeOutcome{verdict: groupDegradeDegraded, reason: "silent_model_rewrite"}
	}
	p := GroupDegradePolicy{Enabled: true, Mode: "quick", ConfirmRounds: 2, ReassignGroupIDs: []int64{9, 10}, EnableSyncOnReassign: true}
	state, err := s.Update(ctx, 8, p)
	require.NoError(t, err)
	run := func() degradeDocument {
		t.Helper()
		_, err := s.Run(ctx, 8, state.Policy.Revision, true)
		require.NoError(t, err)
		s.wg.Wait()
		d, _, err := s.load(ctx, 8)
		require.NoError(t, err)
		require.NotNil(t, d.LastRun)
		return d
	}
	first := run()
	require.Equal(t, 4, first.LastRun.Pending)
	require.Zero(t, first.LastRun.Reassigned)
	require.Empty(t, f.guards)
	second := run()
	r := second.LastRun
	require.Equal(t, 4, r.Total)
	require.Equal(t, 3, r.Degraded)
	require.Equal(t, 1, r.Reassigned)
	require.Equal(t, 1, r.ReassignFailed)
	require.Equal(t, 1, r.Inconclusive)
	require.Zero(t, r.Paused)
	require.Zero(t, r.Pending)
	require.True(t, r.IncludePaused)
	require.Equal(t, []int64{9, 10}, r.ReassignGroupIDs)
	require.True(t, r.EnableSyncOnReassign)
	require.Len(t, r.DegradedAccounts, 3)
	require.Equal(t, int64(1), r.DegradedAccounts[0].AccountID)
	require.True(t, r.DegradedAccounts[0].Reassigned)
	require.Equal(t, int64(2), r.DegradedAccounts[1].AccountID)
	require.True(t, r.DegradedAccounts[1].ReassignFailed)
	require.False(t, r.DegradedAccounts[1].Reassigned)
	// A manually included paused account can be marked but must not move.
	require.Equal(t, int64(4), r.DegradedAccounts[2].AccountID)
	require.False(t, r.DegradedAccounts[2].Reassigned)
	require.False(t, r.DegradedAccounts[2].ReassignFailed)
	require.NotContains(t, f.raw, "private storage error")
	require.Equal(t, []int64{9, 10}, f.guards[1].ReassignGroupIDs)
	require.True(t, f.guards[1].EnableSyncOnReassign)
	require.NotContains(t, second.Streaks, int64(1))
	require.Equal(t, 2, second.Streaks[2].Count)
	require.NotContains(t, second.Streaks, int64(3))

	// The previous run must retain its own targets and counters after an edit.
	p = state.Policy
	p.ReassignGroupIDs = []int64{10}
	p.EnableSyncOnReassign = false
	_, err = s.Update(ctx, 8, p)
	require.NoError(t, err)
	current, _, err := s.load(ctx, 8)
	require.NoError(t, err)
	require.Empty(t, current.Streaks)
	require.Equal(t, []int64{10}, current.Policy.ReassignGroupIDs)
	require.False(t, current.Policy.EnableSyncOnReassign)
	require.Equal(t, r, current.LastRun)
}

func TestGroupDegradeLegacyPolicyWithoutReassignment(t *testing.T) {
	f := &degradeFakeDB{
		raw:  `{"policy":{"mode":"quick","enabled":true,"confirm_rounds":1,"auto_pause":true,"revision":7},"last_run":{"group_id":8,"paused":1}}`,
		rows: []Account{{ID: 1, Status: StatusActive, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Schedulable: true}},
	}
	s := newDegradeTestService(t, f)
	s.probe = func(context.Context, *Account) groupDegradeOutcome {
		return groupDegradeOutcome{verdict: groupDegradeDegraded}
	}
	state, err := s.Get(t.Context(), 8)
	require.NoError(t, err)
	require.Empty(t, state.Policy.ReassignGroupIDs)
	require.NotNil(t, state.Status.LastRun)
	require.Zero(t, state.Status.LastRun.Reassigned)
	_, err = s.Run(t.Context(), 8, state.Policy.Revision, false)
	require.NoError(t, err)
	s.wg.Wait()
	state, err = s.Get(t.Context(), 8)
	require.NoError(t, err)
	r := state.Status.LastRun
	require.NotNil(t, r)
	require.Equal(t, 1, r.Paused)
	require.Zero(t, r.Reassigned)
	require.Zero(t, r.ReassignFailed)
	require.Len(t, r.DegradedAccounts, 1)
	require.True(t, r.DegradedAccounts[0].Paused)
	require.Empty(t, f.guards[1].ReassignGroupIDs)
}
