package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

const maxContentModerationExcludedAccounts = 2000

// ContentModerationExcludedAccount 表示内容审计排除的单个上游账户简要视图。
type ContentModerationExcludedAccount struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
	Type     string `json:"type"`
}

// ContentModerationAccountSearchFilter 定义内容审计排除账户候选模糊搜索条件。
type ContentModerationAccountSearchFilter struct {
	Search    string
	AllGroups bool
	GroupIDs  []int64
	Limit     int
}

func normalizeExcludedAccountIDs(ids []int64) []int64 {
	if len(ids) == 0 {
		return []int64{}
	}
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
		if len(out) >= maxContentModerationExcludedAccounts {
			break
		}
	}
	return out
}

// SearchAccounts 按所选审计分组范围模糊搜索候选上游账户（含 OAuth、API Key 等全部接入类型）。
func (s *ContentModerationService) SearchAccounts(
	ctx context.Context,
	filter ContentModerationAccountSearchFilter,
) ([]ContentModerationExcludedAccount, error) {
	if s == nil || s.repo == nil {
		return []ContentModerationExcludedAccount{}, nil
	}
	filter.GroupIDs = normalizeInt64IDs(filter.GroupIDs)
	if !filter.AllGroups && len(filter.GroupIDs) == 0 {
		return []ContentModerationExcludedAccount{}, nil
	}
	items, err := s.repo.SearchModerationAccounts(ctx, filter)
	if err != nil {
		return nil, err
	}
	if items == nil {
		return []ContentModerationExcludedAccount{}, nil
	}
	return items, nil
}

func (s *ContentModerationService) resolveExcludedAccountsView(
	ctx context.Context,
	ids []int64,
) ([]ContentModerationExcludedAccount, error) {
	normalized := normalizeExcludedAccountIDs(ids)
	if len(normalized) == 0 {
		return []ContentModerationExcludedAccount{}, nil
	}
	fetched, err := s.repo.ListModerationAccountsByIDs(ctx, normalized)
	if err != nil {
		return nil, fmt.Errorf("resolve excluded moderation accounts: %w", err)
	}

	byID := make(map[int64]ContentModerationExcludedAccount, len(fetched))
	for _, item := range fetched {
		byID[item.ID] = item
	}

	out := make([]ContentModerationExcludedAccount, 0, len(normalized))
	for _, id := range normalized {
		if item, ok := byID[id]; ok {
			out = append(out, item)
			continue
		}
		// 账户已被删除时保留 #ID 回退项，确保管理员可在界面看到并移除。
		out = append(out, ContentModerationExcludedAccount{
			ID:   id,
			Name: fmt.Sprintf("#%d", id),
		})
	}
	return out, nil
}

type accountModerationHookContextKey struct{}

// WithAccountModerationHook 为在 service 层内部选号的入口（如 Live WebRTC）挂载按选定账户审计回调。
// 2026-12-02: pass the selected account so Quya plan/type scopes compose with
// upstream account exclusions without another account lookup.
func WithAccountModerationHook(ctx context.Context, hook func(account *Account) error) context.Context {
	if ctx == nil || hook == nil {
		return ctx
	}
	return context.WithValue(ctx, accountModerationHookContextKey{}, hook)
}

func checkAccountModerationHook(ctx context.Context, account *Account) error {
	if ctx == nil || account == nil || account.ID <= 0 {
		return nil
	}
	hook, ok := ctx.Value(accountModerationHookContextKey{}).(func(*Account) error)
	if !ok || hook == nil {
		return nil
	}
	return hook(account)
}

// IsAccountExcluded 使用进程内原子快照以 O(1) 判断目标上游账户是否处于全局排除列表（零查库）。
func (s *ContentModerationService) IsAccountExcluded(ctx context.Context, accountID int64) bool {
	if s == nil || accountID <= 0 {
		return false
	}
	snapshot, err := s.loadRuntimeSnapshot(ctx)
	if err != nil || snapshot == nil {
		return false
	}
	return snapshot.isAccountExcluded(accountID)
}

// ShouldDeferForAccountExclusion 在选号前以纯内存判断当前请求是否需要推迟至选定上游账户后再执行内容审计：
// 1. 风控未启用、内容审计关闭、模式为 off、用户、分组或模型不在审计范围内 → 返回 false（选号前即可直接放行，零额外开销）；
// 2. 命中审计范围且内存快照存在至少一个排除账户 → 返回 true（推迟至拿到选定 account.ID 后按账户精准豁免或执行）；
// 3. 未配置任何排除账户 → 返回 false（保持选号前原地审计）。
func (s *ContentModerationService) ShouldDeferForAccountExclusion(ctx context.Context, input ContentModerationCheckInput) bool {
	if s == nil || s.settingRepo == nil || s.repo == nil {
		return false
	}
	if input.AccountID > 0 {
		return false
	}
	snapshot, err := s.loadRuntimeSnapshot(ctx)
	if err != nil || snapshot == nil || !snapshot.riskControlEnabled {
		return false
	}
	if !snapshot.hasExcludedAccounts() {
		return false
	}
	cfg := snapshot.config
	if cfg == nil || !cfg.Enabled || cfg.Mode == ContentModerationModeOff {
		return false
	}
	if !snapshot.includesUser(input.UserID) || !snapshot.includesGroup(input.GroupID) || !snapshot.includesModel(input.Model) {
		return false
	}
	return true
}

type moderationCompiledAPIKey struct {
	key    string
	hash   string
	masked string
}

type moderationCompiledScope struct {
	excludedAccounts map[int64]struct{}
	groupSet         map[int64]struct{}
	userSet          map[int64]struct{}
	excludedUsers    map[int64]struct{}
	modelFilterType  string
	modelSet         map[string]struct{}
	apiKeys          []moderationCompiledAPIKey
}

func buildModerationCompiledScope(cfg *ContentModerationConfig) *moderationCompiledScope {
	if cfg == nil {
		return &moderationCompiledScope{}
	}
	scope := &moderationCompiledScope{
		modelFilterType: cfg.ModelFilter.Type,
	}
	if len(cfg.ExcludedAccountIDs) > 0 {
		scope.excludedAccounts = make(map[int64]struct{}, len(cfg.ExcludedAccountIDs))
		for _, id := range cfg.ExcludedAccountIDs {
			if id > 0 {
				scope.excludedAccounts[id] = struct{}{}
			}
		}
	}
	if len(cfg.UserIDs) > 0 {
		scope.userSet = make(map[int64]struct{}, len(cfg.UserIDs))
		for _, id := range cfg.UserIDs {
			scope.userSet[id] = struct{}{}
		}
	}
	if len(cfg.ExcludedUserIDs) > 0 {
		scope.excludedUsers = make(map[int64]struct{}, len(cfg.ExcludedUserIDs))
		for _, id := range cfg.ExcludedUserIDs {
			scope.excludedUsers[id] = struct{}{}
		}
	}
	if !cfg.AllGroups && len(cfg.GroupIDs) > 0 {
		scope.groupSet = make(map[int64]struct{}, len(cfg.GroupIDs))
		for _, id := range cfg.GroupIDs {
			if id > 0 {
				scope.groupSet[id] = struct{}{}
			}
		}
	}
	if cfg.ModelFilter.Type != ContentModerationModelFilterAll && len(cfg.ModelFilter.Models) > 0 {
		scope.modelSet = make(map[string]struct{}, len(cfg.ModelFilter.Models))
		for _, model := range cfg.ModelFilter.Models {
			key := strings.ToLower(strings.TrimSpace(model))
			if key != "" {
				scope.modelSet[key] = struct{}{}
			}
		}
	}
	keys := cfg.apiKeys()
	if len(keys) > 0 {
		scope.apiKeys = make([]moderationCompiledAPIKey, len(keys))
		for i, key := range keys {
			scope.apiKeys[i] = moderationCompiledAPIKey{
				key:    key,
				hash:   scopedModerationKeyHash(key, cfg.Engine),
				masked: maskSecretTail(key),
			}
		}
	}
	return scope
}

func (s *contentModerationRuntimeSnapshot) hasExcludedAccounts() bool {
	if s == nil {
		return false
	}
	if s.compiled != nil {
		return len(s.compiled.excludedAccounts) > 0
	}
	return s.config != nil && len(s.config.ExcludedAccountIDs) > 0
}

func (s *contentModerationRuntimeSnapshot) isAccountExcluded(accountID int64) bool {
	if s == nil || accountID <= 0 {
		return false
	}
	if s.compiled != nil {
		_, ok := s.compiled.excludedAccounts[accountID]
		return ok
	}
	if s.config == nil {
		return false
	}
	for _, id := range s.config.ExcludedAccountIDs {
		if id == accountID {
			return true
		}
	}
	return false
}

// Exclude platform users before applying the positive selection. The separate
// system-wide log-only allowlist applies only to users who remain in scope.
func (s *contentModerationRuntimeSnapshot) includesUser(userID int64) bool {
	if s == nil || s.config == nil {
		return true
	}
	if s.compiled != nil {
		if _, excluded := s.compiled.excludedUsers[userID]; excluded {
			return false
		}
		_, selected := s.compiled.userSet[userID]
		return len(s.config.UserIDs) == 0 || selected
	}
	return !slices.Contains(s.config.ExcludedUserIDs, userID) &&
		(len(s.config.UserIDs) == 0 || slices.Contains(s.config.UserIDs, userID))
}

func (s *contentModerationRuntimeSnapshot) includesGroup(groupID *int64) bool {
	if s == nil || s.config == nil {
		return true
	}
	if s.config.AllGroups {
		return true
	}
	if groupID == nil || *groupID <= 0 {
		return false
	}
	if s.compiled != nil {
		_, ok := s.compiled.groupSet[*groupID]
		return ok
	}
	return s.config.includesGroup(groupID)
}

func (s *contentModerationRuntimeSnapshot) includesModel(model string) bool {
	if s == nil || s.config == nil {
		return true
	}
	if s.compiled == nil {
		return s.config.includesModel(model)
	}
	switch s.compiled.modelFilterType {
	case ContentModerationModelFilterInclude:
		key := strings.ToLower(strings.TrimSpace(model))
		if key == "" {
			return false
		}
		_, ok := s.compiled.modelSet[key]
		return ok
	case ContentModerationModelFilterExclude:
		key := strings.ToLower(strings.TrimSpace(model))
		if key == "" {
			return true
		}
		_, ok := s.compiled.modelSet[key]
		return !ok
	default:
		return true
	}
}
