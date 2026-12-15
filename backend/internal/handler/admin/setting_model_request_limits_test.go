package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestModelRequestLimitSettings(t *testing.T) {
	const key = service.SettingKeyModelRequestLimits
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	check := func(rec *httptest.ResponseRecorder, want []service.ModelRequestLimitRule) {
		t.Helper()
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var resp struct {
			Data struct {
				Rules []service.ModelRequestLimitRule `json:"model_request_limits"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		require.Equal(t, want, resp.Data.Rules)
		require.Equal(t, want, h.settingService.GetModelRequestLimits(t.Context()))
	}
	get := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
		h.GetSettings(c)
		return rec
	}
	check(get(), []service.ModelRequestLimitRule{{
		ID: "luna", Enabled: true, Models: []string{"gpt-6-luna", "gpt-5.6-luna"}, WindowSeconds: 60, MaxRequests: 10,
	}})
	custom := []service.ModelRequestLimitRule{{
		ID: "test_1-A", Enabled: false, Models: []string{" TEST-model "}, WindowSeconds: 3600, MaxRequests: 10000,
	}}
	saved := doUpdateSettings(t, h, map[string]any{key: custom}, nil)
	custom[0].Models[0] = "test-model"
	check(saved, custom)
	check(get(), custom)
	other := map[string]any{"min_codex_version": "1.2.3"}
	check(doUpdateSettings(t, h, other, nil), custom)
	require.NotContains(t, repo.lastUpdates, key)
	for _, invalid := range []any{nil, "[]", []map[string]any{{"id": "test", "models": []string{"m"}, "max_requests": 0, "window_seconds": 60}}} {
		rec := doUpdateSettings(t, h, map[string]any{key: invalid}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	check(get(), custom)
	empty := []service.ModelRequestLimitRule{}
	check(doUpdateSettings(t, h, map[string]any{key: empty}, nil), empty)
	check(doUpdateSettings(t, h, other, nil), empty)
	require.Equal(t, "[]", repo.values[key])
	check(get(), empty)
}
