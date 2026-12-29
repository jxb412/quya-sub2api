package service

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
)

const (
	GroupDegradePrefix = "quya_group_degrade:"
	groupDegradeLease  = 90 * time.Second
	maxDegradeRevision = 1<<53 - 1

	groupCheckQuick         = "quick"
	groupCheckAnswer        = "answer"
	groupCheckKnowledgeDate = "knowledge_date"
	maxKnowledgeDateRetries = 3
	groupCheckDingdong      = "dingdong"
	groupQuestionArithmetic = "arithmetic"
	groupQuestionBag        = "bag"
)

var (
	ErrGroupDegradeStale       = infraerrors.New(409, "GROUP_DEGRADE_STALE", "检测策略、任务或账号已变化，请刷新后重试")
	ErrGroupDegradeUnavailable = infraerrors.New(503, "GROUP_DEGRADE_UNAVAILABLE", "分组检测暂不可用")
	ErrGroupDegradeTargets     = infraerrors.BadRequest("GROUP_DEGRADE_TARGETS", "转组请勾选 1–50 个其他启用的 OpenAI 分组，不能同时自动暂停")
	errDegradeRunning          = infraerrors.New(409, "GROUP_DEGRADE_RUNNING", "该分组正在执行检测")
	errDegradeInvalid          = infraerrors.BadRequest("GROUP_DEGRADE_INVALID", "请检查检测模式、账号并发数（4、8、16、32）、知识库日期复核次数（0–3）、连续失败轮次（1–10）、间隔（0–1440 分钟）与版本")
)

type GroupDegradeGuard struct {
	LegacyGroupIDs       []int64
	EnableSyncOnReassign bool
	Recheck              bool
	ReassignGroupIDs     []int64
	Revision             int64
	RunID                string
	IncludePaused        bool
}

type GroupDegradeResult struct {
	Inconclusive            bool
	Degraded                bool
	Reason, Message, Method string
}

type GroupDegradeInterceptionStats struct {
	TotalAccounts int64 `json:"total_accounts"`
	TodayAccounts int64 `json:"today_accounts"`
}

type GroupDegradePolicy struct {
	EnableSyncOnReassign bool                           `json:"enable_sync_on_reassign,omitempty"`
	RecheckMinutes       int                            `json:"recheck_minutes,omitempty"`
	ReassignGroupIDs     []int64                        `json:"reassign_group_ids,omitempty"`
	Mode                 string                         `json:"mode"`
	Checks               []string                       `json:"checks,omitempty"`
	CheckProfiles        map[string]GroupDegradeProfile `json:"check_profiles,omitempty"`
	AnswerQuestion       string                         `json:"answer_question,omitempty"`
	AnswerRetryOnce      bool                           `json:"answer_retry_once,omitempty"`
	KnowledgeDateRetries int                            `json:"knowledge_date_retries,omitempty"`
	AccountConcurrency   int                            `json:"account_concurrency,omitempty"`
	ParallelChecks       bool                           `json:"parallel_checks,omitempty"`
	ConfirmRounds        int                            `json:"confirm_rounds"`
	Enabled              bool                           `json:"enabled"`
	IntervalMinutes      int                            `json:"interval_minutes"`
	AutoPause            bool                           `json:"auto_pause"`
	VerifyAnswer         bool                           `json:"verify_answer"`
	Revision             int64                          `json:"revision"`
}

type GroupDegradeItem struct {
	Reassigned     bool   `json:"reassigned,omitempty"`
	ReassignFailed bool   `json:"reassign_failed,omitempty"`
	AccountID      int64  `json:"account_id"`
	AccountName    string `json:"account_name"`
	Reason         string `json:"reason"`
	Message        string `json:"message"`
	Paused         bool   `json:"paused"`
}

type GroupDegradeSummary struct {
	EnableSyncOnReassign bool `json:"enable_sync_on_reassign,omitempty"`
	Resumed              int  `json:"resumed,omitempty"`
	Waiting              int  `json:"waiting,omitempty"`
	nextRecheck          *time.Time
	ReassignGroupIDs     []int64 `json:"reassign_group_ids,omitempty"`
	Reassigned           int     `json:"reassigned"`
	ReassignFailed       int     `json:"reassign_failed"`
	Pending              int     `json:"pending"`
	nextStreaks          map[int64]degradeStreak
	GroupID              int64              `json:"group_id"`
	Trigger              string             `json:"trigger"`
	StartedAt            time.Time          `json:"started_at"`
	FinishedAt           time.Time          `json:"finished_at"`
	DurationMs           int64              `json:"duration_ms"`
	Total                int                `json:"total"`
	Normal               int                `json:"normal"`
	Degraded             int                `json:"degraded"`
	Paused               int                `json:"paused"`
	Inconclusive         int                `json:"inconclusive"`
	AnswerChecks         int                `json:"answer_checks"`
	WSFallbacks          int                `json:"ws_fallbacks"`
	AutoPause            bool               `json:"auto_pause"`
	IncludePaused        bool               `json:"include_paused"`
	DegradedAccounts     []GroupDegradeItem `json:"degraded_accounts"`
}

type GroupDegradeStatus struct {
	NextRecheckAt *time.Time           `json:"next_recheck_at,omitempty"`
	LastRecheck   *GroupDegradeSummary `json:"last_recheck,omitempty"`
	Running       bool                 `json:"running"`
	NextRunAt     *time.Time           `json:"next_run_at,omitempty"`
	LastRun       *GroupDegradeSummary `json:"last_run,omitempty"`
	LastError     string               `json:"last_error,omitempty"`
}

type GroupDegradeState struct {
	Policy            GroupDegradePolicy            `json:"policy"`
	Status            GroupDegradeStatus            `json:"status"`
	InterceptionStats GroupDegradeInterceptionStats `json:"interception_stats"`
}

// One durable document per group. Its conditional update is both the scheduler
// lease and the fence for results written from a different gateway instance.
type degradeStreak struct {
	Count  int    `json:"count"`
	Resume string `json:"resume,omitempty"`
}

type degradeDocument struct {
	Recovery      *degradeRecoveryDocument `json:"recovery,omitempty"`
	RecheckEpoch  string                   `json:"recheck_epoch,omitempty"`
	NextRecheckAt *time.Time               `json:"next_recheck_at,omitempty"`
	LastRecheck   *GroupDegradeSummary     `json:"last_recheck,omitempty"`
	Streaks       map[int64]degradeStreak  `json:"streaks,omitempty"`
	Policy        GroupDegradePolicy       `json:"policy"`
	Trigger       string                   `json:"trigger,omitempty"`
	StartedAt     *time.Time               `json:"started_at,omitempty"`
	RunID         string                   `json:"run_id,omitempty"`
	LeaseUntil    int64                    `json:"lease_until,omitempty"`
	NextRunAt     *time.Time               `json:"next_run_at,omitempty"`
	LastRun       *GroupDegradeSummary     `json:"last_run,omitempty"`
	LastError     string                   `json:"last_error,omitempty"`
}

func (d *degradeDocument) running(now time.Time) bool {
	return d.RunID != "" && d.LeaseUntil > now.Unix()
}

func (d *degradeDocument) reschedule(now time.Time) {
	d.NextRunAt = nil
	if d.Policy.Enabled && d.Policy.IntervalMinutes > 0 {
		next := now.Add(time.Duration(d.Policy.IntervalMinutes) * time.Minute)
		d.NextRunAt = &next
	}
}

func (d *degradeDocument) due(now time.Time) bool {
	return d.Policy.Enabled && d.Policy.IntervalMinutes > 0 && d.NextRunAt != nil && !now.Before(*d.NextRunAt) && !d.running(now)
}

type degradeAccountStore interface {
	GetByID(context.Context, int64) (*Account, error)
	ListGroupDegradeRecovery(context.Context, int64) ([]Account, error)
	ApplyGroupDegradeRecovery(context.Context, *Account, int64, GroupDegradeGuard) error
	ListByGroup(context.Context, int64) ([]Account, error)
	ApplyGroupDegradeResult(context.Context, *Account, int64, GroupDegradeGuard, GroupDegradeResult) (bool, error)
	GroupDegradeInterceptionStats(context.Context, int64) (GroupDegradeInterceptionStats, error)
	CompareAndSwapGroupDegradeSetting(context.Context, int64, *string, string) (bool, error)
}

type degradeSettings interface {
	GetValue(context.Context, string) (string, error)
	ListGroupDegradeSettings(context.Context) (map[string]string, error)
}

type GroupDegradeService struct {
	accounts  degradeAccountStore
	settings  degradeSettings
	groups    GroupRepository
	verify    func(context.Context, *Account, string, GroupDegradeProfile, bool) groupDegradeOutcome
	textProbe func(context.Context, *Account, string, GroupDegradeProfile, int) groupDegradeOutcome
	probe     func(context.Context, *Account) groupDegradeOutcome
	ctx       context.Context
	cancel    context.CancelFunc
	slots     chan struct{}
	wg        sync.WaitGroup
	mu        sync.Mutex
}

func ProvideGroupDegradeService(repo AccountRepository, settings SettingRepository, groups GroupRepository, gateway *OpenAIGatewayService) *GroupDegradeService {
	accounts, ok := repo.(degradeAccountStore)
	store, has := settings.(degradeSettings)
	if !ok || !has || gateway == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &GroupDegradeService{
		accounts: accounts, settings: store, groups: groups,
		probe: gateway.probeGroupDegrade, verify: gateway.verifyGroupDegrade, textProbe: gateway.probeGroupText,
		ctx: ctx, cancel: cancel, slots: make(chan struct{}, 2),
	}
	s.wg.Add(1)
	go s.loop()
	return s
}

func (s *GroupDegradeService) Stop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.cancel()
	s.mu.Unlock()
	s.wg.Wait()
}

func (s *GroupDegradeService) loop() {
	defer s.wg.Done()
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
			ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
			s.tick(ctx)
			cancel()
		}
	}
}

func (s *GroupDegradeService) tick(ctx context.Context) {
	rows, err := s.settings.ListGroupDegradeSettings(ctx)
	if err != nil {
		slog.Warn("group degradation schedule unavailable")
		return
	}
	for key, raw := range rows {
		if len(s.slots) == cap(s.slots) || ctx.Err() != nil {
			return
		}
		id, err := strconv.ParseInt(strings.TrimPrefix(key, GroupDegradePrefix), 10, 64)
		var d degradeDocument
		if err != nil || id <= 0 || json.Unmarshal([]byte(raw), &d) != nil {
			continue
		}
		now := time.Now()
		trigger := "scheduled"
		if d.recheckDue(now) && (!d.due(now) || d.NextRecheckAt == nil || !d.NextRecheckAt.After(*d.NextRunAt)) {
			trigger = groupDegradeRecheck
		} else if !d.due(now) {
			continue
		}
		_, err = s.start(ctx, id, d.Policy.Revision, trigger == groupDegradeRecheck, trigger)
		if err != nil && !errors.Is(err, ErrGroupDegradeStale) && !errors.Is(err, errDegradeRunning) && !errors.Is(err, ErrGroupNotFound) {
			slog.Warn("group degradation scheduling skipped", "group_id", id)
		}
	}
}

func (s *GroupDegradeService) load(ctx context.Context, id int64) (degradeDocument, *string, error) {
	var d degradeDocument
	if s == nil || s.ctx.Err() != nil {
		return d, nil, ErrGroupDegradeUnavailable
	}
	g, err := s.groups.GetByIDLite(ctx, id)
	if err != nil {
		return d, nil, err
	}
	if g == nil || g.ID != id {
		return d, nil, ErrGroupNotFound
	}
	if g.Platform != PlatformOpenAI || g.Status != StatusActive {
		return d, nil, infraerrors.BadRequest("GROUP_DEGRADE_UNSUPPORTED", "仅支持启用中的 OpenAI 分组")
	}
	raw, err := s.settings.GetValue(ctx, GroupDegradePrefix+strconv.FormatInt(id, 10))
	if errors.Is(err, ErrSettingNotFound) {
		d.Policy.Mode = "quick"
		d.Policy.ConfirmRounds = 2
		return d, nil, nil
	}
	if err != nil || json.Unmarshal([]byte(raw), &d) != nil || d.Policy.Revision <= 0 || !d.Policy.valid() || !d.Policy.ValidReassignment(id) {
		return d, nil, ErrGroupDegradeUnavailable
	}
	return d, &raw, nil
}

// Missing on older policies. An unsupported value must never size a worker pool.
func (p GroupDegradePolicy) accountLimit() int {
	switch p.AccountConcurrency {
	case 0, 4:
		return 4
	case 8, 16, 32:
		return p.AccountConcurrency
	default:
		return 0
	}
}

// Keep the old wire representation for existing policies. An older server
// must reject a new selection rather than silently run only part of it.
func (p GroupDegradePolicy) selectedChecks() []string {
	if p.accountLimit() == 0 || !p.validProfiles() {
		return nil
	}
	// A conditional follow-up to a quick check is not an independent answer check.
	if p.AnswerRetryOnce && p.Mode != groupCheckAnswer && p.Mode != "both" && !slices.Contains(p.Checks, groupCheckAnswer) {
		return nil
	}
	if p.KnowledgeDateRetries < 0 || p.KnowledgeDateRetries > maxKnowledgeDateRetries ||
		(p.KnowledgeDateRetries > 0 && !slices.Contains(p.Checks, groupCheckKnowledgeDate)) {
		return nil
	}
	if p.Mode != "custom" && p.Mode != "profiled" {
		if len(p.Checks) != 0 || p.AnswerQuestion != "" || (p.VerifyAnswer && p.Mode != groupCheckQuick) {
			return nil
		}
		switch p.Mode {
		case groupCheckQuick, groupCheckAnswer:
			return []string{p.Mode}
		case "both":
			return []string{groupCheckQuick, groupCheckAnswer}
		default:
			return nil
		}
	}
	if len(p.Checks) == 0 || len(p.Checks) > 4 {
		return nil
	}
	if p.VerifyAnswer && (p.Mode != "profiled" || len(p.Checks) != 1 || p.Checks[0] != groupCheckQuick) {
		return nil
	}
	if p.AnswerQuestion != "" {
		if (p.AnswerQuestion != groupQuestionArithmetic && p.AnswerQuestion != groupQuestionBag) ||
			!slices.Contains(p.Checks, groupCheckAnswer) {
			return nil
		}
	} else if p.Mode == "custom" && !p.AnswerRetryOnce && !slices.Contains(p.Checks, groupCheckKnowledgeDate) && !slices.Contains(p.Checks, groupCheckDingdong) {
		return nil
	}
	ordered := make([]string, 0, len(p.Checks))
	for _, key := range []string{groupCheckQuick, groupCheckAnswer, groupCheckKnowledgeDate, groupCheckDingdong} {
		if slices.Contains(p.Checks, key) {
			ordered = append(ordered, key)
		}
	}
	if len(ordered) != len(p.Checks) { // duplicate or unknown check
		return nil
	}
	return ordered
}

func (p GroupDegradePolicy) valid() bool {
	return p.validRecheck() && len(p.selectedChecks()) > 0 && p.ConfirmRounds >= 1 && p.ConfirmRounds <= 10 &&
		p.IntervalMinutes >= 0 && p.IntervalMinutes <= 1440 && p.Revision >= 0 && p.Revision <= maxDegradeRevision
}

// A non-empty list selects reassignment. Older policies have no list.
func (p GroupDegradePolicy) ValidReassignment(source int64) bool {
	if p.EnableSyncOnReassign && len(p.ReassignGroupIDs) == 0 {
		return false
	}
	if len(p.ReassignGroupIDs) > 50 || (p.AutoPause && len(p.ReassignGroupIDs) > 0) {
		return false
	}
	seen := map[int64]bool{source: true}
	for _, id := range p.ReassignGroupIDs {
		if id <= 0 || id > maxDegradeRevision || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func (s *GroupDegradeService) validateTargets(ctx context.Context, id int64, p GroupDegradePolicy) error {
	if !p.ValidReassignment(id) {
		return ErrGroupDegradeTargets
	}
	if len(p.ReassignGroupIDs) == 0 {
		return nil
	}
	active, err := s.groups.ListActiveByPlatform(ctx, PlatformOpenAI)
	if err != nil {
		return ErrGroupDegradeUnavailable.WithCause(err)
	}
	live := make(map[int64]bool, len(active))
	for _, g := range active {
		live[g.ID] = g.Status == StatusActive && g.Platform == PlatformOpenAI
	}
	for _, target := range p.ReassignGroupIDs {
		if !live[target] {
			return ErrGroupDegradeTargets
		}
	}
	return s.checkReassignmentCycle(ctx, id, p)
}

// Repeat the cycle check at run time: two distinct policies may have been
// saved simultaneously on different nodes.
func (s *GroupDegradeService) checkReassignmentCycle(ctx context.Context, source int64, p GroupDegradePolicy) error {
	if !p.Enabled || len(p.ReassignGroupIDs) == 0 {
		return nil
	}
	rows, err := s.settings.ListGroupDegradeSettings(ctx)
	if err != nil {
		return ErrGroupDegradeUnavailable.WithCause(err)
	}
	seen := make(map[int64]bool)
	queue := append([]int64(nil), p.ReassignGroupIDs...)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if id == source {
			return infraerrors.BadRequest("GROUP_DEGRADE_CYCLE", "自动转组不能形成循环，请更换目标分组")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		var d struct {
			Policy GroupDegradePolicy `json:"policy"`
		}
		raw, ok := rows[GroupDegradePrefix+strconv.FormatInt(id, 10)]
		if ok && json.Unmarshal([]byte(raw), &d) == nil && d.Policy.Enabled {
			queue = append(queue, d.Policy.ReassignGroupIDs...)
		}
	}
	return nil
}

func (s *GroupDegradeService) save(ctx context.Context, id int64, prev *string, d degradeDocument) error {
	data, err := json.Marshal(d)
	if err != nil {
		return ErrGroupDegradeUnavailable
	}
	ok, err := s.accounts.CompareAndSwapGroupDegradeSetting(ctx, id, prev, string(data))
	if err != nil {
		return ErrGroupDegradeUnavailable.WithCause(err)
	}
	if !ok {
		return ErrGroupDegradeStale
	}
	return nil
}

func (s *GroupDegradeService) state(ctx context.Context, id int64, d degradeDocument) (*GroupDegradeState, error) {
	counts, err := s.accounts.GroupDegradeInterceptionStats(ctx, id)
	if err != nil {
		return nil, ErrGroupDegradeUnavailable.WithCause(err)
	}
	st := GroupDegradeStatus{Running: d.running(time.Now()), NextRunAt: d.NextRunAt, LastRun: d.LastRun, LastError: d.LastError}
	st.NextRecheckAt, st.LastRecheck = d.NextRecheckAt, d.LastRecheck
	if !st.Running && d.RunID != "" {
		st.LastError = "上次任务已中断，请重新检测"
	}
	return &GroupDegradeState{Policy: d.Policy, Status: st, InterceptionStats: counts}, nil
}

func (s *GroupDegradeService) Get(ctx context.Context, id int64) (*GroupDegradeState, error) {
	d, _, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.state(ctx, id, d)
}

func (s *GroupDegradeService) Update(ctx context.Context, id int64, p GroupDegradePolicy) (*GroupDegradeState, error) {
	if !p.validProfiles() {
		return nil, infraerrors.BadRequest("GROUP_DEGRADE_PROFILE", "请检查已选答题项的模型名称和推理档位，快检使用固定配置")
	}
	if !p.validRecheck() {
		return nil, infraerrors.BadRequest("GROUP_DEGRADE_RECHECK", "暂停复检仅支持自动暂停，间隔为 1–1440 分钟，0 表示关闭")
	}
	if !p.valid() || p.Revision >= maxDegradeRevision {
		return nil, errDegradeInvalid
	}
	if p.Mode == "custom" || p.Mode == "profiled" {
		p.Checks = p.selectedChecks()
	}
	d, prev, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	if p.Revision != d.Policy.Revision {
		return nil, ErrGroupDegradeStale
	}
	if err := s.validateTargets(ctx, id, p); err != nil {
		return nil, err
	}
	p.Revision++
	old := d
	now := time.Now().UTC()
	if old.Trigger == recoveryTrigger && old.running(now) {
		return nil, errDegradeRunning
	}
	d = degradeDocument{Policy: p, LastRun: old.LastRun, Recovery: old.Recovery}
	d.reschedule(now)
	d.configureRecheck(old, now)
	if err = s.save(ctx, id, prev, d); err != nil {
		return nil, err
	}
	return s.state(ctx, id, d)
}

func (s *GroupDegradeService) Run(ctx context.Context, id, revision int64, includePaused bool) (*GroupDegradeState, error) {
	d, err := s.start(ctx, id, revision, includePaused, "manual")
	if err != nil {
		return nil, err
	}
	return s.state(ctx, id, d)
}

func (s *GroupDegradeService) start(ctx context.Context, id, revision int64, includePaused bool, trigger string) (degradeDocument, error) {
	d, prev, err := s.load(ctx, id)
	if err != nil {
		return d, err
	}
	if !d.Policy.Enabled {
		return d, infraerrors.BadRequest("GROUP_DEGRADE_DISABLED", "请先启用并保存检测设置")
	}
	if err := s.checkReassignmentCycle(ctx, id, d.Policy); err != nil {
		return d, err
	}
	now := time.Now().UTC()
	if d.RunID != "" && !d.running(now) {
		if d.Trigger != groupDegradeRecheck && d.Trigger != recoveryTrigger {
			d.Streaks = nil
		}
		// An interrupted run may have committed pauses without saving its
		// summary. A manual/scheduled run taking over must not lose that scan.
		if trigger != groupDegradeRecheck && d.Policy.rechecking() {
			d.NextRecheckAt = &now
		}
	}
	if d.Policy.Revision != revision || (trigger == "scheduled" && !d.due(now)) || (trigger == groupDegradeRecheck && !d.recheckDue(now)) {
		return d, ErrGroupDegradeStale
	}
	if d.running(now) {
		return d, errDegradeRunning
	}
	return s.claimRun(ctx, id, d, prev, trigger, func(owned degradeDocument) { s.run(id, owned, includePaused) })
}

func (s *GroupDegradeService) claimRun(ctx context.Context, id int64, d degradeDocument, prev *string, trigger string, run func(degradeDocument)) (degradeDocument, error) {
	now := time.Now().UTC()
	select {
	case s.slots <- struct{}{}:
	default:
		return d, infraerrors.New(409, "GROUP_DEGRADE_BUSY", "检测任务已满，请稍后重试")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		<-s.slots
		return d, ErrGroupDegradeUnavailable
	}
	d.Trigger, d.StartedAt, d.LastError = trigger, &now, ""
	d.RunID, d.LeaseUntil = uuid.NewString(), now.Add(groupDegradeLease).Unix()
	if err := s.save(ctx, id, prev, d); err != nil {
		<-s.slots
		return d, err
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() { <-s.slots }()
		run(d)
	}()
	return d, nil
}

func (s *GroupDegradeService) persistRun(ctx context.Context, id int64, run string, summary *GroupDegradeSummary, lastErr string) error {
	d, prev, err := s.load(ctx, id)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if d.RunID != run || !d.running(now) {
		return ErrGroupDegradeStale
	}
	if summary == nil && lastErr == "" {
		d.LeaseUntil = now.Add(groupDegradeLease).Unix()
	} else {
		d.RunID, d.LeaseUntil, d.LastError = "", 0, lastErr
		d.finishRun(summary, now)
	}
	return s.save(ctx, id, prev, d)
}

func (s *GroupDegradeService) run(id int64, d degradeDocument, includePaused bool) {
	ctx, finish := s.watchLease(id, d.RunID)
	summary, err := s.check(ctx, id, d, includePaused)
	finish()
	s.finishCheck(id, d.RunID, summary, err)
}

func (s *GroupDegradeService) watchLease(id int64, runID string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(s.ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTicker(20 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-timer.C:
				db, stop := context.WithTimeout(ctx, 5*time.Second)
				err := s.persistRun(db, id, runID, nil, "")
				stop()
				if err != nil {
					cancel()
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	return ctx, func() { cancel(); <-done }
}

func (s *GroupDegradeService) finishCheck(id int64, runID string, summary *GroupDegradeSummary, err error) {
	if s.ctx.Err() != nil {
		return
	}
	message := ""
	if err != nil {
		message = "检测未完成，请检查分组及账号状态"
	}
	db, stop := context.WithTimeout(s.ctx, 5*time.Second)
	defer stop()
	if err := s.persistRun(db, id, runID, summary, message); err != nil && !errors.Is(err, ErrGroupDegradeStale) {
		slog.Warn("group degradation result unavailable", "group_id", id)
	}
}

func degradeEligible(a *Account, includePaused bool) bool {
	if !a.IsOpenAIOAuth() || a.IsCredentialShadow() || a.IsOpenAIPersonalAccessToken() || a.IsOpenAIAgentIdentity() {
		return false
	}
	candidate := *a
	if includePaused {
		candidate.Schedulable = true
	}
	return candidate.IsSchedulable()
}

// Conditional retries remain inside their check, even in parallel mode.
func (s *GroupDegradeService) runCheck(ctx context.Context, a *Account, p GroupDegradePolicy, key string) (groupDegradeOutcome, bool) {
	if ctx.Err() != nil {
		return groupProbeUnknown("cancelled"), false
	}
	switch key {
	case groupCheckQuick:
		out := s.probe(ctx, a)
		if p.VerifyAnswer && out.verdict == groupDegradeDegraded && ctx.Err() == nil {
			// Legacy confirmation replaces the quick verdict.
			answer := s.verify(ctx, a, "", p.CheckProfile(groupCheckAnswer), false)
			answer.usedWS = out.usedWS
			return answer, true
		}
		return out, false
	case groupCheckAnswer:
		return s.verify(ctx, a, p.AnswerQuestion, p.CheckProfile(key), p.AnswerRetryOnce), true
	case groupCheckKnowledgeDate:
		return s.textProbe(ctx, a, key, p.CheckProfile(key), p.KnowledgeDateRetries), true
	case groupCheckDingdong:
		return s.textProbe(ctx, a, key, p.CheckProfile(key), 0), true
	default:
		return groupProbeUnknown("unknown_check"), false
	}
}

// One account occupies one worker until every selected check has finished.
// Keep the policy order for the verdict and messages, not completion order.
func (s *GroupDegradeService) checkAccount(ctx context.Context, a *Account, p GroupDegradePolicy, checks []string) (groupDegradeOutcome, bool) {
	if a == nil || len(checks) == 0 {
		return groupProbeUnknown("invalid_check"), false
	}
	results := make([]groupDegradeOutcome, len(checks))
	asked := make([]bool, len(checks))
	if p.ParallelChecks && len(checks) > 1 {
		ctx = context.WithValue(ctx, groupProbeBatchKey{}, &groupProbeBatch{accountID: a.ID})
		var wg sync.WaitGroup
		for i, key := range checks {
			wg.Go(func() {
				// Keep mutable account caches and top-level maps request-local.
				local := *a
				local.Credentials = maps.Clone(a.Credentials)
				local.Extra = maps.Clone(a.Extra)
				results[i], asked[i] = s.runCheck(ctx, &local, p, key)
			})
		}
		wg.Wait()
	} else {
		for i, key := range checks {
			results[i], asked[i] = s.runCheck(ctx, a, p, key)
			if ctx.Err() != nil {
				break
			}
		}
	}
	anyAsked := slices.Contains(asked, true)
	if ctx.Err() != nil {
		return groupProbeUnknown("cancelled"), anyAsked
	}
	if len(results) == 1 {
		return results[0], anyAsked
	}
	return combinedGroupDegradeOutcome(checks, results), anyAsked
}

func combinedGroupDegradeOutcome(checks []string, results []groupDegradeOutcome) groupDegradeOutcome {
	out := groupDegradeOutcome{method: "oauth_combined", verdict: groupDegradeNormal, reason: "checks_normal", message: "所选检测均通过"}
	if len(checks) == 2 && checks[0] == groupCheckQuick && checks[1] == groupCheckAnswer {
		out.method, out.reason, out.message = "oauth_minimal_and_answer", "both_normal", "快检和独立答题均通过"
	}
	labels := map[string]string{
		groupCheckQuick: "快检", groupCheckAnswer: "独立答题",
		groupCheckKnowledgeDate: "知识库日期", groupCheckDingdong: "叮咚鸡",
	}
	var failures []string
	for i, r := range results {
		out.usedWS = out.usedWS || r.usedWS
		switch r.verdict {
		case groupDegradeDegraded:
			if len(failures) == 0 {
				out.verdict, out.reason = groupDegradeDegraded, r.reason
			}
			failures = append(failures, labels[checks[i]]+"："+r.message)
		case groupDegradeNormal:
			continue
		default:
			if len(failures) == 0 {
				out.verdict, out.reason, out.message = groupDegradeInconclusive, "checks_uncertain", "部分检测未获得明确结果"
			}
		}
	}
	if len(failures) > 0 {
		out.message = strings.Join(failures, "；")
	}
	return out
}

func (s *GroupDegradeService) check(ctx context.Context, id int64, d degradeDocument, includePaused bool) (*GroupDegradeSummary, error) {
	checks := d.Policy.selectedChecks()
	if len(checks) == 0 {
		return nil, errDegradeInvalid
	}
	db, stop := context.WithTimeout(ctx, 15*time.Second)
	accounts, err := s.accounts.ListByGroup(db, id)
	stop()
	if err != nil {
		return nil, err
	}
	summary := &GroupDegradeSummary{nextStreaks: make(map[int64]degradeStreak), GroupID: id, Trigger: d.Trigger, StartedAt: *d.StartedAt, AutoPause: d.Policy.AutoPause, IncludePaused: includePaused, DegradedAccounts: []GroupDegradeItem{}}
	summary.ReassignGroupIDs = d.Policy.ReassignGroupIDs
	summary.EnableSyncOnReassign = d.Policy.EnableSyncOnReassign
	guard := GroupDegradeGuard{
		Revision: d.Policy.Revision, RunID: d.RunID, IncludePaused: includePaused,
		Recheck:          d.Trigger == groupDegradeRecheck,
		ReassignGroupIDs: d.Policy.ReassignGroupIDs, EnableSyncOnReassign: d.Policy.EnableSyncOnReassign,
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	workers := make(chan struct{}, d.Policy.accountLimit())
loop:
	for i := range accounts {
		a := &accounts[i]
		// Keep the source marker available to restore an automatic move
		// or pause. Regular probes cannot resume an owned pause.
		if GroupDegradePendingMove(a) {
			continue
		}
		if !guard.Recheck && !a.Schedulable {
			if m, ok := readDegradeMarker(a); ok && m.AutoPaused {
				continue
			}
		}
		eligible := degradeEligible(a, includePaused)
		if guard.Recheck {
			due, owned := GroupDegradeRecheckAt(a, id, d.RecheckEpoch, d.Policy)
			if !owned {
				continue
			}
			if due.After(*d.StartedAt) || !eligible {
				if !eligible && !due.After(*d.StartedAt) {
					due = time.Now().UTC().Add(d.Policy.recheckDelay())
				}
				mu.Lock()
				summary.nextRecheck = earlierRecheck(summary.nextRecheck, &due)
				mu.Unlock()
				continue
			}
		}
		if !eligible {
			continue
		}
		select {
		case workers <- struct{}{}:
		case <-ctx.Done():
			break loop
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-workers }()
			if ctx.Err() != nil {
				return
			}
			out, checked := s.checkAccount(ctx, a, d.Policy, checks)
			paused := false
			if ctx.Err() != nil {
				return
			}
			if guard.Recheck {
				verdict := s.applyRecheck(ctx, a, id, guard, out)
				mu.Lock()
				defer mu.Unlock()
				summary.Total++
				if checked {
					summary.AnswerChecks++
				}
				if out.usedWS {
					summary.WSFallbacks++
				}
				summary.recordRecheck(verdict, d.Policy)
				return
			}
			streak := d.Streaks[a.ID]
			epoch := a.GetExtraString("quya_degrade_resume_epoch")
			if streak.Resume != epoch {
				streak = degradeStreak{Resume: epoch}
			}
			if out.verdict == groupDegradeDegraded {
				streak.Count = min(streak.Count+1, d.Policy.ConfirmRounds)
			}
			pending := out.verdict == groupDegradeDegraded && streak.Count < d.Policy.ConfirmRounds
			move := out.verdict == groupDegradeDegraded && !pending && a.Schedulable && len(guard.ReassignGroupIDs) > 0
			moveFailed := false
			if out.verdict == groupDegradeNormal || (out.verdict == groupDegradeDegraded && !pending) {
				db, stop := context.WithTimeout(ctx, 5*time.Second)
				var err error
				paused, err = s.accounts.ApplyGroupDegradeResult(db, a, id, guard, GroupDegradeResult{Degraded: out.verdict == groupDegradeDegraded, Reason: out.reason, Message: out.message, Method: out.method})
				stop()
				if err != nil {
					moveFailed = move && !errors.Is(err, ErrGroupDegradeStale)
					if !moveFailed {
						out.verdict = groupDegradeInconclusive
					}
					if !errors.Is(err, ErrGroupDegradeStale) {
						slog.Warn("group degradation result not applied", "group_id", id, "account_id", a.ID)
					}
				}
			}
			mu.Lock()
			defer mu.Unlock()
			summary.Total++
			if checked {
				summary.AnswerChecks++
			}
			if out.usedWS {
				summary.WSFallbacks++
			}
			switch out.verdict {
			case groupDegradeNormal:
				summary.Normal++
			case groupDegradeDegraded:
				if !move || moveFailed {
					summary.nextStreaks[a.ID] = streak
				}
				if pending {
					summary.Pending++
					return
				}
				summary.Degraded++
				if moveFailed {
					summary.ReassignFailed++
				} else if move {
					summary.Reassigned++
				}
				if paused {
					summary.Paused++
					if d.Policy.rechecking() {
						next := time.Now().UTC().Add(d.Policy.recheckDelay())
						summary.nextRecheck = earlierRecheck(summary.nextRecheck, &next)
					}
				}
				if len(summary.DegradedAccounts) < 50 {
					summary.DegradedAccounts = append(summary.DegradedAccounts, GroupDegradeItem{AccountID: a.ID, AccountName: a.Name, Reason: out.reason, Message: out.message, Paused: paused, Reassigned: move && !moveFailed, ReassignFailed: moveFailed})
				}
			default:
				summary.Inconclusive++
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sort.Slice(summary.DegradedAccounts, func(i, j int) bool {
		return summary.DegradedAccounts[i].AccountID < summary.DegradedAccounts[j].AccountID
	})
	summary.FinishedAt = time.Now().UTC()
	summary.DurationMs = summary.FinishedAt.Sub(summary.StartedAt).Milliseconds()
	return summary, nil
}
