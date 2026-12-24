package repository

import (
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestZstdStatsStoreAggregatesProcessSnapshots(t *testing.T) {
	server := miniredis.RunT(t)
	ctx := t.Context()
	firstClient := redis.NewClient(&redis.Options{Addr: server.Addr()})
	secondClient := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() {
		require.NoError(t, firstClient.Close())
		require.NoError(t, secondClient.Close())
	})
	first := NewZstdStatsStore(firstClient)
	second := NewZstdStatsStore(secondClient)
	minute := time.Now().Unix() / 60

	require.NoError(t, first.Publish(ctx, map[int64]service.ZstdMinute{
		minute: {101: {Requests: 5, Compressed: 4, OriginalBytes: 800, CompressedBytes: 200, DurationNS: int64(4 * time.Millisecond)}},
	}))
	require.NoError(t, second.Publish(ctx, map[int64]service.ZstdMinute{
		minute: {202: {Requests: 3, Busy: 2, Fallbacks: 1}},
	}))
	// A newer cumulative snapshot replaces the old one without double counting.
	require.NoError(t, first.Publish(ctx, map[int64]service.ZstdMinute{
		minute: {101: {Requests: 7, Compressed: 5, OriginalBytes: 1_000, CompressedBytes: 250, DurationNS: int64(5 * time.Millisecond)}},
	}))
	buckets, err := first.Read(ctx, minute, minute)
	require.NoError(t, err)
	require.Len(t, buckets, 2)
	accounts := make(service.ZstdMinute)
	for _, bucket := range buckets {
		for id, counters := range bucket {
			current := accounts[id]
			current.Requests += counters.Requests
			current.Compressed += counters.Compressed
			current.Busy += counters.Busy
			current.Fallbacks += counters.Fallbacks
			accounts[id] = current
		}
	}
	require.Equal(t, int64(7), accounts[101].Requests)
	require.Equal(t, int64(5), accounts[101].Compressed)
	require.Equal(t, int64(3), accounts[202].Requests)
	require.Equal(t, int64(2), accounts[202].Busy)
	require.Equal(t, int64(1), accounts[202].Fallbacks)
	server.FastForward(66 * time.Minute)
	expired, err := first.Read(ctx, minute, minute)
	require.NoError(t, err)
	require.Empty(t, expired)
}
