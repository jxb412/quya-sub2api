package service

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/alitto/pond/v2"
)

const (
	usageNotificationWorkers   = 4
	usageNotificationQueueSize = 128
	usageNotificationTimeout   = 30 * time.Second
)

// Notification work is best effort and must not create an unbounded queue or
// compete with committed-charge persistence for usage workers. A task includes
// both settings reads and email delivery, including all quota dimensions.
type usageNotificationWorker struct {
	pool        pond.Pool
	ctx         context.Context
	cancel      context.CancelFunc
	stopOnce    sync.Once
	dropped     atomic.Uint64
	lastDropLog atomic.Int64
}

func newUsageNotificationWorker() *usageNotificationWorker {
	ctx, cancel := context.WithCancel(context.Background())
	return &usageNotificationWorker{
		pool:   pond.NewPool(usageNotificationWorkers, pond.WithQueueSize(usageNotificationQueueSize)),
		ctx:    ctx,
		cancel: cancel,
	}
}

func (w *usageNotificationWorker) submit(task func(context.Context)) bool {
	if w == nil || task == nil {
		return false
	}
	_, accepted := w.pool.TrySubmit(func() {
		if w.ctx.Err() != nil {
			return
		}
		ctx, cancel := context.WithTimeout(w.ctx, usageNotificationTimeout)
		defer cancel()
		defer func() {
			if recovered := recover(); recovered != nil {
				slog.Error("panic in usage notification", "recover", recovered)
			}
		}()
		task(ctx)
	})
	if !accepted {
		count := w.dropped.Add(1)
		now := time.Now().UnixNano()
		last := w.lastDropLog.Load()
		if now-last >= int64(5*time.Second) && w.lastDropLog.CompareAndSwap(last, now) {
			slog.Warn("usage notification queue unavailable; notification skipped", "dropped_total", count)
		}
	}
	return accepted
}

func (w *usageNotificationWorker) stop() {
	if w == nil {
		return
	}
	w.stopOnce.Do(func() {
		// Cancel settings reads and discard queued notifications during shutdown.
		// Active SMTP calls also have their own dial and I/O deadlines.
		w.cancel()
		w.pool.StopAndWait()
	})
}

// balanceNotificationParams uses the preferences at settlement, which may
// differ from the request's auth snapshot. Never mutate the cached user.
func (s *BalanceNotifyService) balanceNotificationParams(p *postUsageBillingParams, result *UsageBillingApplyResult) *postUsageBillingParams {
	if p.IsSubscriptionBill || p.Cost.ActualCost <= 0 || p.User == nil {
		return nil
	}
	if result == nil || result.BalanceNotify == nil {
		if s.canNotifyBalance(p.User) {
			return p
		}
		return nil
	}
	snapshot := result.BalanceNotify
	if !snapshot.Candidate || s.userRepo == nil {
		return nil
	}
	if threshold := snapshot.FixedThreshold; threshold != nil {
		before, after := resolveBalanceTransition(p, result)
		if !crossedDownward(before, after, *threshold) {
			return nil
		}
	}
	user := *p.User
	user.BalanceNotifyEnabled = true
	user.BalanceNotifyThresholdType = thresholdTypeFixed
	user.BalanceNotifyThreshold = snapshot.FixedThreshold
	if !s.canNotifyBalance(&user) {
		return nil
	}
	params := *p
	params.User = &user
	return &params
}

func (s *BalanceNotifyService) submitUsageNotifications(p *postUsageBillingParams, deps *billingDeps, result *UsageBillingApplyResult) {
	if s == nil || s.usageNotifications == nil || p == nil || p.Cost == nil {
		return
	}
	balanceParams := s.balanceNotificationParams(p, result)
	quotaEnabled := p.Cost.TotalCost > 0 && p.Account != nil && p.Account.SupportsAccountQuota() && p.Account.HasAnyQuotaLimit()
	if balanceParams == nil && !quotaEnabled {
		return
	}
	s.usageNotifications.submit(func(ctx context.Context) {
		if balanceParams != nil {
			notifyBalanceLow(ctx, balanceParams, deps, result)
		}
		if quotaEnabled && ctx.Err() == nil {
			notifyAccountQuota(ctx, p, deps, result)
		}
	})
}

// Stop cancels notification work and waits for the bounded workers to exit.
// Billing persistence belongs to usage tasks and is never dropped here.
func (s *BalanceNotifyService) Stop() {
	if s != nil {
		s.usageNotifications.stop()
	}
}
