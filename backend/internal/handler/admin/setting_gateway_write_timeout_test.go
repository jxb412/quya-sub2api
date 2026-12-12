package admin

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGatewayWriteTimeoutSettingsPartialUpdate(t *testing.T) {
	const plain = service.SettingKeyDownstreamWriteTimeoutSeconds
	const image = service.SettingKeyImageDownstreamWriteTimeoutSeconds
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{plain: "91", image: "705"})
	ctx := t.Context()
	a, b := h.settingService.GatewayWriteTimeouts(ctx)
	require.Equal(t, 91, a)
	require.Equal(t, 705, b)
	for _, step := range []struct {
		body map[string]any
		a, b int
	}{
		{map[string]any{image: 0}, 91, 0},
		{map[string]any{plain: 3600}, 3600, 0},
		{map[string]any{"min_codex_version": "1.2.3"}, 3600, 0},
	} {
		rec := doUpdateSettings(t, h, step.body, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var result struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
		require.EqualValues(t, step.a, result.Data[plain])
		require.EqualValues(t, step.b, result.Data[image])
		a, b = h.settingService.GatewayWriteTimeouts(ctx)
		require.Equal(t, step.a, a)
		require.Equal(t, step.b, b)
	}
	for _, key := range []string{plain, image} {
		for _, bad := range []any{-1, 3601, 1.5, "120", nil} {
			rec := doUpdateSettings(t, h, map[string]any{key: bad}, nil)
			require.Equal(t, http.StatusBadRequest, rec.Code)
		}
	}
	require.Equal(t, "3600", repo.values[plain])
	require.Equal(t, "0", repo.values[image])
}
