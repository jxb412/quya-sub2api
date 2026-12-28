package repository

import (
	"database/sql"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func startDegradeRecovery(t *testing.T, db *sql.DB) service.GroupDegradeGuard {
	t.Helper()
	_, err := db.Exec(`DELETE FROM scheduler_outbox;
 UPDATE settings SET value=(value::jsonb || '{"trigger":"recovery","run_id":"restore","recovery":{"policy":{"revision":8,"legacy_group_ids":[20,21]}}}')::text WHERE key='quya_group_degrade:20'`)
	require.NoError(t, err)
	return service.GroupDegradeGuard{RunID: "restore", Revision: 8, LegacyGroupIDs: []int64{20, 21}}
}

func TestGroupDegradePostgresRestoreMoved(t *testing.T) {
	db, r, guard := groupDegradeMoveFixture(t, true)
	ctx := t.Context()
	_, err := db.Exec(`UPDATE account_groups SET priority=110 WHERE account_id=1 AND group_id=20`)
	require.NoError(t, err)
	original := groupDegradeSnapshot(t, db, 1)
	_, err = r.ApplyGroupDegradeResult(ctx, original, 20, guard, service.GroupDegradeResult{Degraded: true})
	require.NoError(t, err)
	a := groupDegradeSnapshot(t, db, 1)
	require.True(t, service.GroupDegradePendingMove(a))
	ids, err := r.recoveryAccounts(20).IDs(ctx)
	require.NoError(t, err)
	require.Equal(t, []int64{1}, ids)
	others, err := r.recoveryAccounts(22).IDs(ctx)
	require.NoError(t, err)
	require.Empty(t, others)
	require.False(t, a.IsOpenAISyncDisabled())
	targets, legacy, why := service.GroupDegradeRestorePlan(a, 20, nil)
	require.Empty(t, why)
	require.False(t, legacy)
	require.Equal(t, original.GroupIDs, targets)
	guard = startDegradeRecovery(t, db)
	require.NoError(t, r.ApplyGroupDegradeRecovery(ctx, a, 20, guard))
	restored := groupDegradeSnapshot(t, db, 1)
	require.Equal(t, original.GroupIDs, restored.GroupIDs)
	for i, b := range restored.AccountGroups {
		require.Equal(t, original.AccountGroups[i].Priority, b.Priority)
	}
	require.True(t, restored.Schedulable)
	require.True(t, restored.IsOpenAISyncDisabled())
	require.Equal(t, true, restored.Extra["keep"])
	require.NotEmpty(t, restored.Extra[groupDegradeResumeEpoch])
	marker, ok := restored.Extra[groupDegradeMarker].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "normal", marker["status"])
	require.Equal(t, "recovery", marker["trigger"])
	require.NotContains(t, marker, "restoration")
	require.ErrorIs(t, r.ApplyGroupDegradeRecovery(ctx, a, 20, guard), service.ErrGroupDegradeStale)
	var raw []byte
	require.NoError(t, db.QueryRow("SELECT payload FROM scheduler_outbox WHERE account_id=1 AND event_type=$1", service.SchedulerOutboxEventAccountGroupsChanged).Scan(&raw))
	require.JSONEq(t, `{"group_ids":[22,23,20,21]}`, string(raw))
	stats, err := r.GroupDegradeInterceptionStats(ctx, 20)
	require.NoError(t, err)
	require.Equal(t, int64(1), stats.TotalAccounts)
}

func TestGroupDegradePostgresRestorePreservesExplicitSync(t *testing.T) {
	db, r, guard := groupDegradeMoveFixture(t, true)
	ctx := t.Context()
	_, err := r.ApplyGroupDegradeResult(ctx, groupDegradeSnapshot(t, db, 1), 20, guard, service.GroupDegradeResult{Degraded: true})
	require.NoError(t, err)
	a := groupDegradeSnapshot(t, db, 1)
	guard = startDegradeRecovery(t, db)
	_, err = db.Exec(`UPDATE accounts SET extra=extra || '{"openai_disable_sync":false}' WHERE id=1`)
	require.NoError(t, err)
	require.NoError(t, r.ApplyGroupDegradeRecovery(ctx, a, 20, guard))
	require.Equal(t, false, groupDegradeSnapshot(t, db, 1).Extra["openai_disable_sync"])
}

func TestGroupDegradePostgresRestoreLegacy(t *testing.T) {
	db, r, guard := groupDegradeMoveFixture(t, true)
	ctx := t.Context()
	_, err := r.ApplyGroupDegradeResult(ctx, groupDegradeSnapshot(t, db, 1), 20, guard, service.GroupDegradeResult{Degraded: true})
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE accounts SET extra=extra #- '{fast_degrade_check,restoration}' WHERE id=1;
  DELETE FROM account_groups WHERE account_id=1 AND group_id=22`)
	require.NoError(t, err)
	a := groupDegradeSnapshot(t, db, 1)
	require.True(t, service.GroupDegradePendingMove(a), "an additional move must not lose the original diagnosis")
	guard = startDegradeRecovery(t, db)
	for _, ids := range [][]int64{nil, {21}, {20, 20}, {20, 22}} {
		stale := guard
		stale.LegacyGroupIDs = ids
		require.ErrorIs(t, r.ApplyGroupDegradeRecovery(ctx, a, 20, stale), service.ErrGroupDegradeStale)
	}
	_, err = db.Exec(`UPDATE groups SET status='inactive' WHERE id=21`)
	require.NoError(t, err)
	require.ErrorIs(t, r.ApplyGroupDegradeRecovery(ctx, a, 20, guard), service.ErrGroupDegradeTargets)
	_, err = db.Exec(`UPDATE groups SET status='active' WHERE id=21`)
	require.NoError(t, err)
	require.NoError(t, r.ApplyGroupDegradeRecovery(ctx, a, 20, guard))
	restored := groupDegradeSnapshot(t, db, 1)
	require.Equal(t, guard.LegacyGroupIDs, restored.GroupIDs)
	require.Equal(t, 1, restored.AccountGroups[0].Priority)
	require.Equal(t, 2, restored.AccountGroups[1].Priority)
	require.False(t, restored.IsOpenAISyncDisabled())
}

func TestGroupDegradePostgresRestoreOriginalInactive(t *testing.T) {
	db, r, guard := groupDegradeMoveFixture(t, true)
	ctx := t.Context()
	_, err := db.Exec(`UPDATE groups SET status='inactive' WHERE id=21`)
	require.NoError(t, err)
	original := groupDegradeSnapshot(t, db, 1)
	_, err = r.ApplyGroupDegradeResult(ctx, original, 20, guard, service.GroupDegradeResult{Degraded: true})
	require.NoError(t, err)
	a := groupDegradeSnapshot(t, db, 1)
	guard = startDegradeRecovery(t, db)
	for _, change := range []string{"require_privacy_set=true", "deleted_at=now()", "platform='other'"} {
		_, err = db.Exec("UPDATE groups SET " + change + " WHERE id=21")
		require.NoError(t, err)
		require.ErrorIs(t, r.ApplyGroupDegradeRecovery(ctx, a, 20, guard), service.ErrGroupDegradeTargets)
		_, err = db.Exec(`UPDATE groups SET deleted_at=NULL,require_privacy_set=false,platform='openai' WHERE id=21`)
		require.NoError(t, err)
	}
	require.NoError(t, r.ApplyGroupDegradeRecovery(ctx, a, 20, guard))
	require.Equal(t, original.GroupIDs, groupDegradeSnapshot(t, db, 1).GroupIDs)
	var status string
	require.NoError(t, db.QueryRow("SELECT status FROM groups WHERE id=21").Scan(&status))
	require.Equal(t, "inactive", status)
}

func TestGroupDegradePostgresRestorePaused(t *testing.T) {
	db, r, guard := groupDegradePostgres(t)
	ctx := t.Context()
	for _, id := range []int64{1, 2} {
		paused, err := r.ApplyGroupDegradeResult(ctx, groupDegradeSnapshot(t, db, id), 20, guard, service.GroupDegradeResult{Degraded: true})
		require.NoError(t, err)
		require.True(t, paused)
	}
	guard = startDegradeRecovery(t, db)
	manual := groupDegradeSnapshot(t, db, 1)
	require.NoError(t, r.SetSchedulable(ctx, 1, false))
	for _, a := range []*service.Account{manual, groupDegradeSnapshot(t, db, 1)} {
		require.ErrorIs(t, r.ApplyGroupDegradeRecovery(ctx, a, 20, guard), service.ErrGroupDegradeStale)
	}
	require.False(t, groupDegradeSnapshot(t, db, 1).Schedulable)
	a := groupDegradeSnapshot(t, db, 2)
	_, err := r.ApplyGroupDegradeResult(ctx, a, 20, service.GroupDegradeGuard{Revision: 2, RunID: "restore", IncludePaused: true}, service.GroupDegradeResult{})
	require.ErrorIs(t, err, service.ErrGroupDegradeStale)
	require.NoError(t, r.ApplyGroupDegradeRecovery(ctx, a, 20, guard))
	restored := groupDegradeSnapshot(t, db, 2)
	require.True(t, restored.Schedulable)
	require.Equal(t, a.AccountGroups, restored.AccountGroups)
}

func TestGroupDegradePostgresRestoreMarkOnly(t *testing.T) {
	db, r, guard := groupDegradePostgres(t)
	ctx := t.Context()
	_, err := db.Exec(`UPDATE settings SET value=jsonb_set(value::jsonb,'{policy,auto_pause}','false')::text WHERE key='quya_group_degrade:20'`)
	require.NoError(t, err)
	_, err = r.ApplyGroupDegradeResult(ctx, groupDegradeSnapshot(t, db, 1), 20, guard, service.GroupDegradeResult{Degraded: true})
	require.NoError(t, err)
	a := groupDegradeSnapshot(t, db, 1)
	require.True(t, a.Schedulable)
	guard = startDegradeRecovery(t, db)
	require.ErrorIs(t, r.ApplyGroupDegradeRecovery(ctx, a, 21, guard), service.ErrGroupDegradeStale)
	require.NoError(t, r.ApplyGroupDegradeRecovery(ctx, a, 20, guard))
	restored := groupDegradeSnapshot(t, db, 1)
	require.True(t, restored.Schedulable)
	require.Equal(t, a.AccountGroups, restored.AccountGroups)
	ids, err := r.recoveryAccounts(20).IDs(ctx)
	require.NoError(t, err)
	require.Empty(t, ids)
}

func TestGroupDegradePostgresRestoreFences(t *testing.T) {
	for name, change := range map[string]string{
		"expired lease":      `UPDATE settings SET value=jsonb_set(value::jsonb,'{lease_until}','1')::text WHERE key='quya_group_degrade:20'`,
		"new run":            `UPDATE settings SET value=jsonb_set(value::jsonb,'{run_id}','"other"')::text WHERE key='quya_group_degrade:20'`,
		"updated policy":     `UPDATE settings SET value=jsonb_set(value::jsonb,'{recovery,policy,revision}','9')::text WHERE key='quya_group_degrade:20'`,
		"different group":    `DELETE FROM account_groups WHERE group_id=23`,
		"priority changed":   `UPDATE account_groups SET priority=42 WHERE group_id=23`,
		"rebound":            `UPDATE account_groups SET created_at=created_at + interval '1 second' WHERE group_id=23`,
		"privacy":            `UPDATE groups SET require_privacy_set=true WHERE id=21`,
		"group disabled":     `UPDATE groups SET status='inactive' WHERE id=21`,
		"identity":           `UPDATE accounts SET credentials='{"chatgpt_account_id":"other"}' WHERE id=1`,
		"proxy":              `UPDATE accounts SET proxy_id=5 WHERE id=1`,
		"expired":            `UPDATE accounts SET expires_at=now()-interval '1 second' WHERE id=1`,
		"cooldown":           `UPDATE accounts SET rate_limit_reset_at=now()+interval '1 hour' WHERE id=1`,
		"outbox unavailable": `DROP TABLE scheduler_outbox`,
	} {
		t.Run(name, func(t *testing.T) {
			db, r, guard := groupDegradeMoveFixture(t, true)
			ctx := t.Context()
			_, err := r.ApplyGroupDegradeResult(ctx, groupDegradeSnapshot(t, db, 1), 20, guard, service.GroupDegradeResult{Degraded: true})
			require.NoError(t, err)
			a := groupDegradeSnapshot(t, db, 1)
			guard = startDegradeRecovery(t, db)
			_, err = db.Exec(change)
			require.NoError(t, err)
			before := groupDegradeSnapshot(t, db, 1)
			require.Error(t, r.ApplyGroupDegradeRecovery(ctx, a, 20, guard))
			require.Equal(t, before, groupDegradeSnapshot(t, db, 1))
			if name == "priority changed" || name == "different group" || name == "rebound" {
				_, _, blocked := service.GroupDegradeRestorePlan(before, 20, guard.LegacyGroupIDs)
				require.NotEmpty(t, blocked)
			}
		})
	}
}
