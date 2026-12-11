package repository

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

var _ service.QuyaProxyPoolBinder = (*gatewayCache)(nil)
var _ service.QuyaProxyResponseStore = (*gatewayCache)(nil)

const quyaProxyPoolBindingTTL = 30 * 24 * time.Hour

// ARGV holds the sliding expiry, the random candidate index (0 for round
// robin), and the fingerprints of the current ordered pool. Resolve an
// existing fingerprint before allocating or advancing the shared cursor.
var quyaProxyPoolBindScript = redis.NewScript(`
local current = redis.call('GET', KEYS[1])
if current then
  for i = 3, #ARGV do
    if ARGV[i] == current then
      redis.call('EXPIRE', KEYS[1], ARGV[1])
      return i - 2
    end
  end
end
local index = tonumber(ARGV[2])
if index == 0 then
  local cursor = tonumber(redis.call('GET', KEYS[2]) or '0')
  index = (cursor % (#ARGV - 2)) + 1
  redis.call('SET', KEYS[2], index, 'EX', ARGV[1])
end
redis.call('SET', KEYS[1], ARGV[index + 2], 'EX', ARGV[1])
return index
`)

func proxyCacheDigest(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

// A single record allows an atomic first-writer-wins check across processes.
// The tenant/account namespace is in the value so a known foreign parent
// (including a response owned by another upstream account) yields an error
// instead of looking indistinguishable from expired or pre-feature history.
func quyaProxyResponseCoordinates(accountID, apiKeyID int64, responseID string) (key, owner string, err error) {
	if accountID <= 0 || apiKeyID <= 0 || responseID == "" {
		return "", "", errors.New("invalid proxy response binding")
	}
	return "quya:proxy-response:" + proxyCacheDigest(responseID),
		proxyCacheDigest(strconv.FormatInt(accountID, 10) + ":" + strconv.FormatInt(apiKeyID, 10)), nil
}

const quyaProxyResponseConflict = "conflicting proxy response binding"

var quyaProxyResponseBindScript = redis.NewScript(`
local old = redis.call('GET', KEYS[1])
if old and old ~= ARGV[1] then return 0 end
redis.call('SET', KEYS[1], ARGV[1], 'EX', ARGV[2])
return 1
`)

func (c *gatewayCache) SetQuyaProxyResponseIdentity(ctx context.Context, accountID, apiKeyID int64, responseID, identity string) error {
	key, owner, err := quyaProxyResponseCoordinates(accountID, apiKeyID, responseID)
	if err != nil {
		return err
	}
	if _, err := hex.DecodeString(identity); err != nil || len(identity) != sha256.Size*2 {
		return errors.New("invalid proxy response identity")
	}
	if c == nil || c.rdb == nil {
		return errors.New("proxy response cache unavailable")
	}
	set, err := quyaProxyResponseBindScript.Run(ctx, c.rdb, []string{key}, owner+":"+identity, int64(quyaProxyPoolBindingTTL/time.Second)).Int()
	if err != nil {
		return errors.New("proxy response cache unavailable")
	}
	if set != 1 {
		return errors.New(quyaProxyResponseConflict)
	}
	return nil
}

func (c *gatewayCache) GetQuyaProxyResponseIdentity(ctx context.Context, accountID, apiKeyID int64, responseID string) (string, error) {
	key, owner, err := quyaProxyResponseCoordinates(accountID, apiKeyID, responseID)
	if err != nil {
		return "", err
	}
	if c == nil || c.rdb == nil {
		return "", errors.New("proxy response cache unavailable")
	}
	stored, err := c.rdb.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	if err != nil {
		return "", errors.New("proxy response cache unavailable")
	}
	namespace, identity, ok := strings.Cut(stored, ":")
	if !ok || namespace != owner || len(identity) != sha256.Size*2 {
		return "", errors.New(quyaProxyResponseConflict)
	}
	if _, err := hex.DecodeString(identity); err != nil {
		return "", errors.New(quyaProxyResponseConflict)
	}
	return identity, nil
}

func (c *gatewayCache) BindQuyaProxy(ctx context.Context, accountID int64, scope, selection, identity string, urls []string) (string, error) {
	if c == nil || c.rdb == nil {
		return "", errors.New("proxy pool cache unavailable")
	}
	if accountID <= 0 || identity == "" || len(urls) == 0 || len(urls) > service.QuyaProxyPoolMaxURLs ||
		(scope != service.QuyaProxyPoolScopeDevice && scope != service.QuyaProxyPoolScopeConversation) {
		return "", errors.New("invalid proxy pool binding")
	}
	candidate := int64(0)
	switch selection {
	case service.QuyaProxyPoolSelectionRandom:
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(urls))))
		if err != nil {
			return "", errors.New("could not select a random proxy")
		}
		candidate = n.Int64() + 1
	case service.QuyaProxyPoolSelectionRoundRobin:
	default:
		return "", errors.New("invalid proxy pool selection mode")
	}
	// Both keys share the same Redis Cluster hash slot. URLs may include
	// credentials: send only fingerprints to Redis, even in Lua arguments.
	prefix := "quya:proxy-pool:{" + strconv.FormatInt(accountID, 10) + "}:" + scope + ":"
	keys := []string{prefix + "binding:" + proxyCacheDigest(identity), prefix + "cursor"}
	args := make([]any, 0, 2+len(urls))
	args = append(args, int64(quyaProxyPoolBindingTTL/time.Second), candidate)
	for _, proxyURL := range urls {
		if proxyURL == "" {
			return "", errors.New("empty proxy pool entry")
		}
		args = append(args, proxyCacheDigest(proxyURL))
	}
	index, err := quyaProxyPoolBindScript.Run(ctx, c.rdb, keys, args...).Int()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("proxy pool cache unavailable")
	}
	if index < 1 || index > len(urls) {
		return "", errors.New("invalid proxy pool cache response")
	}
	return urls[index-1], nil
}
