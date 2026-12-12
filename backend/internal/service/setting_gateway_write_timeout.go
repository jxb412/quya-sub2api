package service

import (
	"context"
	"strconv"
	"time"
)

const gatewayWriteTimeoutCacheTTL = 5 * time.Second

type cachedGatewayWriteTimeouts struct {
	normal, image int
	expires       time.Time
}

func validGatewayWriteTimeout(n int) bool { return n >= 0 && n <= 3600 }

func (s *SettingService) parseGatewayWriteTimeouts(values map[string]string) (normal, image int) {
	normal, image = 120, 600
	if s != nil && s.cfg != nil {
		normal = s.cfg.Gateway.DownstreamWriteTimeoutSeconds
	}
	read := func(key string, fallback int) int {
		v, err := strconv.Atoi(values[key])
		if err != nil || !validGatewayWriteTimeout(v) {
			return fallback
		}
		return v
	}
	return read(SettingKeyDownstreamWriteTimeoutSeconds, normal), read(SettingKeyImageDownstreamWriteTimeoutSeconds, image)
}

// GatewayWriteTimeouts returns one snapshot per request. A database outage
// keeps the last known pair; without a snapshot the startup defaults apply.
func (s *SettingService) GatewayWriteTimeouts(ctx context.Context) (normal, image int) {
	if s == nil || s.settingRepo == nil {
		return s.parseGatewayWriteTimeouts(nil)
	}
	if c := s.gatewayWriteTimeoutCache.Load(); c != nil && time.Now().Before(c.expires) {
		return c.normal, c.image
	}
	s.gatewayWriteTimeoutMu.Lock()
	defer s.gatewayWriteTimeoutMu.Unlock()
	c := s.gatewayWriteTimeoutCache.Load()
	if c != nil && time.Now().Before(c.expires) {
		return c.normal, c.image
	}
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	values, err := s.settingRepo.GetMultiple(dbCtx, []string{SettingKeyDownstreamWriteTimeoutSeconds, SettingKeyImageDownstreamWriteTimeoutSeconds})
	ttl := gatewayWriteTimeoutCacheTTL
	if err != nil {
		ttl = time.Second
		if c != nil {
			normal, image = c.normal, c.image
		} else {
			normal, image = s.parseGatewayWriteTimeouts(nil)
		}
	} else {
		normal, image = s.parseGatewayWriteTimeouts(values)
	}
	s.gatewayWriteTimeoutCache.Store(&cachedGatewayWriteTimeouts{normal: normal, image: image, expires: time.Now().Add(ttl)})
	return normal, image
}

func (s *SettingService) invalidateGatewayWriteTimeouts() {
	// Serialize with an in-flight read so stale data cannot repopulate the cache.
	s.gatewayWriteTimeoutMu.Lock()
	defer s.gatewayWriteTimeoutMu.Unlock()
	if c := s.gatewayWriteTimeoutCache.Load(); c != nil {
		s.gatewayWriteTimeoutCache.Store(&cachedGatewayWriteTimeouts{normal: c.normal, image: c.image})
	}
}
