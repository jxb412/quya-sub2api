package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGroupDegradePostgresRecheckDisabled(t *testing.T) {
	db, r, guard := groupDegradePostgres(t)
	_, err := db.Exec(manualDegradeFixture)
	require.NoError(t, err)
	guard.IncludePaused = true
	// The current rule has no recheck grant. A manual probe may refresh the
	// diagnosis in the original group, but must not restore scheduling.
	_, err = r.ApplyGroupDegradeResult(t.Context(), groupDegradeSnapshot(t, db, 1), 20, guard, service.GroupDegradeResult{})
	require.NoError(t, err)
	after := groupDegradeSnapshot(t, db, 1)
	require.False(t, after.Schedulable)
	m, ok := after.Extra[groupDegradeMarker].(map[string]any)
	require.True(t, ok)
	require.Equal(t, false, m["degraded"])
	require.NotContains(t, m, "recheck_epoch")
}

func TestGroupDegradePostgresRecheckLifecycle(t *testing.T) {
	db, r, guard := groupDegradePostgres(t)
	ctx := t.Context()
	exec := func(q string) {
		t.Helper()
		_, err := db.Exec(q)
		require.NoError(t, err)
	}
	snapshot := func() *service.Account { return groupDegradeSnapshot(t, db, 1) }
	marker := func() map[string]any {
		t.Helper()
		m, ok := snapshot().Extra[groupDegradeMarker].(map[string]any)
		require.True(t, ok)
		return m
	}
	bad := service.GroupDegradeResult{Degraded: true, Reason: "model"}
	good := service.GroupDegradeResult{Method: "oauth_minimal"}
	exec(`UPDATE settings SET value=(jsonb_set(value::jsonb,'{policy,recheck_minutes}','1') ||
		'{"recheck_epoch":"active"}')::text WHERE key IN ('quya_group_degrade:20','quya_group_degrade:21')`)
	paused, err := r.ApplyGroupDegradeResult(ctx, snapshot(), 20, guard, bad)
	require.NoError(t, err)
	require.True(t, paused)
	first := marker()
	require.Equal(t, "active", first["recheck_epoch"])
	require.Equal(t, first["paused_at"], first["recheck_since"])
	guard.IncludePaused = true
	for _, group := range []int64{20, 21} {
		_, err = r.ApplyGroupDegradeResult(ctx, snapshot(), group, guard, good)
		require.NoError(t, err)
		require.Equal(t, first, marker())
	}
	exec(`UPDATE settings SET value=(value::jsonb || '{"trigger":"recheck"}')::text
		WHERE key IN ('quya_group_degrade:20','quya_group_degrade:21');
		DELETE FROM scheduler_outbox;
		UPDATE settings SET value='{"1":1000}' WHERE key='quya_group_degrade_history:20'`)
	guard.Recheck = true
	stale := func(a *service.Account, group int64) {
		t.Helper()
		_, err := r.ApplyGroupDegradeResult(ctx, a, group, guard, good)
		require.ErrorIs(t, err, service.ErrGroupDegradeStale)
	}
	stale(snapshot(), 20)
	due := func() {
		exec(`UPDATE accounts SET extra=jsonb_set(extra,'{fast_degrade_check,recheck_since}','"2020-01-01T00:00:00Z"') WHERE id=1`)
	}
	due()
	stale(snapshot(), 21)
	exec(`UPDATE settings SET value=(value::jsonb || '{"recheck_epoch":"other"}')::text WHERE key='quya_group_degrade:20'`)
	stale(snapshot(), 20)
	exec(`UPDATE settings SET value=(value::jsonb || '{"recheck_epoch":"active"}')::text WHERE key='quya_group_degrade:20'`)
	for _, result := range []service.GroupDegradeResult{bad, {Inconclusive: true}} {
		old := snapshot()
		_, err = r.ApplyGroupDegradeResult(ctx, old, 20, guard, result)
		require.NoError(t, err)
		require.False(t, snapshot().Schedulable)
		m := marker()
		require.Equal(t, "active", m["recheck_epoch"])
		require.Equal(t, first["paused_at"], m["paused_at"])
		require.Equal(t, "model", m["reason"])
		require.NotEqual(t, "2020-01-01T00:00:00Z", m["recheck_since"])
		stale(old, 20)
		stale(snapshot(), 20)
		due()
	}
	var history string
	require.NoError(t, db.QueryRow("SELECT value FROM settings WHERE key='quya_group_degrade_history:20'").Scan(&history))
	require.JSONEq(t, `{"1":1000}`, history)
	old := snapshot()
	for _, block := range []string{"rate_limit_reset_at=now()+interval '1 hour'", "overload_until=now()+interval '1 hour'", "temp_unschedulable_until=now()+interval '1 hour'", "expires_at=now()-interval '1 hour'", "status='error'"} {
		exec("UPDATE accounts SET " + block + " WHERE id=1")
		stale(old, 20)
		exec("UPDATE accounts SET status='active', expires_at=NULL, rate_limit_reset_at=NULL, overload_until=NULL, temp_unschedulable_until=NULL WHERE id=1")
	}
	exec("ALTER TABLE scheduler_outbox RENAME TO unavailable_outbox")
	_, err = r.ApplyGroupDegradeResult(ctx, old, 20, guard, good)
	require.Error(t, err)
	require.False(t, snapshot().Schedulable)
	require.Equal(t, old.Extra, snapshot().Extra)
	exec("ALTER TABLE unavailable_outbox RENAME TO scheduler_outbox")
	_, err = r.ApplyGroupDegradeResult(ctx, old, 20, guard, good)
	require.NoError(t, err)
	recovered := snapshot()
	require.True(t, recovered.Schedulable)
	require.NotEmpty(t, recovered.Extra[groupDegradeResumeEpoch])
	require.Equal(t, old.GroupIDs, recovered.GroupIDs)
	require.Equal(t, false, marker()["auto_paused"])
	require.Equal(t, false, marker()["degraded"])
	require.NotContains(t, marker(), "recheck_epoch")
	require.NotContains(t, marker(), "recheck_since")
	stale(old, 20)
	var events int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM scheduler_outbox WHERE account_id=1 AND event_type=$1", service.SchedulerOutboxEventAccountChanged).Scan(&events))
	require.Equal(t, 1, events)
}
