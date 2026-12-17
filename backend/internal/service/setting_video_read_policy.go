package service

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// Configured distinguishes an explicit master switch from the original
// account/channel/config precedence on installations without a gateway policy.
type VideoReadPolicy struct {
	Enabled          bool    `json:"enabled"`
	OAuthConcurrency int     `json:"oauth_concurrency"`
	UserRPM          int     `json:"user_rpm"`
	UserConcurrency  int     `json:"user_concurrency"`
	APIKeyFallback   bool    `json:"api_key_fallback"`
	AllowedUserIDs   []int64 `json:"allowed_user_ids"`
	Configured       bool    `json:"-"`
}

func DefaultVideoReadPolicy() VideoReadPolicy {
	return VideoReadPolicy{OAuthConcurrency: 1, UserRPM: 1, UserConcurrency: 1, AllowedUserIDs: []int64{}}
}

func (p VideoReadPolicy) validate() error {
	if len(p.AllowedUserIDs) > 1000 {
		return infraerrors.BadRequest("INVALID_VIDEO_READ_POLICY", "Video allowlist supports up to 1000 user IDs")
	}
	for _, id := range p.AllowedUserIDs {
		if id <= 0 || id > 1<<53-1 {
			return infraerrors.BadRequest("INVALID_VIDEO_READ_POLICY", "Video allowlist requires positive safe integer user IDs")
		}
	}
	for _, n := range [...]int{p.OAuthConcurrency, p.UserRPM, p.UserConcurrency} {
		if n < 1 || n > 1000 {
			return infraerrors.BadRequest("INVALID_VIDEO_READ_POLICY", "Video limits must be integers between 1 and 1000")
		}
	}
	return nil
}

// The policy is a single setting. Never silently clear a switch on a partial
// object. Clients that do not manage this policy omit the entire field.
func (p *VideoReadPolicy) UnmarshalJSON(data []byte) error {
	var input struct {
		Enabled          *bool           `json:"enabled"`
		OAuthConcurrency int             `json:"oauth_concurrency"`
		UserRPM          int             `json:"user_rpm"`
		UserConcurrency  int             `json:"user_concurrency"`
		APIKeyFallback   *bool           `json:"api_key_fallback"`
		AllowedUserIDs   json.RawMessage `json:"allowed_user_ids"`
	}
	if err := json.Unmarshal(data, &input); err != nil {
		return err
	}
	if input.Enabled == nil || input.APIKeyFallback == nil {
		return infraerrors.BadRequest("INVALID_VIDEO_READ_POLICY", "video_read_policy requires enabled and api_key_fallback")
	}
	policy := VideoReadPolicy{
		Enabled: *input.Enabled, APIKeyFallback: *input.APIKeyFallback, Configured: true,
		OAuthConcurrency: input.OAuthConcurrency, UserRPM: input.UserRPM, UserConcurrency: input.UserConcurrency,
	}
	// Preserve nil only for older clients that omit this field. An explicit
	// empty list clears membership. Never coerce malformed IDs or null to [].
	if input.AllowedUserIDs != nil {
		if err := json.Unmarshal(input.AllowedUserIDs, &policy.AllowedUserIDs); err != nil || policy.AllowedUserIDs == nil {
			return infraerrors.BadRequest("INVALID_VIDEO_READ_POLICY", "allowed_user_ids must be an array of user IDs")
		}
		slices.Sort(policy.AllowedUserIDs)
		policy.AllowedUserIDs = slices.Compact(policy.AllowedUserIDs)
	}
	if err := policy.validate(); err != nil {
		return err
	}
	*p = policy
	return nil
}

func (s *SettingService) parseVideoReadPolicy(values map[string]string) VideoReadPolicy {
	policy := DefaultVideoReadPolicy()
	raw, found := values[SettingKeyVideoReadPolicy]
	if !found {
		policy.Enabled = s != nil && s.cfg != nil && s.cfg.Gateway.CodexVideoReadBridgeEnabled
	} else if json.Unmarshal([]byte(raw), &policy) != nil {
		// Invalid stored data must not reactivate an account override.
		policy.Configured = true
	}
	if policy.AllowedUserIDs == nil {
		policy.AllowedUserIDs = []int64{}
	}
	return policy
}

type cachedVideoReadPolicy struct {
	policy  VideoReadPolicy
	expires time.Time
}

const videoReadPolicyCacheTTL = 5 * time.Second

func (s *SettingService) GetVideoReadPolicy(ctx context.Context) VideoReadPolicy {
	if s == nil || s.settingRepo == nil {
		return s.parseVideoReadPolicy(nil)
	}
	s.videoReadPolicyMu.Lock()
	defer s.videoReadPolicyMu.Unlock()
	last := s.videoReadPolicyCache
	if time.Now().Before(last.expires) {
		return last.policy
	}
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	values, err := s.settingRepo.GetMultiple(dbCtx, []string{SettingKeyVideoReadPolicy})
	if err != nil {
		// Keep the last good snapshot during a transient outage. A cold
		// start cannot distinguish an outage from an explicit disable.
		if last.expires.IsZero() {
			last.policy = DefaultVideoReadPolicy()
			last.policy.Configured = true
		}
		last.expires = time.Now().Add(time.Second)
		s.videoReadPolicyCache = last
		return last.policy
	}
	policy := s.parseVideoReadPolicy(values)
	s.videoReadPolicyCache = cachedVideoReadPolicy{policy: policy, expires: time.Now().Add(videoReadPolicyCacheTTL)}
	return policy
}
