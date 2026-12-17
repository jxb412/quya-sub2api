package repository

import (
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func videoReadCache(t *testing.T, server *miniredis.Miniredis) *gatewayCache {
	t.Helper()
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return &gatewayCache{rdb: client}
}

func TestVideoReadLimitsSharedRPMAndUserSlots(t *testing.T) {
	mr := miniredis.RunT(t)
	now := time.Unix(1700000000, 0)
	mr.SetTime(now)
	a, b := videoReadCache(t, mr), videoReadCache(t, mr)
	ctx := t.Context()
	first, err := a.AcquireVideoReadUser(ctx, 100, 1, 2)
	require.NoError(t, err)
	defer first()
	_, err = b.AcquireVideoReadUser(ctx, 100, 1, 2)
	require.ErrorIs(t, err, service.ErrVideoReadUserBusy)
	first()
	mr.SetTime(now.Add(30 * time.Second))
	second, err := b.AcquireVideoReadUser(ctx, 100, 1, 2)
	require.NoError(t, err, "concurrency rejection cannot consume RPM")
	defer second()
	first()
	_, err = a.AcquireVideoReadUser(ctx, 100, 1, 2)
	require.ErrorIs(t, err, service.ErrVideoReadUserBusy)
	second()
	other, err := b.AcquireVideoReadUser(ctx, 101, 1, 2)
	require.NoError(t, err)
	other()
	mr.SetTime(now.Add(time.Minute - time.Millisecond))
	_, err = a.AcquireVideoReadUser(ctx, 100, 1, 2)
	require.ErrorIs(t, err, service.ErrVideoReadUserRPM)
	mr.SetTime(now.Add(time.Minute))
	third, err := a.AcquireVideoReadUser(ctx, 100, 1, 2)
	require.NoError(t, err, "first credit available at exactly 60s")
	third()
	_, err = b.AcquireVideoReadUser(ctx, 100, 1, 2)
	require.ErrorIs(t, err, service.ErrVideoReadUserRPM)
}

func TestVideoReadLimitsConcurrentAccountsAcrossGateways(t *testing.T) {
	mr := miniredis.RunT(t)
	instances := []*gatewayCache{videoReadCache(t, mr), videoReadCache(t, mr), videoReadCache(t, mr)}
	type result struct {
		release func()
		err     error
	}
	const n = 18
	results := make(chan result, n)
	for i := range n {
		go func() {
			release, err := instances[i%len(instances)].AcquireVideoReadAccount(t.Context(), 10, 2)
			results <- result{release, err}
		}()
	}
	var accepted int
	for range n {
		res := <-results
		if res.err != nil {
			require.ErrorIs(t, res.err, service.ErrVideoReadAccountBusy)
			continue
		}
		defer res.release()
		accepted++
	}
	require.Equal(t, 2, accepted)
	release, err := instances[0].AcquireVideoReadAccount(t.Context(), 11, 2)
	require.NoError(t, err)
	release()
}

func TestVideoReadLimitsExpiryAndLateRenewal(t *testing.T) {
	mr := miniredis.RunT(t)
	now := time.Unix(1700000000, 0)
	mr.SetTime(now)
	a, b := videoReadCache(t, mr), videoReadCache(t, mr)
	ctx := t.Context()
	keys := []string{"quya:video:{oauth:23}:active"}
	ttl := videoReadLeaseTTL.Milliseconds()
	const token = "old-worker"
	acquired, err := acquireVideoRead.Run(ctx, a.rdb, keys, token, ttl, 1, 0).Int()
	require.NoError(t, err)
	require.Zero(t, acquired)
	mr.SetTime(now.Add(videoReadLeaseTTL / 2))
	renewed, err := renewVideoRead.Run(ctx, a.rdb, keys, token, ttl).Int()
	require.NoError(t, err)
	require.Equal(t, 1, renewed)
	mr.SetTime(now.Add(videoReadLeaseTTL))
	_, err = b.AcquireVideoReadAccount(ctx, 23, 1)
	require.ErrorIs(t, err, service.ErrVideoReadAccountBusy)
	mr.SetTime(now.Add(videoReadLeaseTTL * 2))
	release, err := b.AcquireVideoReadAccount(ctx, 23, 1)
	require.NoError(t, err)
	defer release()
	renewed, err = renewVideoRead.Run(ctx, a.rdb, keys, token, ttl).Int()
	require.NoError(t, err)
	require.Zero(t, renewed)
	release()
	require.Empty(t, mr.Keys())
}

func TestVideoReadLimitsUnavailable(t *testing.T) {
	cache := videoReadCache(t, miniredis.RunT(t))
	require.NoError(t, cache.rdb.Close())
	release, err := cache.AcquireVideoReadUser(t.Context(), 100, 1, 1)
	require.ErrorIs(t, err, service.ErrVideoReadLimitsUnavailable)
	require.Nil(t, release)
}
