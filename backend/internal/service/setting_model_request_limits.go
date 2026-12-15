package service

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// ModelRequestLimitRule shares one per-user budget across all its models.
type ModelRequestLimitRule struct {
	ID            string   `json:"id"`
	Enabled       bool     `json:"enabled"`
	Models        []string `json:"models"`
	WindowSeconds int      `json:"window_seconds"`
	MaxRequests   int      `json:"max_requests"`
}

const modelRequestLimitsCacheTTL = 5 * time.Second

var modelRequestLimitID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func normalizeModelRequestLimits(rules []ModelRequestLimitRule) error {
	const code = "INVALID_MODEL_REQUEST_LIMITS"
	if len(rules) > 50 {
		return infraerrors.BadRequest(code, "model_request_limits allows up to 50 rules")
	}
	ids := make(map[string]bool, len(rules))
	models := make(map[string]bool)
	for _, rule := range rules {
		if !modelRequestLimitID.MatchString(rule.ID) || ids[rule.ID] {
			return infraerrors.BadRequest(code, "Rule IDs must be unique and contain 1-64 letters, digits, underscores or hyphens")
		}
		ids[rule.ID] = true
		if rule.WindowSeconds < 1 || rule.WindowSeconds > 3600 || rule.MaxRequests < 1 || rule.MaxRequests > 10000 {
			return infraerrors.BadRequest(code, "Each rule requires window_seconds between 1 and 3600 and max_requests between 1 and 10000")
		}
		if len(rule.Models) < 1 || len(rule.Models) > 100 {
			return infraerrors.BadRequest(code, "Each rule requires between 1 and 100 models")
		}
		for i, model := range rule.Models {
			name := strings.ToLower(strings.TrimSpace(model))
			if name == "" || len(name) > 200 || strings.ContainsAny(name, "*?") || strings.IndexFunc(model, unicode.IsControl) >= 0 {
				return infraerrors.BadRequest(code, "Model names must be 1-200 bytes without wildcards or control characters")
			}
			if models[name] {
				return infraerrors.BadRequest(code, "Model names must be unique across all rules")
			}
			models[name] = true
			rule.Models[i] = name
		}
	}
	return nil
}

func parseModelRequestLimits(values map[string]string) []ModelRequestLimitRule {
	raw, found := values[SettingKeyModelRequestLimits]
	if !found {
		return []ModelRequestLimitRule{{
			ID: "luna", Enabled: true, Models: []string{"gpt-6-luna", "gpt-5.6-luna"},
			WindowSeconds: 60, MaxRequests: 10,
		}}
	}
	var rules []ModelRequestLimitRule
	if json.Unmarshal([]byte(raw), &rules) != nil || rules == nil || normalizeModelRequestLimits(rules) != nil {
		return []ModelRequestLimitRule{}
	}
	return rules
}

type cachedModelRequestLimits struct {
	rules   []ModelRequestLimitRule
	expires time.Time
}

// GetModelRequestLimits returns a read-only snapshot, including its Models slices.
// A failed refresh retains the last known policy, even if the operator cleared it.
func (s *SettingService) GetModelRequestLimits(ctx context.Context) []ModelRequestLimitRule {
	if s == nil || s.settingRepo == nil {
		return parseModelRequestLimits(nil)
	}
	if c := s.modelRequestLimitsCache.Load(); c != nil && time.Now().Before(c.expires) {
		return c.rules
	}
	s.modelRequestLimitsMu.Lock()
	defer s.modelRequestLimitsMu.Unlock()
	c := s.modelRequestLimitsCache.Load()
	if c != nil && time.Now().Before(c.expires) {
		return c.rules
	}
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	values, err := s.settingRepo.GetMultiple(dbCtx, []string{SettingKeyModelRequestLimits})
	ttl := modelRequestLimitsCacheTTL
	var rules []ModelRequestLimitRule
	if err != nil {
		ttl = time.Second
		if c != nil {
			rules = c.rules
		}
	} else {
		rules = parseModelRequestLimits(values)
	}
	s.modelRequestLimitsCache.Store(&cachedModelRequestLimits{rules: rules, expires: time.Now().Add(ttl)})
	return rules
}

func (s *SettingService) publishModelRequestLimits(rules []ModelRequestLimitRule) {
	// Never share mutable request data with runtime readers.
	snapshot := slices.Clone(rules)
	for i := range snapshot {
		snapshot[i].Models = slices.Clone(snapshot[i].Models)
	}
	// Serialize with slow refreshes so a pre-write snapshot cannot overwrite the update.
	s.modelRequestLimitsMu.Lock()
	defer s.modelRequestLimitsMu.Unlock()
	s.modelRequestLimitsCache.Store(&cachedModelRequestLimits{rules: snapshot, expires: time.Now().Add(modelRequestLimitsCacheTTL)})
}
