package repository

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type zstdStatsStore struct {
	rdb    *redis.Client
	writer string
}

func NewZstdStatsStore(rdb *redis.Client) service.ZstdStatsStore {
	return &zstdStatsStore{rdb: rdb, writer: uuid.NewString()}
}

func zstdMinuteKey(minute int64) string {
	return "quya:zstd:v1:" + strconv.FormatInt(minute, 10)
}

// One field per process, not host: restarts must not overwrite another
// process's count for the same minute. Retrying a timed-out write is safe.
func (s *zstdStatsStore) Publish(ctx context.Context, batch map[int64]service.ZstdMinute) error {
	_, err := s.rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
		for minute, counters := range batch {
			data, err := json.Marshal(counters)
			if err != nil {
				return err
			}
			key := zstdMinuteKey(minute)
			p.HSet(ctx, key, s.writer, data)
			p.Expire(ctx, key, 65*time.Minute)
		}
		return nil
	})
	return err
}

func (s *zstdStatsStore) Read(ctx context.Context, first, last int64) ([]service.ZstdMinute, error) {
	var cmds []*redis.StringSliceCmd
	_, err := s.rdb.Pipelined(ctx, func(p redis.Pipeliner) error {
		for m := first; m <= last; m++ {
			cmds = append(cmds, p.HVals(ctx, zstdMinuteKey(m)))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var result []service.ZstdMinute
	for _, cmd := range cmds {
		for _, raw := range cmd.Val() {
			var counts service.ZstdMinute
			if err := json.Unmarshal([]byte(raw), &counts); err != nil {
				return nil, err
			}
			result = append(result, counts)
		}
	}
	return result, nil
}
