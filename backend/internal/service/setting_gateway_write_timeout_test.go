package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type timeoutTestRepo struct {
	SettingRepository
	values map[string]string
	reads  int
	err    error
}

func (r *timeoutTestRepo) GetMultiple(_ context.Context, _ []string) (map[string]string, error) {
	r.reads++
	return r.values, r.err
}

func TestGatewayWriteTimeoutSettingsSnapshot(t *testing.T) {
	repo := &timeoutTestRepo{values: map[string]string{}}
	s := &SettingService{settingRepo: repo, cfg: &config.Config{Gateway: config.GatewayConfig{DownstreamWriteTimeoutSeconds: 84}}}
	check := func(n, i int) {
		t.Helper()
		a, b := s.GatewayWriteTimeouts(t.Context())
		require.Equal(t, n, a)
		require.Equal(t, i, b)
	}
	check(84, 600)
	check(84, 600)
	require.Equal(t, 1, repo.reads)
	repo.values[SettingKeyDownstreamWriteTimeoutSeconds] = "bad"
	repo.values[SettingKeyImageDownstreamWriteTimeoutSeconds] = "0"
	s.invalidateGatewayWriteTimeouts()
	check(84, 0)
	repo.values[SettingKeyDownstreamWriteTimeoutSeconds] = "300"
	repo.err = errors.New("database unavailable")
	s.invalidateGatewayWriteTimeouts()
	check(84, 0)
	check(84, 0)
	require.Equal(t, 3, repo.reads)
	repo.err = nil
	s.invalidateGatewayWriteTimeouts()
	check(300, 0)
}
