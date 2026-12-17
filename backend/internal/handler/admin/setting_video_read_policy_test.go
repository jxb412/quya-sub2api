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

func TestVideoReadPolicySettings(t *testing.T) {
	const key = service.SettingKeyVideoReadPolicy
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	get := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
		h.GetSettings(c)
		return rec
	}
	check := func(rec *httptest.ResponseRecorder, want service.VideoReadPolicy) {
		t.Helper()
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var resp struct {
			Data map[string]json.RawMessage `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		body, err := json.Marshal(want)
		require.NoError(t, err)
		require.JSONEq(t, string(body), string(resp.Data[key]))
		require.Equal(t, want, h.settingService.GetVideoReadPolicy(t.Context()))
	}
	defaults := service.DefaultVideoReadPolicy()
	other := map[string]any{"min_codex_version": "1.2.3"}
	check(get(), defaults)
	check(doUpdateSettings(t, h, other, nil), defaults)
	require.NotContains(t, repo.values, key)

	custom := service.VideoReadPolicy{Configured: true, Enabled: true, OAuthConcurrency: 2, UserRPM: 1000, UserConcurrency: 3, APIKeyFallback: true, AllowedUserIDs: []int64{901, 902}}
	check(doUpdateSettings(t, h, map[string]any{key: custom}, nil), custom)
	check(doUpdateSettings(t, h, other, nil), custom)
	require.NotContains(t, repo.lastUpdates, key)
	check(get(), custom)
	fields := map[string]any{"enabled": false, "oauth_concurrency": 2, "user_rpm": 1000, "user_concurrency": 3, "api_key_fallback": true}
	custom.Enabled = false
	check(doUpdateSettings(t, h, map[string]any{key: fields}, nil), custom)
	fields["allowed_user_ids"] = []int64{902, 901, 901}
	check(doUpdateSettings(t, h, map[string]any{key: fields}, nil), custom)
	for _, invalid := range []any{nil, []int64{0}, []int64{-1}, []int64{1 << 53}, []any{"901"}, []float64{1.25}} {
		fields["allowed_user_ids"] = invalid
		rec := doUpdateSettings(t, h, map[string]any{key: fields}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	for _, invalid := range []any{
		nil, true, map[string]any{"enabled": false},
		map[string]any{"enabled": true, "api_key_fallback": nil, "oauth_concurrency": 1, "user_rpm": 2, "user_concurrency": 3},
		map[string]any{"enabled": true, "api_key_fallback": false, "oauth_concurrency": 1.5, "user_rpm": 2, "user_concurrency": 3},
		service.VideoReadPolicy{OAuthConcurrency: 0, UserRPM: 1, UserConcurrency: 1},
		service.VideoReadPolicy{OAuthConcurrency: 1, UserRPM: 1001, UserConcurrency: 1},
		service.VideoReadPolicy{OAuthConcurrency: 1, UserRPM: 1, UserConcurrency: -1},
	} {
		rec := doUpdateSettings(t, h, map[string]any{key: invalid}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	check(get(), custom)
	defaults.Configured = true
	check(doUpdateSettings(t, h, map[string]any{key: defaults}, nil), defaults)
	check(get(), defaults)
}
