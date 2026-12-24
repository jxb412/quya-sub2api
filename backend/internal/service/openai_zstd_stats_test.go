package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type zstdStatsStoreStub struct {
	buckets []ZstdMinute
	first   int64
	last    int64
	write   func(map[int64]ZstdMinute) error
}

func (s *zstdStatsStoreStub) Publish(_ context.Context, batch map[int64]ZstdMinute) error {
	return s.write(batch)
}

func TestZstdStatsFlushRetriesWithoutDroppingConcurrentWrites(t *testing.T) {
	c := newZstdStatsCollector()
	store := &zstdStatsStoreStub{}
	c.store = store
	s := &SettingService{zstdStats: c}
	now := time.Now()
	minute := now.Unix() / 60
	c.minutes[minute-60] = ZstdMinute{12: {Requests: 99}}
	c.minutes[minute-1] = ZstdMinute{12: {Requests: 2, TooLarge: 2}}
	s.recordZstd(12, ZstdCounters{Requests: 1, Busy: 1})
	store.write = func(batch map[int64]ZstdMinute) error {
		require.NotContains(t, batch, minute-60)
		s.recordZstd(12, ZstdCounters{Requests: 1, Busy: 1})
		return context.DeadlineExceeded
	}
	require.ErrorIs(t, c.flush(now), context.DeadlineExceeded)
	store.write = func(batch map[int64]ZstdMinute) error {
		var all ZstdCounters
		for _, b := range batch {
			all = all.plus(b[12])
		}
		require.Equal(t, ZstdCounters{Requests: 4, Busy: 2, TooLarge: 2}, all)
		return nil
	}
	require.NoError(t, c.flush(now.Add(2*time.Minute)))
	require.Empty(t, c.minutes)
}
func (s *zstdStatsStoreStub) Read(_ context.Context, first, last int64) ([]ZstdMinute, error) {
	s.first, s.last = first, last
	return s.buckets, nil
}

func TestZstdStatsAggregation(t *testing.T) {
	now := time.Now().Unix()
	store := &zstdStatsStoreStub{buckets: []ZstdMinute{
		{101: {Requests: 2, Compressed: 1, OriginalBytes: 500, CompressedBytes: 250, DurationNS: int64(3 * time.Millisecond)}},
		{101: {Requests: 1, Busy: 1}, 202: {Requests: 4, Compressed: 3, OriginalBytes: 1_200, CompressedBytes: 600, DurationNS: int64(15 * time.Millisecond), Fallbacks: 1}},
	}}
	s := &SettingService{zstdStats: &ZstdStatsCollector{store: store}}
	stats, err := s.APIKeyZstdStats(t.Context())
	require.NoError(t, err)
	require.Equal(t, stats.WindowStart/60, store.first)
	require.Equal(t, stats.WindowEnd/60, store.last)
	require.EqualValues(t, 60, store.last-store.first+1)
	require.WithinDuration(t, time.Unix(stats.WindowEnd, 0), time.Unix(now, 0), 2*time.Second)
	require.Equal(t, int64(7), stats.Total.Requests)
	require.Equal(t, int64(4), stats.Total.Compressed)
	require.Equal(t, int64(1), stats.Total.Busy)
	require.Equal(t, int64(1), stats.Total.Fallbacks)
	require.Equal(t, int64(1_700), stats.Total.OriginalBytes)
	require.Equal(t, int64(850), stats.Total.CompressedBytes)
	require.InDelta(t, 4.5, stats.Total.AvgMS, 0.0001)
	require.Len(t, stats.Accounts, 2)
	require.Equal(t, int64(202), stats.Accounts[0].AccountID)
	require.Equal(t, int64(4), stats.Accounts[0].Requests)
	require.Equal(t, int64(3), stats.Accounts[0].Compressed)
	require.InDelta(t, 5, stats.Accounts[0].AvgMS, 0.0001)
	require.Equal(t, int64(101), stats.Accounts[1].AccountID)
	require.Equal(t, int64(3), stats.Accounts[1].Requests)
	require.Equal(t, int64(1), stats.Accounts[1].Compressed)
}
