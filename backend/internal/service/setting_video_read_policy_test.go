package service

import (
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestVideoReadPolicySnapshot(t *testing.T) {
	ctx := t.Context()
	repo := &timeoutTestRepo{values: map[string]string{}}
	cfg := &config.Config{}
	cfg.Gateway.CodexVideoReadBridgeEnabled = true
	s := &SettingService{cfg: cfg, settingRepo: repo}
	inherited := s.GetVideoReadPolicy(ctx)
	require.False(t, inherited.Configured)
	require.True(t, inherited.Enabled)
	repo.values[SettingKeyVideoReadPolicy] = `{"enabled":false,"oauth_concurrency":3,"user_rpm":12,"user_concurrency":2,"api_key_fallback":false}`
	require.Equal(t, inherited, s.GetVideoReadPolicy(ctx))
	require.Equal(t, 1, repo.reads)
	s.videoReadPolicyCache.expires = time.Now()
	explicit := s.GetVideoReadPolicy(ctx)
	require.True(t, explicit.Configured)
	require.False(t, explicit.Enabled)
	require.Equal(t, 12, explicit.UserRPM)
	require.Equal(t, 3, explicit.MaxVideos, "old policies inherit the default")
	require.Equal(t, []VideoReadUserLimit{}, explicit.UserLimitOverrides)
	require.Equal(t, 3, (VideoReadPolicy{}).VideoLimit())

	repo.err = errors.New("database unavailable")
	s.videoReadPolicyCache.expires = time.Now()
	require.Equal(t, explicit, s.GetVideoReadPolicy(ctx))
	off := DefaultVideoReadPolicy()
	off.Configured = true
	cold := &SettingService{cfg: cfg, settingRepo: repo}
	require.Equal(t, off, cold.GetVideoReadPolicy(ctx))
	repo.err = nil
	repo.values[SettingKeyVideoReadPolicy] = `{"enabled":true}`
	cold.videoReadPolicyCache.expires = time.Now()
	require.Equal(t, off, cold.GetVideoReadPolicy(ctx))
}

func TestVideoReadPolicyUserLimits(t *testing.T) {
	repo := &timeoutTestRepo{values: map[string]string{
		SettingKeyVideoReadPolicy: `{"enabled":false,"oauth_concurrency":3,"user_rpm":12,"user_concurrency":2,"api_key_fallback":false,
		"max_videos":2,"allowed_user_ids":[42],"user_limits":[{"user_id":99,"rpm":30,"concurrency":4},{"user_id":17,"rpm":1,"concurrency":1}]}`,
	}}
	s := &SettingService{settingRepo: repo}
	p := s.GetVideoReadPolicy(t.Context())
	require.Equal(t, 2, p.VideoLimit())
	require.False(t, p.Enabled)
	require.Equal(t, []int64{42}, p.AllowedUserIDs)
	for _, tc := range []struct {
		userID           int64
		concurrency, rpm int
	}{{99, 4, 30}, {17, 1, 1}, {42, 2, 12}, {101, 2, 12}} {
		concurrency, rpm := p.UserLimits(tc.userID)
		require.Equal(t, tc.concurrency, concurrency)
		require.Equal(t, tc.rpm, rpm)
	}
}

func TestVideoReadPolicyLocalNode(t *testing.T) {
	t.Setenv("QUYA_NODE_IDS", "node-a,node-b")
	ctx := t.Context()
	repo := &timeoutTestRepo{values: map[string]string{
		SettingKeyVideoReadPolicy: `{"enabled":true,"oauth_concurrency":1,"user_rpm":1,"user_concurrency":1,"api_key_fallback":true,"allowed_node_ids":["node-a","node-b"]}`,
	}}
	store := &SettingService{settingRepo: repo}
	s := &OpenAIGatewayService{settingService: store}
	acc := newOAuthVideoAccount(17, map[string]any{CodexVideoReadBridgeExtraKey: true})
	for _, id := range []string{"", "BAD NODE", "node-c"} {
		t.Setenv("QUYA_NODE_ID", id)
		p := s.VideoReadPolicy(ctx)
		require.False(t, p.Enabled)
		require.False(t, p.APIKeyFallback)
		require.True(t, store.GetVideoReadPolicy(ctx).Enabled, "the shared policy must not be overwritten by a local decision")
		require.False(t, s.IsCodexVideoReadBridgeEnabled(ctx, acc, nil))
		require.Equal(t, "video_read_bridge_disabled", openAIVideoReadAccountBridgeVetoReason(ctx, s, nil, acc))
	}
	for _, id := range []string{"node-a", "node-b"} {
		t.Setenv("QUYA_NODE_ID", id)
		p := s.VideoReadPolicy(ctx)
		require.True(t, p.Enabled)
		require.True(t, p.APIKeyFallback)
		require.True(t, s.IsCodexVideoReadBridgeEnabled(ctx, acc, nil))
	}
	require.Equal(t, 1, repo.reads)
}
