package repository

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

var _ service.VideoReadLimitStore = (*gatewayCache)(nil)

const (
	videoReadLeaseTTL     = time.Minute
	videoReadRedisTimeout = 2 * time.Second
)

// The member's active leases and rolling minute window are admitted atomically
// in one Redis hash slot. Account calls have only the first key. A retried
// command reuses the lease UUID, so it cannot consume another RPM credit.
var acquireVideoRead = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1])*1000 + math.floor(tonumber(t[2])/1000)
local member = ARGV[1]
local ttl = tonumber(ARGV[2])
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now)
if redis.call('ZSCORE', KEYS[1], member) then return 0 end
if redis.call('ZCARD', KEYS[1]) >= tonumber(ARGV[3]) then return 1 end
if KEYS[2] then
  redis.call('ZREMRANGEBYSCORE', KEYS[2], '-inf', now-60000)
  if redis.call('ZCARD', KEYS[2]) >= tonumber(ARGV[4]) then return 2 end
  redis.call('ZADD', KEYS[2], now, member)
  redis.call('PEXPIRE', KEYS[2], 60000)
end
redis.call('ZADD', KEYS[1], now+ttl, member)
redis.call('PEXPIRE', KEYS[1], ttl)
return 0
`)

// Never recreate a released or expired lease if a renewal arrives late.
var renewVideoRead = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1])*1000 + math.floor(tonumber(t[2])/1000)
local expiry = redis.call('ZSCORE', KEYS[1], ARGV[1])
if not expiry or tonumber(expiry) <= now then return 0 end
local ttl = tonumber(ARGV[2])
redis.call('ZADD', KEYS[1], now+ttl, ARGV[1])
redis.call('PEXPIRE', KEYS[1], ttl)
return 1
`)

func (c *gatewayCache) AcquireVideoReadUser(ctx context.Context, userID int64, concurrency, rpm int) (func(), error) {
	prefix := "quya:video:{user:" + strconv.FormatInt(userID, 10) + "}:"
	return c.acquireVideoRead(ctx, []string{prefix + "active", prefix + "rpm"}, concurrency, rpm, service.ErrVideoReadUserBusy)
}

func (c *gatewayCache) AcquireVideoReadAccount(ctx context.Context, accountID int64, concurrency int) (func(), error) {
	key := "quya:video:{oauth:" + strconv.FormatInt(accountID, 10) + "}:active"
	return c.acquireVideoRead(ctx, []string{key}, concurrency, 0, service.ErrVideoReadAccountBusy)
}

func (c *gatewayCache) acquireVideoRead(ctx context.Context, keys []string, concurrency, rpm int, busy error) (func(), error) {
	if c == nil || c.rdb == nil {
		return nil, service.ErrVideoReadLimitsUnavailable
	}
	token := uuid.NewString()
	checkCtx, cancel := context.WithTimeout(ctx, videoReadRedisTimeout)
	defer cancel()
	status, err := acquireVideoRead.Run(checkCtx, c.rdb, keys, token, videoReadLeaseTTL.Milliseconds(), concurrency, rpm).Int()
	if err != nil {
		return nil, service.ErrVideoReadLimitsUnavailable
	}
	switch status {
	case 0:
		return c.holdVideoRead(keys[0], token), nil
	case 1:
		return nil, busy
	case 2:
		return nil, service.ErrVideoReadUserRPM
	default:
		return nil, service.ErrVideoReadLimitsUnavailable
	}
}

// Keep the slot through the bounded billing drain even on client disconnect.
// The handler defers release, and a crashed gateway loses the lease by TTL.
func (c *gatewayCache) holdVideoRead(key, token string) func() {
	ctx, stop := context.WithCancel(context.Background())
	go func() {
		ticker := time.NewTicker(videoReadLeaseTTL / 3)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				op, cancel := context.WithTimeout(ctx, videoReadRedisTimeout)
				renewed, err := renewVideoRead.Run(op, c.rdb, []string{key}, token, videoReadLeaseTTL.Milliseconds()).Int()
				cancel()
				if err == nil && renewed == 0 {
					return
				}
				if err != nil && ctx.Err() == nil {
					logger.LegacyPrintf("repository.video_read", "failed to renew video analysis slot")
				}
			}
		}
	}()
	return sync.OnceFunc(func() {
		stop()
		op, cancel := context.WithTimeout(context.Background(), videoReadRedisTimeout)
		defer cancel()
		if err := c.rdb.ZRem(op, key, token).Err(); err != nil {
			logger.LegacyPrintf("repository.video_read", "failed to release video analysis slot, waiting for lease expiry")
		}
	})
}
