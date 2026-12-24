package service

import (
	"context"
	"strconv"
	"time"
)

const (
	DefaultAPIKeyZstdConcurrency = 16
	apiKeyZstdConcurrencyTTL     = 5 * time.Second
)

func ValidAPIKeyZstdConcurrency(n int) bool { return n >= 1 && n <= 32 }

func parseAPIKeyZstdConcurrency(settings map[string]string) int {
	n, err := strconv.Atoi(settings[SettingKeyOpenAIAPIKeyZstdConcurrency])
	if err != nil || !ValidAPIKeyZstdConcurrency(n) {
		return DefaultAPIKeyZstdConcurrency
	}
	return n
}

type cachedAPIKeyZstdConcurrency struct {
	limit   int
	expires time.Time
}

func (s *SettingService) publishAPIKeyZstdConcurrency(limit int) {
	s.zstdConcurrencyCache.Store(&cachedAPIKeyZstdConcurrency{limit: limit, expires: time.Now().Add(apiKeyZstdConcurrencyTTL)})
}

// Read once before serving traffic, so a lower stored cap applies from the first request.
func (s *SettingService) warmAPIKeyZstdConcurrency() {
	if s.settingRepo != nil {
		s.refreshAPIKeyZstdConcurrency(context.Background(), nil)
	}
}

// APIKeyZstdConcurrency never waits for the database on the request path.
// After expiry one caller refreshes in the background while all use the last limit.
func (s *SettingService) APIKeyZstdConcurrency(ctx context.Context) int {
	if s == nil {
		return DefaultAPIKeyZstdConcurrency
	}
	c := s.zstdConcurrencyCache.Load()
	if s.settingRepo != nil && (c == nil || !time.Now().Before(c.expires)) && s.zstdConcurrencyRefreshing.CompareAndSwap(false, true) {
		go func() {
			defer s.zstdConcurrencyRefreshing.Store(false)
			s.refreshAPIKeyZstdConcurrency(context.WithoutCancel(ctx), c)
		}()
	}
	if c == nil {
		return DefaultAPIKeyZstdConcurrency
	}
	return c.limit
}

func (s *SettingService) refreshAPIKeyZstdConcurrency(ctx context.Context, previous *cachedAPIKeyZstdConcurrency) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	values, err := s.settingRepo.GetMultiple(ctx, []string{SettingKeyOpenAIAPIKeyZstdConcurrency})
	limit, ttl := parseAPIKeyZstdConcurrency(values), apiKeyZstdConcurrencyTTL
	if err != nil {
		ttl = time.Second
		if previous != nil {
			limit = previous.limit
		}
	}
	// A save may have published a newer setting while the read was in progress.
	s.zstdConcurrencyCache.CompareAndSwap(previous, &cachedAPIKeyZstdConcurrency{limit: limit, expires: time.Now().Add(ttl)})
}
