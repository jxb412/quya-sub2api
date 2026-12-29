package service

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// Configured distinguishes an explicit master switch from the original
// account/channel/config precedence on installations without a gateway policy.
type VideoReadPolicy struct {
	Enabled            bool                 `json:"enabled"`
	OAuthConcurrency   int                  `json:"oauth_concurrency"`
	UserRPM            int                  `json:"user_rpm"`
	UserConcurrency    int                  `json:"user_concurrency"`
	MaxVideos          int                  `json:"max_videos"`
	UserLimitOverrides []VideoReadUserLimit `json:"user_limits,omitzero"`
	APIKeyFallback     bool                 `json:"api_key_fallback"`
	AllowedUserIDs     []int64              `json:"allowed_user_ids"`
	AllowedNodeIDs     []string             `json:"allowed_node_ids,omitzero"`
	Configured         bool                 `json:"-"`
}

// A limit override changes admission budgets only. It does not grant access.
type VideoReadUserLimit struct {
	UserID      int64 `json:"user_id"`
	Concurrency int   `json:"concurrency"`
	RPM         int   `json:"rpm"`
}

const maxVideosPerRequest = 3

func DefaultVideoReadPolicy() VideoReadPolicy {
	return VideoReadPolicy{
		OAuthConcurrency: 1, UserRPM: 1, UserConcurrency: 1, MaxVideos: maxVideosPerRequest,
		UserLimitOverrides: []VideoReadUserLimit{}, AllowedUserIDs: []int64{}, AllowedNodeIDs: []string{},
	}
}

func (p VideoReadPolicy) VideoLimit() int {
	if p.MaxVideos < 1 || p.MaxVideos > maxVideosPerRequest {
		return maxVideosPerRequest
	}
	return p.MaxVideos
}

func (p VideoReadPolicy) UserLimits(userID int64) (concurrency, rpm int) {
	for _, limit := range p.UserLimitOverrides {
		if limit.UserID == userID {
			return limit.Concurrency, limit.RPM
		}
	}
	return p.UserConcurrency, p.UserRPM
}

const maxVideoReadNodes = 64

var videoReadNodeIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

func localVideoReadNodeID() string {
	id := strings.TrimSpace(os.Getenv("QUYA_NODE_ID"))
	if !videoReadNodeIDPattern.MatchString(id) {
		return ""
	}
	return id
}

// VideoReadNodes lists deployment hints for the admin UI only. A node's
// identity never comes from the list, request headers or the shared DB.
func VideoReadNodes() (string, []string) {
	local := localVideoReadNodeID()
	ids := []string{}
	if local != "" {
		ids = append(ids, local)
	}
	for part := range strings.SplitSeq(os.Getenv("QUYA_NODE_IDS"), ",") {
		if len(ids) == maxVideoReadNodes {
			break
		}
		id := strings.TrimSpace(part)
		if videoReadNodeIDPattern.MatchString(id) && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return local, ids
}

// AllowsLocalNode is a prerequisite even for the member allowlist. An
// unidentified process can participate only when the policy is unrestricted.
func (p VideoReadPolicy) AllowsLocalNode() bool {
	if len(p.AllowedNodeIDs) == 0 {
		return true
	}
	id := localVideoReadNodeID()
	return id != "" && slices.Contains(p.AllowedNodeIDs, id)
}

func (p VideoReadPolicy) validate() error {
	if p.MaxVideos < 1 || p.MaxVideos > maxVideosPerRequest {
		return infraerrors.BadRequest("INVALID_VIDEO_READ_POLICY", "max_videos must be an integer between 1 and 3")
	}
	if len(p.UserLimitOverrides) > 1000 {
		return infraerrors.BadRequest("INVALID_VIDEO_READ_POLICY", "Video limits support up to 1000 members")
	}
	seen := make(map[int64]struct{}, len(p.UserLimitOverrides))
	for _, limit := range p.UserLimitOverrides {
		_, duplicate := seen[limit.UserID]
		if limit.UserID <= 0 || limit.UserID > 1<<53-1 || duplicate {
			return infraerrors.BadRequest("INVALID_VIDEO_READ_POLICY", "Video limits require unique positive safe integer user IDs")
		}
		seen[limit.UserID] = struct{}{}
		if limit.Concurrency < 1 || limit.Concurrency > 1000 || limit.RPM < 1 || limit.RPM > 1000 {
			return infraerrors.BadRequest("INVALID_VIDEO_READ_POLICY", "Member video limits must be integers between 1 and 1000")
		}
	}
	if len(p.AllowedNodeIDs) > maxVideoReadNodes {
		return infraerrors.BadRequest("INVALID_VIDEO_READ_POLICY", "Video node allowlist supports up to 64 nodes")
	}
	for _, id := range p.AllowedNodeIDs {
		if !videoReadNodeIDPattern.MatchString(id) {
			return infraerrors.BadRequest("INVALID_VIDEO_READ_POLICY", "Invalid video node ID")
		}
	}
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
		MaxVideos        json.RawMessage `json:"max_videos"`
		UserLimits       json.RawMessage `json:"user_limits"`
		APIKeyFallback   *bool           `json:"api_key_fallback"`
		AllowedUserIDs   json.RawMessage `json:"allowed_user_ids"`
		AllowedNodeIDs   json.RawMessage `json:"allowed_node_ids"`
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
	if input.MaxVideos == nil {
		policy.MaxVideos = maxVideosPerRequest
	} else if err := json.Unmarshal(input.MaxVideos, &policy.MaxVideos); err != nil {
		return infraerrors.BadRequest("INVALID_VIDEO_READ_POLICY", "max_videos must be an integer between 1 and 3")
	}
	if input.UserLimits != nil {
		if err := json.Unmarshal(input.UserLimits, &policy.UserLimitOverrides); err != nil || policy.UserLimitOverrides == nil {
			return infraerrors.BadRequest("INVALID_VIDEO_READ_POLICY", "user_limits must be an array of member video limits")
		}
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
	if input.AllowedNodeIDs != nil {
		if err := json.Unmarshal(input.AllowedNodeIDs, &policy.AllowedNodeIDs); err != nil || policy.AllowedNodeIDs == nil {
			return infraerrors.BadRequest("INVALID_VIDEO_READ_POLICY", "allowed_node_ids must be an array of node IDs")
		}
	}
	if err := policy.validate(); err != nil {
		return err
	}
	// Preserve omission for updates from old clients. Stored policies are
	// normalized below; explicit zero or null fails validation above.
	if input.MaxVideos == nil {
		policy.MaxVideos = 0
	}
	slices.Sort(policy.AllowedNodeIDs)
	policy.AllowedNodeIDs = slices.Compact(policy.AllowedNodeIDs)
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
	if policy.AllowedNodeIDs == nil {
		policy.AllowedNodeIDs = []string{}
	}
	policy.MaxVideos = policy.VideoLimit()
	if policy.UserLimitOverrides == nil {
		policy.UserLimitOverrides = []VideoReadUserLimit{}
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
