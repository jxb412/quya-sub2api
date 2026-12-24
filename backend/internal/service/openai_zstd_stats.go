package service

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"sort"
	"sync"
	"time"
)

// Only opted-in, eligible HTTP requests enter the denominator. Fallbacks are
// separate dispatch events and never increment Requests a second time.
type ZstdCounters struct {
	Requests        int64 `json:"requests"`
	Compressed      int64 `json:"compressed"`
	Busy            int64 `json:"busy"`
	TooLarge        int64 `json:"too_large"`
	Other           int64 `json:"other"`
	Fallbacks       int64 `json:"fallbacks"`
	OriginalBytes   int64 `json:"original_bytes"`
	CompressedBytes int64 `json:"compressed_bytes"`
	DurationNS      int64 `json:"duration_ns"`
}

func (c ZstdCounters) plus(d ZstdCounters) ZstdCounters {
	c.Requests += d.Requests
	c.Compressed += d.Compressed
	c.Busy += d.Busy
	c.TooLarge += d.TooLarge
	c.Other += d.Other
	c.Fallbacks += d.Fallbacks
	c.OriginalBytes += d.OriginalBytes
	c.CompressedBytes += d.CompressedBytes
	c.DurationNS += d.DurationNS
	return c
}

// Each key is a UTC epoch minute. Values are cumulative by upstream account ID
// for this process only. Republishing a snapshot must not add it twice.
type ZstdMinute map[int64]ZstdCounters
type ZstdStatsStore interface {
	Publish(ctx context.Context, snapshots map[int64]ZstdMinute) error
	Read(ctx context.Context, firstMinute, lastMinute int64) ([]ZstdMinute, error)
}

const zstdStatsMinutes = 60

type ZstdStatsCollector struct {
	mu      sync.Mutex
	minutes map[int64]ZstdMinute
	store   ZstdStatsStore
	stop    chan struct{}
	done    chan struct{}
	once    sync.Once
	stopErr error
}

func newZstdStatsCollector() *ZstdStatsCollector {
	return &ZstdStatsCollector{minutes: make(map[int64]ZstdMinute)}
}

func (s *SettingService) recordZstd(accountID int64, delta ZstdCounters) {
	if s == nil || s.zstdStats == nil {
		return
	}
	c := s.zstdStats
	c.mu.Lock()
	defer c.mu.Unlock()
	minute := time.Now().Unix() / 60
	if c.minutes[minute] == nil {
		c.minutes[minute] = make(ZstdMinute)
	}
	bucket := c.minutes[minute]
	bucket[accountID] = bucket[accountID].plus(delta)
}

// Keep the current minute cumulative until a later tick has published its
// final value. No network calls or JSON serialization under the request lock.
func (c *ZstdStatsCollector) flush(now time.Time) error {
	current := now.Unix() / 60
	c.mu.Lock()
	batch := make(map[int64]ZstdMinute, len(c.minutes))
	for minute, bucket := range c.minutes {
		if minute <= current-zstdStatsMinutes || minute > current+1 {
			delete(c.minutes, minute)
			continue
		}
		batch[minute] = maps.Clone(bucket)
	}
	c.mu.Unlock()
	if len(batch) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := c.store.Publish(ctx, batch); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for minute, bucket := range batch {
		if minute < current && maps.Equal(c.minutes[minute], bucket) {
			delete(c.minutes, minute)
		}
	}
	return nil
}

func (c *ZstdStatsCollector) start(store ZstdStatsStore) {
	if store == nil {
		return
	}
	c.store = store
	c.stop = make(chan struct{})
	c.done = make(chan struct{})
	go func() {
		defer close(c.done)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		failed := false
		for {
			select {
			case <-c.stop:
				c.stopErr = c.flush(time.Now())
				return
			case <-ticker.C:
				err := c.flush(time.Now())
				if err != nil && !failed {
					slog.Warn("Zstd statistics unavailable; retrying in background")
				}
				failed = err != nil
			}
		}
	}()
}

func (s *SettingService) StopZstdStats() error {
	if s == nil || s.zstdStats == nil || s.zstdStats.stop == nil {
		return nil
	}
	c := s.zstdStats
	c.once.Do(func() { close(c.stop) })
	<-c.done
	return c.stopErr
}

type ZstdAccountStats struct {
	AccountID int64 `json:"account_id"`
	ZstdCounters
	AvgMS float64 `json:"avg_ms"`
}

type ZstdStats struct {
	WindowStart int64              `json:"window_start"`
	WindowEnd   int64              `json:"window_end"`
	Total       ZstdAccountStats   `json:"total"`
	Accounts    []ZstdAccountStats `json:"accounts"`
}

func zstdAccountStats(id int64, c ZstdCounters) ZstdAccountStats {
	r := ZstdAccountStats{AccountID: id, ZstdCounters: c}
	if c.Compressed > 0 {
		r.AvgMS = float64(c.DurationNS) / float64(c.Compressed) / float64(time.Millisecond)
	}
	return r
}

func (s *SettingService) APIKeyZstdStats(ctx context.Context) (*ZstdStats, error) {
	if s == nil || s.zstdStats == nil || s.zstdStats.store == nil {
		return nil, errors.New("zstd statistics unavailable")
	}
	now := time.Now().Unix()
	last := now / 60
	first := last - zstdStatsMinutes + 1
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	batch, err := s.zstdStats.store.Read(ctx, first, last)
	if err != nil {
		return nil, err
	}
	byAccount := make(ZstdMinute)
	for _, bucket := range batch {
		for id, c := range bucket {
			byAccount[id] = byAccount[id].plus(c)
		}
	}
	result := &ZstdStats{WindowStart: first * 60, WindowEnd: now, Accounts: make([]ZstdAccountStats, 0, len(byAccount))}
	var total ZstdCounters
	for id, c := range byAccount {
		total = total.plus(c)
		result.Accounts = append(result.Accounts, zstdAccountStats(id, c))
	}
	result.Total = zstdAccountStats(0, total)
	sort.Slice(result.Accounts, func(i, j int) bool {
		a, b := result.Accounts[i], result.Accounts[j]
		if a.Requests == b.Requests {
			return a.AccountID < b.AccountID
		}
		return a.Requests > b.Requests
	})
	return result, nil
}
