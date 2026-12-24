package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAPIKeyZstdConcurrencySettings(t *testing.T) {
	const key = service.SettingKeyOpenAIAPIKeyZstdConcurrency
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	get := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
		h.GetSettings(c)
		return rec
	}
	check := func(rec *httptest.ResponseRecorder, want int) {
		t.Helper()
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var resp struct {
			Data struct {
				Limit int `json:"openai_api_key_zstd_concurrency"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		require.Equal(t, want, resp.Data.Limit)
	}
	check(get(), 16)
	for _, limit := range []int{1, 32, 7} {
		check(doUpdateSettings(t, h, map[string]any{key: limit}, nil), limit)
		require.Equal(t, strconv.Itoa(limit), repo.values[key])
		require.Equal(t, limit, h.settingService.APIKeyZstdConcurrency(t.Context()))
		check(get(), limit)
	}
	check(doUpdateSettings(t, h, map[string]any{"min_codex_version": "1.2.3"}, nil), 7)
	require.NotContains(t, repo.lastUpdates, key)
	for _, invalid := range []any{nil, -1, 0, 33, 2.5, "10"} {
		rec := doUpdateSettings(t, h, map[string]any{key: invalid}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	check(get(), 7)
	require.Equal(t, 7, h.settingService.APIKeyZstdConcurrency(t.Context()))
	before := &service.SystemSettings{OpenAIAPIKeyZstdConcurrency: 16}
	after := &service.SystemSettings{OpenAIAPIKeyZstdConcurrency: 7}
	require.Contains(t, diffSettings(before, after, nil, nil, UpdateSettingsRequest{OpenAIAPIKeyZstdConcurrency: 7}), key)
	require.NotContains(t, diffSettings(before, &service.SystemSettings{}, nil, nil, UpdateSettingsRequest{}), key)
}
