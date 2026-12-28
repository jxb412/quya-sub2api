package service

import (
	"encoding/json"
	"slices"
	"time"
)

// Only scheduling data is retained. AccountGroup itself can contain entire
// accounts and groups and must not be serialized into an account's extra.
type GroupDegradeBinding struct {
	GroupID   int64     `json:"group_id"`
	Priority  int       `json:"priority"`
	CreatedAt time.Time `json:"created_at"`
	Inactive  bool      `json:"inactive,omitempty"`
}

type GroupDegradeRestoration struct {
	Original     []GroupDegradeBinding `json:"original"`
	Assigned     []GroupDegradeBinding `json:"assigned"`
	DisabledSync bool                  `json:"disabled_sync,omitempty"`
}

type groupDegradeMarker struct {
	GroupID     int64                    `json:"group_id"`
	Degraded    bool                     `json:"degraded"`
	AutoPaused  bool                     `json:"auto_paused"`
	Status      string                   `json:"status"`
	Reassigned  []int64                  `json:"reassigned_group_ids"`
	Restoration *GroupDegradeRestoration `json:"restoration"`
}

func readDegradeMarker(a *Account) (m groupDegradeMarker, valid bool) {
	if a == nil || a.Extra["fast_degrade_check"] == nil {
		return m, false
	}
	raw, err := json.Marshal(a.Extra["fast_degrade_check"])
	if err != nil || json.Unmarshal(raw, &m) != nil || m.GroupID <= 0 || !m.Degraded || (m.Status != "" && m.Status != "degraded") {
		return m, false
	}
	return m, true
}

func sameDegradeGroups(ids, expected []int64) bool {
	if len(ids) != len(expected) || len(ids) == 0 {
		return false
	}
	seen := make(map[int64]bool, len(expected))
	for _, id := range expected {
		if id <= 0 || id > maxDegradeRevision || seen[id] {
			return false
		}
		seen[id] = true
	}
	for _, id := range ids {
		if !seen[id] {
			return false
		}
		delete(seen, id)
	}
	return true
}

// A destination group's regular check must not overwrite the source group's
// snapshot, even after a transfer between destination groups. Once an
// administrator puts the account back in its origin it may be checked again.
func GroupDegradePendingMove(a *Account) bool {
	m, ok := readDegradeMarker(a)
	return ok && len(m.Reassigned) > 0 && !slices.Contains(a.GroupIDs, m.GroupID)
}

// GroupDegradeRestorePlan is shared by preview, dispatch and the write fence.
// Subsequent user edits take precedence over a successful probe.
func GroupDegradeRestorePlan(a *Account, groupID int64, legacyGroupIDs []int64) (ids []int64, legacy bool, blocked string) {
	m, ok := readDegradeMarker(a)
	if !ok || m.GroupID != groupID || a.ID <= 0 {
		return nil, false, "降智标记或来源分组已变化"
	}
	legacy = len(m.Reassigned) > 0 && m.Restoration == nil
	if !degradeEligible(a, true) || (a.ExpiresAt != nil && !a.ExpiresAt.After(time.Now())) {
		return nil, legacy, "账号不可用、已过期或处于限流冷却中"
	}
	if !a.Schedulable && !m.AutoPaused {
		return nil, legacy, "账号已手动暂停，不能自动恢复"
	}
	if m.AutoPaused && (a.Schedulable || len(m.Reassigned) > 0) {
		return nil, legacy, "自动暂停状态已变化"
	}
	if len(m.Reassigned) == 0 {
		if m.Restoration != nil || !slices.Contains(a.GroupIDs, groupID) {
			return nil, false, "账号已不在原分组"
		}
		return slices.Clone(a.GroupIDs), false, ""
	}
	if legacy {
		// The old marker has no membership snapshot. Its preview explicitly
		// confirms the current bindings; the transaction verifies them again.
		if len(legacyGroupIDs) == 0 || !validRecoveryGroups(groupID, legacyGroupIDs) {
			return nil, true, "旧记录无原分组快照，请先设置恢复分组"
		}
		return slices.Clone(legacyGroupIDs), true, ""
	}
	if !sameDegradeGroups(a.GroupIDs, m.Reassigned) || slices.Contains(m.Reassigned, groupID) {
		return nil, false, "转组后分组已变化，请人工确认"
	}
	snapshot := m.Restoration
	assigned := make(map[int64]GroupDegradeBinding, len(snapshot.Assigned))
	for _, b := range snapshot.Assigned {
		assigned[b.GroupID] = b
	}
	if len(assigned) != len(a.GroupIDs) || len(a.AccountGroups) != len(a.GroupIDs) || len(assigned) != len(snapshot.Assigned) {
		return nil, false, "转组记录不完整"
	}
	for _, b := range a.AccountGroups {
		prev, ok := assigned[b.GroupID]
		if !ok || prev.Priority != b.Priority || !prev.CreatedAt.Equal(b.CreatedAt) {
			return nil, false, "转组后绑定或优先级已变化，请人工确认"
		}
		delete(assigned, b.GroupID)
	}
	for _, b := range snapshot.Original {
		ids = append(ids, b.GroupID)
	}
	if !slices.Contains(ids, groupID) || !sameDegradeGroups(ids, ids) {
		return nil, false, "原始分组快照不完整"
	}
	return ids, false, ""
}
