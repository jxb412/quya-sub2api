package service

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestUsageNotificationsBoundWorkAndCancelOnStop(t *testing.T) {
	w := newUsageNotificationWorker()
	t.Cleanup(w.stop)
	started := make(chan context.Context, usageNotificationWorkers)
	var running, queuedRan atomic.Int64
	for range usageNotificationWorkers {
		require.True(t, w.submit(func(ctx context.Context) {
			running.Add(1)
			defer running.Add(-1)
			started <- ctx
			<-ctx.Done()
		}))
	}
	for range usageNotificationWorkers {
		select {
		case ctx := <-started:
			deadline, ok := ctx.Deadline()
			require.True(t, ok)
			require.InDelta(t, usageNotificationTimeout.Seconds(), time.Until(deadline).Seconds(), 2)
		case <-time.After(2 * time.Second):
			t.Fatal("notification worker did not start")
		}
	}
	for range usageNotificationQueueSize {
		require.True(t, w.submit(func(context.Context) { queuedRan.Add(1) }))
	}
	require.False(t, w.submit(func(context.Context) { queuedRan.Add(1) }))
	require.Equal(t, int64(usageNotificationWorkers), running.Load())
	require.Equal(t, uint64(1), w.dropped.Load())

	w.stop()
	w.stop()
	require.Zero(t, running.Load())
	require.Zero(t, queuedRan.Load(), "shutdown must not start queued settings reads or email deliveries")
	require.False(t, w.submit(func(context.Context) { t.Error("stopped worker accepted work") }))
}

type notificationCancellationSettings struct {
	SettingRepository
	started chan context.Context
}

func (s *notificationCancellationSettings) GetMultiple(ctx context.Context, _ []string) (map[string]string, error) {
	s.started <- ctx
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestBalanceNotifyStopCancelsSettingsReads(t *testing.T) {
	settings := &notificationCancellationSettings{started: make(chan context.Context, 1)}
	s := NewBalanceNotifyService(NewEmailService(settings, nil), settings, nil)
	t.Cleanup(s.Stop)
	s.submitUsageNotifications(&postUsageBillingParams{
		Cost: &CostBreakdown{ActualCost: 1},
		User: &User{ID: 1, BalanceNotifyEnabled: true},
	}, &billingDeps{balanceNotifyService: s}, nil)
	select {
	case ctx := <-settings.started:
		_, ok := ctx.Deadline()
		require.True(t, ok)
	case <-time.After(2 * time.Second):
		t.Fatal("notification settings read did not start")
	}
	s.Stop()
}

type notificationUserLookup struct {
	UserRepository
	ids chan int64
}

func (r *notificationUserLookup) GetByID(_ context.Context, id int64) (*User, error) {
	r.ids <- id
	// This test ends at the authoritative recheck; do not deliver mail.
	return &User{ID: id, Status: StatusActive, BalanceNotifyEnabled: false}, nil
}

func TestUsageNotificationsHonorMidRequestOptInAndThresholdChange(t *testing.T) {
	settings := &notificationCancellationSettings{started: make(chan context.Context, 1)}
	s := NewBalanceNotifyService(NewEmailService(settings, nil), settings, nil)
	t.Cleanup(s.Stop)
	lookup := &notificationUserLookup{ids: make(chan int64, 1)}
	s.userRepo = lookup
	stale, fixed, after := 50.0, 10.0, 9.0
	cached := &User{ID: 14, BalanceNotifyThresholdType: thresholdTypePercentage, BalanceNotifyThreshold: &stale, TotalRecharged: 200}
	p := &postUsageBillingParams{User: cached, Cost: &CostBreakdown{ActualCost: 1}}
	result := &UsageBillingApplyResult{Applied: true, NewBalance: &after,
		BalanceNotify: &UsageBalanceNotifySnapshot{Candidate: true, FixedThreshold: &fixed}}
	s.submitUsageNotifications(p, &billingDeps{balanceNotifyService: s}, result)
	select {
	case id := <-lookup.ids:
		require.Equal(t, cached.ID, id)
	case <-time.After(2 * time.Second):
		t.Fatal("settled 10 → 9 crossing did not reach the current user check")
	}
	require.Same(t, cached, p.User)
	require.False(t, cached.BalanceNotifyEnabled)
	require.Equal(t, thresholdTypePercentage, cached.BalanceNotifyThresholdType)
	require.Same(t, &stale, cached.BalanceNotifyThreshold)
}

func TestUsageNotificationsFilterBeforeQueueing(t *testing.T) {
	settings := &notificationCancellationSettings{}
	s := NewBalanceNotifyService(NewEmailService(settings, nil), settings, nil)
	t.Cleanup(s.Stop)
	s.userRepo = &notificationUserLookup{}
	threshold := 10.0
	p := &postUsageBillingParams{
		User: &User{ID: 14, BalanceNotifyEnabled: true, BalanceNotifyThreshold: &threshold},
		Cost: &CostBreakdown{ActualCost: 1},
	}
	after := 9.0
	result := &UsageBillingApplyResult{Applied: true, NewBalance: &after}
	require.Same(t, p, s.balanceNotificationParams(p, result), "legacy result")
	result.BalanceNotify = &UsageBalanceNotifySnapshot{FixedThreshold: &threshold}
	require.Nil(t, s.balanceNotificationParams(p, result), "disabled during request")
	result.BalanceNotify.Candidate = true
	after = 10
	require.Nil(t, s.balanceNotificationParams(p, result), "equal is not below")
	after = 8
	require.Nil(t, s.balanceNotificationParams(p, result), "already below")
	result.BalanceNotify.FixedThreshold = nil
	candidate := s.balanceNotificationParams(p, result)
	require.NotNil(t, candidate)
	require.Nil(t, candidate.User.BalanceNotifyThreshold, "global/percentage threshold needs a fresh read")
	require.NotNil(t, p.User.BalanceNotifyThreshold)
	p.IsSubscriptionBill = true
	require.Nil(t, s.balanceNotificationParams(p, result))
}
