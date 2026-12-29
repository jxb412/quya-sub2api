package service

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/google/uuid"
)

const groupDegradeRecheck = "recheck"

func (p GroupDegradePolicy) validRecheck() bool {
	return p.RecheckMinutes == 0 || (p.AutoPause && len(p.ReassignGroupIDs) == 0 && p.RecheckMinutes >= 1 && p.RecheckMinutes <= 1440)
}

func (p GroupDegradePolicy) rechecking() bool {
	return p.Enabled && p.RecheckMinutes > 0 && p.validRecheck()
}

func (p GroupDegradePolicy) recheckDelay() time.Duration {
	return time.Duration(p.RecheckMinutes) * time.Minute
}

// The UI omits default profiles, even when the API saved them explicitly.
// Compare the checks that will run, including a quick probe's optional follow-up.
func (p GroupDegradePolicy) sameProbes(prev GroupDegradePolicy) bool {
	checks := p.selectedChecks()
	if len(checks) == 0 || !slices.Equal(checks, prev.selectedChecks()) ||
		p.VerifyAnswer != prev.VerifyAnswer || p.AnswerQuestion != prev.AnswerQuestion ||
		p.AnswerRetryOnce != prev.AnswerRetryOnce || p.KnowledgeDateRetries != prev.KnowledgeDateRetries {
		return false
	}
	if p.VerifyAnswer {
		checks = append(checks, groupCheckAnswer)
	}
	for _, key := range checks {
		if p.CheckProfile(key) != prev.CheckProfile(key) {
			return false
		}
	}
	return true
}

// Epoch identifies a continuous opt-in, not a policy revision. Changing the
// interval preserves owned pauses; disabling and re-enabling never adopts them.
func (d *degradeDocument) configureRecheck(old degradeDocument, now time.Time) {
	d.LastRecheck = old.LastRecheck
	// Changing only the pause timer or execution limits must not restart the
	// regular schedule or drop another account's pending confirmation.
	p, prev := d.Policy, old.Policy
	executionChanged := p.AccountConcurrency != prev.AccountConcurrency || p.ParallelChecks != prev.ParallelChecks
	if (p.RecheckMinutes != prev.RecheckMinutes || executionChanged) && p.Enabled && prev.Enabled &&
		p.AutoPause == prev.AutoPause && p.EnableSyncOnReassign == prev.EnableSyncOnReassign &&
		slices.Equal(p.ReassignGroupIDs, prev.ReassignGroupIDs) &&
		p.IntervalMinutes == prev.IntervalMinutes && p.ConfirmRounds == prev.ConfirmRounds &&
		p.sameProbes(prev) &&
		(old.RunID == "" || old.Trigger == groupDegradeRecheck) {
		d.NextRunAt, d.Streaks = old.NextRunAt, old.Streaks
	}
	if !d.Policy.rechecking() {
		return
	}
	if !old.Policy.rechecking() || old.RecheckEpoch == "" {
		d.RecheckEpoch = uuid.NewString()
		return
	}
	d.RecheckEpoch = old.RecheckEpoch
	d.NextRecheckAt = old.NextRecheckAt
	if old.RunID != "" || (d.NextRecheckAt != nil && d.Policy.RecheckMinutes != old.Policy.RecheckMinutes) {
		// Rescan persisted markers. A rescan cannot probe a not-yet-due account.
		d.NextRecheckAt = &now
	}
}

func (d *degradeDocument) recheckDue(now time.Time) bool {
	if !d.Policy.rechecking() || d.RecheckEpoch == "" || d.running(now) {
		return false
	}
	// A crashed manual run may have committed a pause before saving its summary.
	return d.RunID != "" || (d.NextRecheckAt != nil && !now.Before(*d.NextRecheckAt))
}

func earlierRecheck(a, b *time.Time) *time.Time {
	if b != nil && (a == nil || b.Before(*a)) {
		return b
	}
	return a
}

// GroupDegradeRecheckAt also runs in the write transaction, after verifying
// the marker still matches the snapshot read before the probe.
func GroupDegradeRecheckAt(a *Account, id int64, epoch string, p GroupDegradePolicy) (time.Time, bool) {
	if a == nil || a.Schedulable || !p.rechecking() || epoch == "" {
		return time.Time{}, false
	}
	var m struct {
		GroupID    int64     `json:"group_id"`
		Degraded   bool      `json:"degraded"`
		AutoPaused bool      `json:"auto_paused"`
		Epoch      string    `json:"recheck_epoch"`
		Since      time.Time `json:"recheck_since"`
	}
	raw, err := json.Marshal(a.Extra["fast_degrade_check"])
	if err != nil || json.Unmarshal(raw, &m) != nil || m.GroupID != id || !m.Degraded || !m.AutoPaused || m.Epoch != epoch || m.Since.IsZero() {
		return time.Time{}, false
	}
	return m.Since.Add(p.recheckDelay()), true
}

func (d *degradeDocument) finishRun(summary *GroupDegradeSummary, now time.Time) {
	if d.Trigger == groupDegradeRecheck {
		if summary != nil {
			d.NextRecheckAt = summary.nextRecheck
			if summary.Total > 0 {
				d.LastRecheck = summary
			}
		} else {
			next := now.Add(d.Policy.recheckDelay())
			d.NextRecheckAt = &next
		}
		return
	}
	d.Streaks = nil
	if summary != nil {
		d.LastRun = summary
		d.Streaks = summary.nextStreaks
		d.NextRecheckAt = earlierRecheck(d.NextRecheckAt, summary.nextRecheck)
	} else if d.Policy.rechecking() {
		next := now.Add(d.Policy.recheckDelay())
		d.NextRecheckAt = earlierRecheck(d.NextRecheckAt, &next)
	}
	d.reschedule(now)
}

func (s *GroupDegradeService) applyRecheck(ctx context.Context, a *Account, id int64, guard GroupDegradeGuard, out groupDegradeOutcome) string {
	db, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	result := GroupDegradeResult{
		Degraded:     out.verdict == groupDegradeDegraded,
		Inconclusive: out.verdict != groupDegradeNormal && out.verdict != groupDegradeDegraded,
		Reason:       out.reason, Message: out.message, Method: out.method,
	}
	if _, err := s.accounts.ApplyGroupDegradeResult(db, a, id, guard, result); err != nil || result.Inconclusive {
		return groupDegradeInconclusive
	}
	return out.verdict
}

func (summary *GroupDegradeSummary) recordRecheck(verdict string, p GroupDegradePolicy) {
	if verdict == groupDegradeNormal {
		summary.Normal++
		summary.Resumed++
		return
	}
	if verdict == groupDegradeDegraded {
		summary.Degraded++
	} else {
		summary.Inconclusive++
	}
	summary.Waiting++
	next := time.Now().UTC().Add(p.recheckDelay())
	summary.nextRecheck = earlierRecheck(summary.nextRecheck, &next)
}
