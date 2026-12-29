package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestVideoReadPolicySettings(t *testing.T) {
	const key = service.SettingKeyVideoReadPolicy
	t.Setenv("QUYA_NODE_ID", "gateway-2")
	t.Setenv("QUYA_NODE_IDS", "gateway-1, gateway-1, invalid value,gateway-3")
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
		require.JSONEq(t, `"gateway-2"`, string(resp.Data["video_read_node_id"]))
		require.JSONEq(t, `["gateway-1","gateway-2","gateway-3"]`, string(resp.Data["video_read_node_ids"]))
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

	custom := service.VideoReadPolicy{
		Configured: true, Enabled: true, OAuthConcurrency: 2, UserRPM: 1000, UserConcurrency: 3, APIKeyFallback: true,
		MaxVideos: 1, UserLimitOverrides: []service.VideoReadUserLimit{{UserID: 903, Concurrency: 1, RPM: 1000}},
		AllowedUserIDs: []int64{901, 902}, AllowedNodeIDs: []string{"gateway-1", "gateway-3"},
	}
	check(doUpdateSettings(t, h, map[string]any{key: custom}, nil), custom)
	check(doUpdateSettings(t, h, other, nil), custom)
	require.NotContains(t, repo.lastUpdates, key)
	check(get(), custom)
	fields := map[string]any{"enabled": false, "oauth_concurrency": 2, "user_rpm": 1000, "user_concurrency": 3, "api_key_fallback": true}
	custom.Enabled = false
	check(doUpdateSettings(t, h, map[string]any{key: fields}, nil), custom)
	fields["allowed_user_ids"] = []int64{902, 901, 901}
	check(doUpdateSettings(t, h, map[string]any{key: fields}, nil), custom)
	fields["allowed_node_ids"] = []string{"gateway-3", "gateway-1", "gateway-3"}
	check(doUpdateSettings(t, h, map[string]any{key: fields, "video_read_node_id": "gateway-3", "video_read_node_ids": []string{"gateway-3"}}, nil), custom)
	for _, invalid := range []any{nil, 0, -1, 4, 1.5, "2"} {
		fields["max_videos"] = invalid
		rec := doUpdateSettings(t, h, map[string]any{key: fields}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	delete(fields, "max_videos")
	tooMany := make([]service.VideoReadUserLimit, 1001)
	for i := range tooMany {
		tooMany[i] = service.VideoReadUserLimit{UserID: int64(i + 1), Concurrency: 1, RPM: 1}
	}
	for _, invalid := range []any{
		nil, "none", []any{nil}, tooMany,
		[]service.VideoReadUserLimit{custom.UserLimitOverrides[0], custom.UserLimitOverrides[0]},
		[]service.VideoReadUserLimit{{UserID: 0, Concurrency: 1, RPM: 1}},
		[]service.VideoReadUserLimit{{UserID: 1 << 53, Concurrency: 1, RPM: 1}},
		[]service.VideoReadUserLimit{{UserID: 1, Concurrency: 0, RPM: 1}},
		[]service.VideoReadUserLimit{{UserID: 1, Concurrency: 1, RPM: 1001}},
		[]any{map[string]any{"user_id": 1, "rpm": 3.5, "concurrency": 1}},
	} {
		fields["user_limits"] = invalid
		rec := doUpdateSettings(t, h, map[string]any{key: fields}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	delete(fields, "user_limits")
	for _, invalid := range []any{
		nil, 1, "gateway-1", []any{nil}, []any{1}, []string{""}, []string{"gateway-1 "}, []string{"GATEWAY-1"},
		[]string{"-gateway"}, []string{"gateway/1"}, []string{strings.Repeat("a", 65)}, strings.Split(strings.Repeat("x,", 64)+"x", ","),
	} {
		fields["allowed_node_ids"] = invalid
		rec := doUpdateSettings(t, h, map[string]any{key: fields}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	delete(fields, "allowed_node_ids")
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
	custom.MaxVideos = 2
	custom.UserLimitOverrides = []service.VideoReadUserLimit{}
	delete(fields, "allowed_user_ids")
	fields["max_videos"] = 2
	fields["user_limits"] = []any{}
	check(doUpdateSettings(t, h, map[string]any{key: fields}, nil), custom)
	defaults.Configured = true
	check(doUpdateSettings(t, h, map[string]any{key: defaults}, nil), defaults)
	check(get(), defaults)
}
