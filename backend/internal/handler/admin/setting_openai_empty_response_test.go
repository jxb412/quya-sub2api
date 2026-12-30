package admin

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestOpenAIEmptyResponseSettings(t *testing.T) {
	const (
		enabled = service.SettingKeyOpenAIEmptyResponseEnabled
		retry   = service.SettingKeyOpenAIEmptyResponseRetryEnabled
		maximum = service.SettingKeyOpenAIEmptyResponseMaxRetries
		free    = service.SettingKeyOpenAIEmptyResponseFree
		logging = service.SettingKeyOpenAIEmptyResponseLogEnabled
	)
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	update := func(body map[string]any, want service.OpenAIEmptyResponsePolicy) {
		t.Helper()
		rec := doUpdateSettings(t, h, body, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var result struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
		require.Equal(t, want.Enabled, result.Data[enabled])
		require.Equal(t, want.RetryEnabled, result.Data[retry])
		require.EqualValues(t, want.MaxRetries, result.Data[maximum])
		require.Equal(t, want.Free, result.Data[free])
		require.Equal(t, want.LogEnabled, result.Data[logging])
		require.Equal(t, want, h.settingService.GetOpenAIEmptyResponsePolicy(t.Context()))
	}
	legacy := map[string]any{"min_codex_version": "1.2.3"}
	update(legacy, service.OpenAIEmptyResponsePolicy{Enabled: true, RetryEnabled: true, MaxRetries: 1, Free: true, LogEnabled: true})
	before, err := h.settingService.GetAllSettings(t.Context())
	require.NoError(t, err)
	update(map[string]any{enabled: false, retry: false, maximum: 0, free: false, logging: false}, service.OpenAIEmptyResponsePolicy{})
	after, err := h.settingService.GetAllSettings(t.Context())
	require.NoError(t, err)
	changed := diffSettings(before, after, nil, nil, UpdateSettingsRequest{})
	for _, key := range []string{enabled, retry, maximum, free, logging} {
		require.Contains(t, changed, key)
	}
	partial := service.OpenAIEmptyResponsePolicy{Enabled: true, MaxRetries: 3, LogEnabled: true}
	update(map[string]any{enabled: true, maximum: 3, logging: true}, partial)
	update(legacy, partial)
	for _, key := range []string{enabled, retry, maximum, free, logging} {
		require.NotContains(t, repo.lastUpdates, key)
	}
	for _, bad := range []any{-1, 4, 1.5, "1", nil} {
		rec := doUpdateSettings(t, h, map[string]any{maximum: bad, free: true}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code)
	}
	rec := doUpdateSettings(t, h, map[string]any{enabled: nil}, nil)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	update(legacy, partial)
}
