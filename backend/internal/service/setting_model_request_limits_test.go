package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestModelRequestLimitsValidation(t *testing.T) {
	rule := func(id string, models ...string) ModelRequestLimitRule {
		return ModelRequestLimitRule{ID: id, Models: models, WindowSeconds: 1, MaxRequests: 1}
	}
	require.NoError(t, normalizeModelRequestLimits([]ModelRequestLimitRule{rule(strings.Repeat("a", 64), strings.Repeat("b", 200))}))
	for _, invalid := range [][]ModelRequestLimitRule{
		make([]ModelRequestLimitRule, 51),
		{rule("", "m")}, {rule("a.b", "m")}, {rule(strings.Repeat("a", 65), "m")},
		{rule("same", "a"), rule("same", "b")},
		{rule("a")}, {rule("a", make([]string, 101)...)},
		{rule("a", "  ")}, {rule("a", strings.Repeat("模", 67))},
		{rule("a", "m*")}, {rule("a", "m?")}, {rule("a", "m\x00")}, {rule("a", "\tm")},
		{rule("a", "m", " M ")}, {rule("a", "M"), rule("b", " m ")},
		{{ID: "a", Models: []string{"m"}, MaxRequests: 1, WindowSeconds: 0}},
		{{ID: "a", Models: []string{"m"}, MaxRequests: 1, WindowSeconds: 3601}},
		{{ID: "a", Models: []string{"m"}, MaxRequests: 10001, WindowSeconds: 1}},
	} {
		require.Error(t, normalizeModelRequestLimits(invalid), "%v", invalid)
	}
}

func TestModelRequestLimitsSnapshot(t *testing.T) {
	ctx := t.Context()
	repo := &timeoutTestRepo{values: map[string]string{}}
	s := &SettingService{settingRepo: repo}
	initial := s.GetModelRequestLimits(ctx)
	require.Equal(t, initial, s.GetModelRequestLimits(ctx))
	require.Equal(t, 1, repo.reads)
	custom := []ModelRequestLimitRule{{ID: "custom", Enabled: true, Models: []string{"other"}, WindowSeconds: 5, MaxRequests: 3}}
	s.publishModelRequestLimits(custom)
	custom[0].Enabled = false
	custom[0].Models[0] = "modified"
	cached := s.GetModelRequestLimits(ctx)
	require.True(t, cached[0].Enabled)
	require.Equal(t, []string{"other"}, cached[0].Models)
	require.Equal(t, "luna", initial[0].ID)

	// A save on another node becomes visible at expiry. A failed refresh
	// cannot resurrect defaults after an explicit clear.
	repo.values[SettingKeyModelRequestLimits] = "[]"
	s.modelRequestLimitsCache.Store(&cachedModelRequestLimits{rules: cached})
	require.Equal(t, []ModelRequestLimitRule{}, s.GetModelRequestLimits(ctx))
	repo.err = errors.New("database unavailable")
	s.modelRequestLimitsCache.Store(&cachedModelRequestLimits{rules: []ModelRequestLimitRule{}})
	require.Equal(t, []ModelRequestLimitRule{}, s.GetModelRequestLimits(ctx))
	require.Equal(t, 3, repo.reads)
}
