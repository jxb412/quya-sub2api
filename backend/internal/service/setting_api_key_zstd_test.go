package service

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAPIKeyZstdConcurrencyCache(t *testing.T) {
	ctx := t.Context()
	require.Equal(t, 16, (*SettingService)(nil).APIKeyZstdConcurrency(ctx))
	repo := &timeoutTestRepo{values: map[string]string{SettingKeyOpenAIAPIKeyZstdConcurrency: "3"}}
	s := &SettingService{settingRepo: repo}
	s.warmAPIKeyZstdConcurrency()
	require.Equal(t, 3, s.APIKeyZstdConcurrency(ctx))
	require.Equal(t, 1, repo.reads)

	// Refresh in the background on expiry, without delaying a request for a remote write.
	repo.values[SettingKeyOpenAIAPIKeyZstdConcurrency] = "9"
	s.zstdConcurrencyCache.Store(&cachedAPIKeyZstdConcurrency{limit: 3})
	require.Equal(t, 3, s.APIKeyZstdConcurrency(ctx))
	require.Eventually(t, func() bool { return !s.zstdConcurrencyRefreshing.Load() }, time.Second, time.Millisecond)
	require.Equal(t, 9, s.APIKeyZstdConcurrency(ctx))
	require.Equal(t, 2, repo.reads)

	repo.err = errors.New("database unavailable")
	s.zstdConcurrencyCache.Store(&cachedAPIKeyZstdConcurrency{limit: 9})
	require.Equal(t, 9, s.APIKeyZstdConcurrency(ctx))
	require.Eventually(t, func() bool { return !s.zstdConcurrencyRefreshing.Load() }, time.Second, time.Millisecond)
	require.Equal(t, 9, s.APIKeyZstdConcurrency(ctx))
	require.Equal(t, 3, repo.reads)

	// A refresh started before a local save may not publish over the new limit.
	repo.err = nil
	old := s.zstdConcurrencyCache.Load()
	s.publishAPIKeyZstdConcurrency(1)
	s.refreshAPIKeyZstdConcurrency(ctx, old)
	require.Equal(t, 1, s.APIKeyZstdConcurrency(ctx))
}
