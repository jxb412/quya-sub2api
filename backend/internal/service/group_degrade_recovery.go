package service

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strconv"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"golang.org/x/sync/errgroup"
)

const recoveryTrigger = "recovery"

// Manual recovery uses the owning group's lease but has no automatic action,
// threshold, or schedule. Both entry points pass the same saved revision.
type GroupDegradeRecoveryPolicy struct {
	Revision             int64                          `json:"revision"`
	Checks               []string                       `json:"checks"`
	AnswerQuestion       string                         `json:"answer_question,omitempty"`
	AnswerRetryOnce      bool                           `json:"answer_retry_once,omitempty"`
	KnowledgeDateRetries int                            `json:"knowledge_date_retries,omitempty"`
	AccountConcurrency   int                            `json:"account_concurrency,omitempty"`
	ParallelChecks       bool                           `json:"parallel_checks,omitempty"`
	CheckProfiles        map[string]GroupDegradeProfile `json:"check_profiles,omitempty"`
	LegacyGroupIDs       []int64                        `json:"legacy_group_ids,omitempty"`
}

type GroupDegradeRecoveryRequest struct {
	Revision            int64             `json:"revision"`
	AccountIDs          []int64           `json:"account_ids"`
	LegacyCurrentGroups map[int64][]int64 `json:"legacy_current_groups,omitempty"`
}

type degradeRecoveryDocument struct {
	Policy  GroupDegradeRecoveryPolicy `json:"policy"`
	LastRun *recoverySummary           `json:"last_run,omitempty"`
}

type recoverySummary struct {
	RunID      string         `json:"run_id"`
	StartedAt  time.Time      `json:"started_at"`
	FinishedAt time.Time      `json:"finished_at"`
	Total      int            `json:"total"`
	Restored   int            `json:"restored"`
	Items      []recoveryItem `json:"items"`
}

type recoveryItem struct {
	AccountID   int64  `json:"account_id"`
	AccountName string `json:"account_name"`
	Status      string `json:"status"`
	Message     string `json:"message"`
}

type recoveryCandidate struct {
	AccountID       int64   `json:"account_id"`
	AccountName     string  `json:"account_name"`
	CurrentGroupIDs []int64 `json:"current_group_ids"`
	RestoreGroupIDs []int64 `json:"restore_group_ids"`
	Legacy          bool    `json:"legacy"`
	Blocked         string  `json:"blocked,omitempty"`
}

type recoveryStatus struct {
	Running   bool             `json:"running"`
	Busy      bool             `json:"busy"`
	RunID     string           `json:"run_id,omitempty"`
	LastError string           `json:"last_error,omitempty"`
	LastRun   *recoverySummary `json:"last_run,omitempty"`
}

type GroupDegradeRecoveryState struct {
	Policy     GroupDegradeRecoveryPolicy `json:"policy"`
	Candidates []recoveryCandidate        `json:"candidates"`
	Status     recoveryStatus             `json:"status"`
}

// The default is a site-specific snapshot, not a live dependency on any
// reference account. An explicit save (including clearing it) always wins.
const recoveryDefaultPrefix = "quya_degrade_recovery_defaults:"

var errRecoveryPolicy = infraerrors.BadRequest("GROUP_RECOVERY_INVALID", "请检查恢复检测项、账号并发数（4、8、16、32）、题型、知识库日期复核次数（0–3）、模型和推理档位。旧账号恢复组须包含来源组，且不超过 50 个有效 OpenAI 分组")

func (p GroupDegradeRecoveryPolicy) probes(id int64) (GroupDegradePolicy, error) {
	if p.Revision < 0 || p.Revision > maxDegradeRevision || !validRecoveryGroups(id, p.LegacyGroupIDs) || len(p.Checks) == 0 || len(p.Checks) > 4 {
		return GroupDegradePolicy{}, errRecoveryPolicy
	}
	q := GroupDegradePolicy{
		Mode: "profiled", Checks: p.Checks, CheckProfiles: p.CheckProfiles,
		AnswerQuestion: p.AnswerQuestion, AnswerRetryOnce: p.AnswerRetryOnce,
		KnowledgeDateRetries: p.KnowledgeDateRetries,
		AccountConcurrency:   p.AccountConcurrency,
		ParallelChecks:       p.ParallelChecks,
	}
	if len(q.CheckProfiles) == 0 {
		// Normalize to the existing representations without accepting a
		// conditional follow-up: quick can never bypass another selected check.
		if slices.Equal(q.Checks, []string{groupCheckQuick}) {
			q.Mode, q.Checks = groupCheckQuick, nil
		} else {
			q.CheckProfiles = make(map[string]GroupDegradeProfile)
			for _, k := range q.Checks {
				if k != groupCheckQuick {
					q.CheckProfiles[k] = q.CheckProfile(k)
				}
			}
		}
	}
	if len(q.selectedChecks()) == 0 {
		return GroupDegradePolicy{}, errRecoveryPolicy
	}
	return q, nil
}

func validRecoveryGroups(id int64, ids []int64) bool {
	return len(ids) == 0 || (len(ids) <= 50 && slices.Contains(ids, id) && sameDegradeGroups(ids, ids))
}

func (s *GroupDegradeService) recoveryDefault(ctx context.Context, id int64) (GroupDegradeRecoveryPolicy, error) {
	p := GroupDegradeRecoveryPolicy{Checks: []string{groupCheckQuick}}
	raw, err := s.settings.GetValue(ctx, recoveryDefaultPrefix+strconv.FormatInt(id, 10))
	if errors.Is(err, ErrSettingNotFound) {
		return p, nil
	}
	if err != nil || json.Unmarshal([]byte(raw), &p.LegacyGroupIDs) != nil || !validRecoveryGroups(id, p.LegacyGroupIDs) {
		return p, ErrGroupDegradeUnavailable
	}
	return p, nil
}

func (s *GroupDegradeService) GetRecovery(ctx context.Context, id int64) (*GroupDegradeRecoveryState, error) {
	d, _, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.recoveryState(ctx, id, d)
}

func (s *GroupDegradeService) recoveryState(ctx context.Context, id int64, d degradeDocument) (*GroupDegradeRecoveryState, error) {
	accounts, err := s.accounts.ListGroupDegradeRecovery(ctx, id)
	if err != nil {
		return nil, ErrGroupDegradeUnavailable.WithCause(err)
	}
	state := &GroupDegradeRecoveryState{Candidates: make([]recoveryCandidate, 0, len(accounts))}
	if d.Recovery != nil {
		state.Policy = d.Recovery.Policy
		state.Status.LastRun = d.Recovery.LastRun
	} else {
		state.Policy, err = s.recoveryDefault(ctx, id)
		if err != nil {
			return nil, err
		}
	}
	if d.running(time.Now()) {
		if d.Trigger == recoveryTrigger {
			state.Status.Running, state.Status.RunID = true, d.RunID
		} else {
			state.Status.Busy = true
		}
	} else if d.Trigger == recoveryTrigger && d.RunID != "" {
		state.Status.LastError = "上次恢复任务中断，请刷新候选后重试"
	}
	for i := range accounts {
		a := &accounts[i]
		ids, legacy, blocked := GroupDegradeRestorePlan(a, id, state.Policy.LegacyGroupIDs)
		state.Candidates = append(state.Candidates, recoveryCandidate{
			AccountID: a.ID, AccountName: a.Name, CurrentGroupIDs: append([]int64{}, a.GroupIDs...), RestoreGroupIDs: append([]int64{}, ids...), Legacy: legacy, Blocked: blocked,
		})
	}
	return state, nil
}

func (s *GroupDegradeService) UpdateRecovery(ctx context.Context, id int64, p GroupDegradeRecoveryPolicy) (*GroupDegradeRecoveryState, error) {
	q, err := p.probes(id)
	if err != nil || p.Revision >= maxDegradeRevision {
		return nil, errRecoveryPolicy
	}
	d, prev, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	if d.running(time.Now()) {
		return nil, errDegradeRunning
	}
	if d.Recovery == nil {
		d.Recovery = &degradeRecoveryDocument{}
	}
	if d.Recovery.Policy.Revision != p.Revision {
		return nil, ErrGroupDegradeStale
	}
	if len(p.LegacyGroupIDs) > 0 {
		active, e := s.groups.ListActiveByPlatform(ctx, PlatformOpenAI)
		if e != nil {
			return nil, ErrGroupDegradeUnavailable.WithCause(e)
		}
		valid := make(map[int64]bool, len(active))
		for _, g := range active {
			valid[g.ID] = g.Status == StatusActive && g.Platform == PlatformOpenAI
		}
		for _, gid := range p.LegacyGroupIDs {
			if !valid[gid] {
				return nil, errRecoveryPolicy
			}
		}
	}
	if prev == nil {
		d.Policy.Revision = 1
	}
	p.Checks = q.selectedChecks()
	p.Revision++
	d.Recovery.Policy = p
	if err := s.save(ctx, id, prev, d); err != nil {
		return nil, err
	}
	return s.recoveryState(ctx, id, d)
}

func (s *GroupDegradeService) RunRecovery(ctx context.Context, id int64, r GroupDegradeRecoveryRequest) (*GroupDegradeRecoveryState, error) {
	d, prev, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	if d.running(time.Now()) {
		return nil, errDegradeRunning
	}
	if d.Recovery == nil || r.Revision <= 0 || r.Revision != d.Recovery.Policy.Revision {
		return nil, ErrGroupDegradeStale
	}
	q, err := d.Recovery.Policy.probes(id)
	if err != nil {
		return nil, err
	}
	if len(r.AccountIDs) == 0 || len(r.AccountIDs) > 500 || !sameDegradeGroups(r.AccountIDs, r.AccountIDs) {
		return nil, infraerrors.BadRequest("GROUP_RECOVERY_ACCOUNTS", "请选择 1–500 个不重复的降智账号")
	}
	candidates, err := s.accounts.ListGroupDegradeRecovery(ctx, id)
	if err != nil {
		return nil, ErrGroupDegradeUnavailable.WithCause(err)
	}
	selected, err := selectRecoveryAccounts(candidates, id, r, d.Recovery.Policy.LegacyGroupIDs)
	if err != nil {
		return nil, err
	}
	// If a previous regular worker crashed it may have committed a pause
	// before scheduling its recheck. Preserve the existing crash semantics.
	if d.RunID != "" && d.Trigger != recoveryTrigger {
		if d.Trigger != groupDegradeRecheck {
			d.Streaks = nil
		}
		if d.Policy.rechecking() {
			now := time.Now().UTC()
			d.NextRecheckAt = &now
		}
	}
	owned, err := s.claimRun(ctx, id, d, prev, recoveryTrigger, func(run degradeDocument) {
		s.runRecovery(id, run, q, selected)
	})
	if err != nil {
		return nil, err
	}
	return s.recoveryState(ctx, id, owned)
}

func selectRecoveryAccounts(candidates []Account, id int64, r GroupDegradeRecoveryRequest, legacyIDs []int64) ([]*Account, error) {
	byID := make(map[int64]*Account, len(candidates))
	for i := range candidates {
		byID[candidates[i].ID] = &candidates[i]
	}
	selected := make([]*Account, 0, len(r.AccountIDs))
	confirmed := 0
	for _, aid := range r.AccountIDs {
		a := byID[aid]
		if a == nil {
			return nil, ErrGroupDegradeStale
		}
		_, legacy, blocked := GroupDegradeRestorePlan(a, id, legacyIDs)
		if blocked != "" {
			return nil, ErrGroupDegradeStale
		}
		if legacy {
			shown, ok := r.LegacyCurrentGroups[aid]
			if !ok || !matchesRecoveryGroups(shown, a.GroupIDs) {
				return nil, ErrGroupDegradeStale
			}
			confirmed++
		}
		selected = append(selected, a)
	}
	if confirmed != len(r.LegacyCurrentGroups) {
		return nil, ErrGroupDegradeStale
	}
	return selected, nil
}

func matchesRecoveryGroups(shown, current []int64) bool {
	// A legacy account may have had all memberships removed manually.
	return len(shown) == 0 && len(current) == 0 || sameDegradeGroups(shown, current)
}

func (s *GroupDegradeService) runRecovery(id int64, d degradeDocument, p GroupDegradePolicy, accounts []*Account) {
	ctx, finish := s.watchLease(id, d.RunID)
	guard := GroupDegradeGuard{RunID: d.RunID, Revision: d.Recovery.Policy.Revision, LegacyGroupIDs: d.Recovery.Policy.LegacyGroupIDs}
	summary := &recoverySummary{RunID: d.RunID, StartedAt: *d.StartedAt, Total: len(accounts), Items: make([]recoveryItem, len(accounts))}
	var workers errgroup.Group
	workers.SetLimit(p.accountLimit())
	for i, a := range accounts {
		if ctx.Err() != nil {
			break
		}
		workers.Go(func() error {
			summary.Items[i] = s.recoverOne(ctx, id, a, guard, p)
			return nil
		})
	}
	_ = workers.Wait()
	interrupted := ctx.Err() != nil
	finish()
	if interrupted || s.ctx.Err() != nil {
		return
	}
	summary.FinishedAt = time.Now().UTC()
	for _, item := range summary.Items {
		if item.Status == "restored" {
			summary.Restored++
		}
	}
	db, stop := context.WithTimeout(s.ctx, 5*time.Second)
	defer stop()
	latest, prev, err := s.load(db, id)
	if err != nil || latest.Trigger != recoveryTrigger || latest.RunID != d.RunID || !latest.running(time.Now()) ||
		latest.Recovery == nil || latest.Recovery.Policy.Revision != guard.Revision {
		return
	}
	latest.RunID, latest.LeaseUntil = "", 0
	latest.Recovery.LastRun = summary
	if err := s.save(db, id, prev, latest); err != nil {
		slog.Warn("manual degradation recovery summary unavailable", "group_id", id)
	}
}

func (s *GroupDegradeService) recoverOne(ctx context.Context, id int64, a *Account, guard GroupDegradeGuard, p GroupDegradePolicy) recoveryItem {
	item := recoveryItem{AccountID: a.ID, AccountName: a.Name, Status: "skipped", Message: "检测期间账号或分组已变化，未恢复"}
	if ctx.Err() != nil {
		return item
	}
	// A large batch can spend minutes in the queue. Use fresh OAuth
	// credentials, but retain the original membership fence for the write.
	read, cancel := context.WithTimeout(ctx, 5*time.Second)
	current, err := s.accounts.GetByID(read, a.ID)
	cancel()
	if err != nil || current == nil || current.ID != a.ID || current.Schedulable != a.Schedulable ||
		!reflect.DeepEqual(a.ProxyID, current.ProxyID) || a.GetChatGPTAccountID() != current.GetChatGPTAccountID() ||
		a.GetExtraString("quya_degrade_resume_epoch") != current.GetExtraString("quya_degrade_resume_epoch") ||
		!reflect.DeepEqual(a.Extra["fast_degrade_check"], current.Extra["fast_degrade_check"]) ||
		!matchesRecoveryGroups(a.GroupIDs, current.GroupIDs) {
		return item
	}
	if _, _, blocked := GroupDegradeRestorePlan(current, id, guard.LegacyGroupIDs); blocked != "" {
		return item
	}
	out, _ := s.checkAccount(ctx, current, p, p.selectedChecks())
	if ctx.Err() != nil {
		return item
	}
	if out.verdict != groupDegradeNormal {
		item.Status, item.Message = out.verdict, out.message
		return item
	}
	db, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	if err := s.accounts.ApplyGroupDegradeRecovery(db, a, id, guard); err != nil {
		if errors.Is(err, ErrGroupDegradeTargets) {
			item.Message = "原分组已不可用或隐私设置不满足要求，未恢复"
		} else if !errors.Is(err, ErrGroupDegradeStale) {
			item.Message = "写入恢复结果失败，请重试"
		}
		return item
	}
	item.Status, item.Message = "restored", "全部所选检测通过，已恢复"
	return item
}
