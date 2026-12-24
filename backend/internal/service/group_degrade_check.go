package service

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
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
)

var (
	ErrGroupDegradeStale       = infraerrors.New(409, "GROUP_DEGRADE_STALE", "检测策略、任务或账号已变化，请刷新后重试")
	ErrGroupDegradeUnavailable = infraerrors.New(503, "GROUP_DEGRADE_UNAVAILABLE", "分组检测暂不可用")
	errDegradeRunning          = infraerrors.New(409, "GROUP_DEGRADE_RUNNING", "该分组正在执行检测")
	errDegradeInvalid          = infraerrors.BadRequest("GROUP_DEGRADE_INVALID", "请检查检测模式、连续失败轮次（1–10）、间隔（0–1440 分钟）与版本")
)

type GroupDegradeGuard struct {
	Revision      int64
	RunID         string
	IncludePaused bool
}

type GroupDegradeResult struct {
	Degraded                bool
	Reason, Message, Method string
}

type GroupDegradeInterceptionStats struct {
	TotalAccounts int64 `json:"total_accounts"`
	TodayAccounts int64 `json:"today_accounts"`
}

type GroupDegradePolicy struct {
	Mode            string `json:"mode"`
	ConfirmRounds   int    `json:"confirm_rounds"`
	Enabled         bool   `json:"enabled"`
	IntervalMinutes int    `json:"interval_minutes"`
	AutoPause       bool   `json:"auto_pause"`
	VerifyAnswer    bool   `json:"verify_answer"`
	Revision        int64  `json:"revision"`
}

type GroupDegradeItem struct {
	AccountID   int64  `json:"account_id"`
	AccountName string `json:"account_name"`
	Reason      string `json:"reason"`
	Message     string `json:"message"`
	Paused      bool   `json:"paused"`
}

type GroupDegradeSummary struct {
	Pending          int `json:"pending"`
	nextStreaks      map[int64]degradeStreak
	GroupID          int64              `json:"group_id"`
	Trigger          string             `json:"trigger"`
	StartedAt        time.Time          `json:"started_at"`
	FinishedAt       time.Time          `json:"finished_at"`
	DurationMs       int64              `json:"duration_ms"`
	Total            int                `json:"total"`
	Normal           int                `json:"normal"`
	Degraded         int                `json:"degraded"`
	Paused           int                `json:"paused"`
	Inconclusive     int                `json:"inconclusive"`
	AnswerChecks     int                `json:"answer_checks"`
	WSFallbacks      int                `json:"ws_fallbacks"`
	AutoPause        bool               `json:"auto_pause"`
	IncludePaused    bool               `json:"include_paused"`
	DegradedAccounts []GroupDegradeItem `json:"degraded_accounts"`
}

type GroupDegradeStatus struct {
	Running   bool                 `json:"running"`
	NextRunAt *time.Time           `json:"next_run_at,omitempty"`
	LastRun   *GroupDegradeSummary `json:"last_run,omitempty"`
	LastError string               `json:"last_error,omitempty"`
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
	Streaks    map[int64]degradeStreak `json:"streaks,omitempty"`
	Policy     GroupDegradePolicy      `json:"policy"`
	Trigger    string                  `json:"trigger,omitempty"`
	StartedAt  *time.Time              `json:"started_at,omitempty"`
	RunID      string                  `json:"run_id,omitempty"`
	LeaseUntil int64                   `json:"lease_until,omitempty"`
	NextRunAt  *time.Time              `json:"next_run_at,omitempty"`
	LastRun    *GroupDegradeSummary    `json:"last_run,omitempty"`
	LastError  string                  `json:"last_error,omitempty"`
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
	accounts degradeAccountStore
	settings degradeSettings
	groups   GroupRepository
	verify   func(context.Context, *Account) groupDegradeOutcome
	probe    func(context.Context, *Account) groupDegradeOutcome
	ctx      context.Context
	cancel   context.CancelFunc
	slots    chan struct{}
	wg       sync.WaitGroup
	mu       sync.Mutex
}

func ProvideGroupDegradeService(repo AccountRepository, settings SettingRepository, groups GroupRepository, gateway *OpenAIGatewayService) *GroupDegradeService {
	accounts, ok := repo.(degradeAccountStore)
	store, has := settings.(degradeSettings)
	if !ok || !has || gateway == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &GroupDegradeService{accounts: accounts, settings: store, groups: groups, probe: gateway.probeGroupDegrade, verify: gateway.verifyGroupDegrade, ctx: ctx, cancel: cancel, slots: make(chan struct{}, 2)}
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
		if err != nil || id <= 0 || json.Unmarshal([]byte(raw), &d) != nil || !d.due(time.Now()) {
			continue
		}
		_, err = s.start(ctx, id, d.Policy.Revision, false, "scheduled")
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
	if err != nil || json.Unmarshal([]byte(raw), &d) != nil || d.Policy.Revision <= 0 || !d.Policy.valid() {
		return d, nil, ErrGroupDegradeUnavailable
	}
	return d, &raw, nil
}

func (p GroupDegradePolicy) valid() bool {
	return (p.Mode == "quick" || (p.Mode == "answer" && !p.VerifyAnswer)) && p.ConfirmRounds >= 1 && p.ConfirmRounds <= 10 &&
		p.IntervalMinutes >= 0 && p.IntervalMinutes <= 1440 && p.Revision >= 0 && p.Revision <= maxDegradeRevision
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
	if !p.valid() || p.Revision >= maxDegradeRevision {
		return nil, errDegradeInvalid
	}
	d, prev, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	if p.Revision != d.Policy.Revision {
		return nil, ErrGroupDegradeStale
	}
	p.Revision++
	d = degradeDocument{Policy: p, LastRun: d.LastRun}
	d.reschedule(time.Now().UTC())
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
	now := time.Now().UTC()
	if d.RunID != "" && !d.running(now) {
		d.Streaks = nil
	}
	if d.Policy.Revision != revision || (trigger == "scheduled" && !d.due(now)) {
		return d, ErrGroupDegradeStale
	}
	if d.running(now) {
		return d, errDegradeRunning
	}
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
	if err = s.save(ctx, id, prev, d); err != nil {
		<-s.slots
		return d, err
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() { <-s.slots }()
		s.run(id, d, includePaused)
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
		d.Streaks = nil
		if summary != nil {
			d.LastRun = summary
			d.Streaks = summary.nextStreaks
		}
		d.reschedule(now)
	}
	return s.save(ctx, id, prev, d)
}

func (s *GroupDegradeService) run(id int64, d degradeDocument, includePaused bool) {
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTicker(20 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-timer.C:
				db, stop := context.WithTimeout(ctx, 5*time.Second)
				err := s.persistRun(db, id, d.RunID, nil, "")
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
	summary, err := s.check(ctx, id, d, includePaused)
	cancel()
	<-done
	if s.ctx.Err() != nil {
		return
	}
	message := ""
	if err != nil {
		message = "检测未完成，请检查分组及账号状态"
	}
	db, stop := context.WithTimeout(s.ctx, 5*time.Second)
	defer stop()
	if err := s.persistRun(db, id, d.RunID, summary, message); err != nil && !errors.Is(err, ErrGroupDegradeStale) {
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

func (s *GroupDegradeService) check(ctx context.Context, id int64, d degradeDocument, includePaused bool) (*GroupDegradeSummary, error) {
	db, stop := context.WithTimeout(ctx, 15*time.Second)
	accounts, err := s.accounts.ListByGroup(db, id)
	stop()
	if err != nil {
		return nil, err
	}
	summary := &GroupDegradeSummary{nextStreaks: make(map[int64]degradeStreak), GroupID: id, Trigger: d.Trigger, StartedAt: *d.StartedAt, AutoPause: d.Policy.AutoPause, IncludePaused: includePaused, DegradedAccounts: []GroupDegradeItem{}}
	guard := GroupDegradeGuard{Revision: d.Policy.Revision, RunID: d.RunID, IncludePaused: includePaused}
	var mu sync.Mutex
	var wg sync.WaitGroup
	workers := make(chan struct{}, 4)
loop:
	for i := range accounts {
		a := &accounts[i]
		if !degradeEligible(a, includePaused) {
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
			var out groupDegradeOutcome
			checked := d.Policy.Mode == "answer"
			if !checked {
				out = s.probe(ctx, a)
				checked = out.verdict == groupDegradeDegraded && d.Policy.VerifyAnswer && ctx.Err() == nil
			}
			if checked {
				fallback := out.usedWS
				out = s.verify(ctx, a)
				out.usedWS = fallback
			}
			paused := false
			if ctx.Err() != nil {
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
			if out.verdict == groupDegradeNormal || (out.verdict == groupDegradeDegraded && !pending) {
				db, stop := context.WithTimeout(ctx, 5*time.Second)
				var err error
				paused, err = s.accounts.ApplyGroupDegradeResult(db, a, id, guard, GroupDegradeResult{Degraded: out.verdict == groupDegradeDegraded, Reason: out.reason, Message: out.message, Method: out.method})
				stop()
				if err != nil {
					out.verdict = groupDegradeInconclusive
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
				summary.nextStreaks[a.ID] = streak
				if pending {
					summary.Pending++
					return
				}
				summary.Degraded++
				if paused {
					summary.Paused++
				}
				if len(summary.DegradedAccounts) < 50 {
					summary.DegradedAccounts = append(summary.DegradedAccounts, GroupDegradeItem{AccountID: a.ID, AccountName: a.Name, Reason: out.reason, Message: out.message, Paused: paused})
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
