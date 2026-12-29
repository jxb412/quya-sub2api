package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGroupDegradeKnowledgeDateSettings(t *testing.T) {
	ctx := t.Context()
	f := &degradeFakeDB{}
	s := newDegradeTestService(t, f)
	for _, tc := range []struct {
		key     string
		retries int
	}{
		{"knowledge_date", -1}, {"knowledge_date", 4}, {"quick", 1}, {"answer", 1}, {"dingdong", 1},
	} {
		checks := []string{tc.key}
		_, err := s.Update(ctx, 8, GroupDegradePolicy{Mode: "custom", Checks: checks, ConfirmRounds: 1, KnowledgeDateRetries: tc.retries})
		require.ErrorIs(t, err, errDegradeInvalid)
		_, err = s.UpdateRecovery(ctx, 8, GroupDegradeRecoveryPolicy{Checks: checks, KnowledgeDateRetries: tc.retries})
		require.ErrorIs(t, err, errRecoveryPolicy)
	}
	require.Empty(t, f.raw)
	p := GroupDegradePolicy{Mode: "custom", Checks: []string{"knowledge_date"}, KnowledgeDateRetries: 3,
		Enabled: true, AutoPause: true, RecheckMinutes: 10, ConfirmRounds: 2}
	_, err := s.Update(ctx, 8, p)
	require.NoError(t, err)
	doc, prev, err := s.load(ctx, 8)
	require.NoError(t, err)
	require.Equal(t, 3, doc.Policy.KnowledgeDateRetries)
	doc.Streaks = map[int64]degradeStreak{7: {Count: 1}}
	require.NoError(t, s.save(ctx, 8, prev, doc))
	_, err = s.UpdateRecovery(ctx, 8, GroupDegradeRecoveryPolicy{Checks: p.Checks, KnowledgeDateRetries: 1})
	require.NoError(t, err)
	// Editing the timer alone preserves the streak, but changing the date rule
	// simultaneously must reset the streak without dropping any owned pauses.
	changed := doc.Policy
	changed.RecheckMinutes, changed.KnowledgeDateRetries = 15, 0
	_, err = s.Update(ctx, 8, changed)
	require.NoError(t, err)
	after, _, err := s.load(ctx, 8)
	require.NoError(t, err)
	require.Equal(t, doc.RecheckEpoch, after.RecheckEpoch)
	require.Empty(t, after.Streaks)
	require.Zero(t, after.Policy.KnowledgeDateRetries)
	require.Equal(t, 1, after.Recovery.Policy.KnowledgeDateRetries)
}

func TestGroupDegradeAnswerRetrySelection(t *testing.T) {
	ctx := t.Context()
	profiles := map[string]GroupDegradeProfile{"answer": {Model: GroupDegradeAnswerModel, Effort: "xhigh"}}
	for _, p := range []GroupDegradePolicy{
		{Mode: "answer"},
		{Mode: "both"},
		{Mode: "custom", Checks: []string{"answer"}},
		{Mode: "custom", Checks: []string{"quick", "answer"}},
		{Mode: "custom", Checks: []string{"answer", "dingdong"}, AnswerQuestion: "arithmetic"},
		{Mode: "profiled", Checks: []string{"answer"}, AnswerQuestion: "bag", CheckProfiles: profiles},
	} {
		s := newDegradeTestService(t, &degradeFakeDB{})
		p.ConfirmRounds, p.AnswerRetryOnce = 2, true
		_, err := s.Update(ctx, 8, p)
		require.NoError(t, err, "%+v", p)
		state, err := s.Get(ctx, 8)
		require.NoError(t, err)
		require.True(t, state.Policy.AnswerRetryOnce)
		require.Contains(t, state.Policy.selectedChecks(), groupCheckAnswer)
	}

	f := &degradeFakeDB{}
	s := newDegradeTestService(t, f)
	for _, p := range []GroupDegradePolicy{
		{Mode: "quick"},
		{Mode: "quick", VerifyAnswer: true},
		{Mode: "profiled", Checks: []string{"quick"}, VerifyAnswer: true, CheckProfiles: profiles},
		{Mode: "custom", Checks: []string{"quick", "dingdong"}},
		{Mode: "custom", Checks: []string{"answer"}, AnswerQuestion: "unknown"},
	} {
		p.ConfirmRounds, p.AnswerRetryOnce = 2, true
		_, err := s.Update(ctx, 8, p)
		require.ErrorIs(t, err, errDegradeInvalid, "%+v", p)
	}
	for _, key := range []string{"quick", "knowledge_date", "dingdong"} {
		_, err := s.UpdateRecovery(ctx, 8, GroupDegradeRecoveryPolicy{Checks: []string{key}, AnswerRetryOnce: true})
		require.ErrorIs(t, err, errRecoveryPolicy)
	}
	require.Empty(t, f.raw)
}

func TestGroupDegradeAnswerRetryIndependentSettings(t *testing.T) {
	ctx := t.Context()
	f := &degradeFakeDB{}
	s, peer := newDegradeTestService(t, f), newDegradeTestService(t, f)
	p := GroupDegradePolicy{
		Mode: "custom", Checks: []string{"answer"}, AnswerQuestion: "bag",
		Enabled: true, AutoPause: true, RecheckMinutes: 10, ConfirmRounds: 2,
	}
	_, err := s.Update(ctx, 8, p)
	require.NoError(t, err)
	first, prev, err := s.load(ctx, 8)
	require.NoError(t, err)
	require.False(t, first.Policy.AnswerRetryOnce)
	first.Streaks = map[int64]degradeStreak{7: {Count: 1}}
	require.NoError(t, s.save(ctx, 8, prev, first))

	// An independently saved recovery check must not alter the regular streak.
	recovery, err := peer.UpdateRecovery(ctx, 8, GroupDegradeRecoveryPolicy{Checks: []string{"answer"}, AnswerRetryOnce: true})
	require.NoError(t, err)
	mid, _, err := s.load(ctx, 8)
	require.NoError(t, err)
	require.Equal(t, first.Policy, mid.Policy)
	require.Equal(t, first.Streaks, mid.Streaks)
	probes, err := mid.Recovery.Policy.probes(8)
	require.NoError(t, err)
	require.True(t, probes.AnswerRetryOnce)

	// A timer edit normally preserves the streak. Changing the retry rule at
	// the same time must invalidate it without abandoning owned pauses.
	p = mid.Policy
	p.RecheckMinutes, p.AnswerRetryOnce = 15, true
	saved, err := s.Update(ctx, 8, p)
	require.NoError(t, err)
	recovery.Policy.AnswerRetryOnce = false
	_, err = peer.UpdateRecovery(ctx, 8, recovery.Policy)
	require.NoError(t, err)
	after, _, err := s.load(ctx, 8)
	require.NoError(t, err)
	require.Empty(t, after.Streaks)
	require.Equal(t, first.RecheckEpoch, after.RecheckEpoch)
	require.True(t, after.Policy.AnswerRetryOnce)
	require.False(t, after.Recovery.Policy.AnswerRetryOnce)
	saved.Policy.AnswerRetryOnce = false
	_, err = s.Update(ctx, 8, saved.Policy)
	require.NoError(t, err)
	require.NotContains(t, f.raw, "answer_retry_once")
}
