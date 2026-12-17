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
