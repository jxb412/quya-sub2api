package repository

import (
	"context"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// Redis time is shared by all gateways. Check every matching rule before
// inserting into any of them. A denied request never extends the window.
// The UUID also makes retries of the same Redis command idempotent.
var modelRequestWindow = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1])*1000 + math.floor(tonumber(t[2])/1000)
local wait = 0
for i,key in ipairs(KEYS) do
  local window = tonumber(ARGV[2*i])*1000
  local cap = tonumber(ARGV[2*i+1])
  redis.call('ZREMRANGEBYSCORE', key, '-inf', now-window)
  local count = redis.call('ZCARD', key)
  if count >= cap and not redis.call('ZSCORE', key, ARGV[1]) then
    local first = redis.call('ZRANGE', key, count-cap, count-cap, 'WITHSCORES')
    wait = math.max(wait, tonumber(first[2])+window-now)
  end
end
if wait > 0 then return math.ceil(wait/1000) end
for i,key in ipairs(KEYS) do
  if redis.call('ZADD', key, 'NX', now, ARGV[1]) == 1 then
    redis.call('EXPIRE', key, tonumber(ARGV[2*i]))
  end
end
return 0
`)

type modelRequestCounter struct{ rdb *redis.Client }

func NewModelRequestCounter(rdb *redis.Client) service.ModelRequestCounter {
	return &modelRequestCounter{rdb: rdb}
}

func (c *modelRequestCounter) Admit(ctx context.Context, userID int64, rules []service.ModelRequestLimitRule) (int, error) {
	keys := make([]string, 0, len(rules))
	args := make([]any, 1, 1+2*len(rules))
	args[0] = uuid.NewString()
	// Keys for a member belong to one cluster slot regardless of group, key or route.
	prefix := "quya:model-rpm:{" + strconv.FormatInt(userID, 10) + "}:"
	for _, rule := range rules {
		keys = append(keys, prefix+rule.ID)
		args = append(args, rule.WindowSeconds, rule.MaxRequests)
	}
	return modelRequestWindow.Run(ctx, c.rdb, keys, args...).Int()
}
