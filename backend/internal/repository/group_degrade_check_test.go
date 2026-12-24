package repository

import (
	"database/sql"
	"encoding/json"
	"sync"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

const degradeRun = `{"policy":{"enabled":true,"revision":2,"auto_pause":true,"interval_minutes":10},"run_id":"run","lease_until":4102444800,"trigger":"manual","started_at":"2026-12-24T00:00:00Z"}`

// Reuse the isolated Postgres harness; it refuses non-test databases and
// creates a separate throwaway schema for every test.
func groupDegradePostgres(t *testing.T) (*sql.DB, *accountRepository, service.GroupDegradeGuard) {
	t.Helper()
	db, _, _ := renewalPostgres(t)
	_, err := db.Exec(`
		ALTER TABLE groups ADD COLUMN platform TEXT NOT NULL DEFAULT 'openai';
		CREATE TABLE accounts (id BIGINT PRIMARY KEY, platform TEXT DEFAULT 'openai', type TEXT DEFAULT 'oauth',
			status TEXT DEFAULT 'active', schedulable BOOLEAN DEFAULT TRUE, deleted_at TIMESTAMPTZ,
			updated_at TIMESTAMPTZ DEFAULT now(), extra JSONB DEFAULT '{"keep":true}', credentials JSONB DEFAULT '{}',
			parent_account_id BIGINT, proxy_id BIGINT);
		CREATE TABLE account_groups (account_id BIGINT, group_id BIGINT, PRIMARY KEY(account_id,group_id));
		CREATE TABLE settings (key VARCHAR(100) PRIMARY KEY, value TEXT NOT NULL, updated_at TIMESTAMPTZ DEFAULT now());
		CREATE TABLE scheduler_outbox (account_id BIGINT, group_id BIGINT, event_type TEXT, payload JSONB, dedup_key TEXT);
		CREATE UNIQUE INDEX dedup ON scheduler_outbox (dedup_key) WHERE dedup_key IS NOT NULL;
		INSERT INTO accounts(id) VALUES (1),(2),(3);
		INSERT INTO account_groups VALUES (1,20),(1,21),(2,20),(3,20);
		INSERT INTO settings(key,value) VALUES ('unrelated','not-json');`)
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	repo := newAccountRepositoryWithSQL(client, db, nil)
	for _, id := range []int64{20, 21} {
		applied, err := repo.CompareAndSwapGroupDegradeSetting(t.Context(), id, nil, degradeRun)
		require.NoError(t, err)
		require.True(t, applied)
	}
	return db, repo, service.GroupDegradeGuard{RunID: "run", Revision: 2}
}

func groupDegradeSnapshot(t *testing.T, db *sql.DB, id int64) *service.Account {
	t.Helper()
	a := &service.Account{ID: id, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Status: service.StatusActive}
	var raw []byte
	require.NoError(t, db.QueryRow("SELECT schedulable, extra, updated_at FROM accounts WHERE id=$1", id).Scan(&a.Schedulable, &raw, &a.UpdatedAt))
	require.NoError(t, json.Unmarshal(raw, &a.Extra))
	return a
}

func TestGroupDegradePostgresPauseAndHistory(t *testing.T) {
	db, r, guard := groupDegradePostgres(t)
	ctx := t.Context()
	bad := service.GroupDegradeResult{Degraded: true, Method: "oauth_minimal", Reason: "model", Message: "synthetic"}
	stats, err := r.GroupDegradeInterceptionStats(ctx, 20)
	require.NoError(t, err)
	require.Zero(t, stats)
	first := groupDegradeSnapshot(t, db, 1)
	_, err = db.Exec(`UPDATE accounts SET updated_at=clock_timestamp() WHERE id=1`)
	require.NoError(t, err)
	paused, err := r.ApplyGroupDegradeResult(ctx, first, 20, guard, bad)
	require.NoError(t, err)
	require.True(t, paused)
	after := groupDegradeSnapshot(t, db, 1)
	require.False(t, after.Schedulable)
	require.Equal(t, true, after.Extra["keep"])
	m, ok := after.Extra[groupDegradeMarker].(map[string]any)
	require.True(t, ok)
	require.Equal(t, true, m["auto_paused"])
	require.Equal(t, "degraded", m["status"])
	require.NotEmpty(t, m["paused_at"])
	require.NotEmpty(t, m["degraded_since"])
	require.Equal(t, "oauth_minimal", m["method"])
	// A settings form opened before the probe may omit all metadata. It
	// cannot resume an account or erase the durable diagnosis on save.
	staleEdit := *first
	staleEdit.Extra = nil
	require.NoError(t, preserveGroupDegradeState(ctx, r.client, &staleEdit))
	require.False(t, staleEdit.Schedulable)
	require.Equal(t, m, staleEdit.Extra[groupDegradeMarker])
	var queued int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM scheduler_outbox WHERE account_id=1 AND event_type=$1", service.SchedulerOutboxEventAccountChanged).Scan(&queued))
	require.Equal(t, 1, queued)
	_, err = r.ApplyGroupDegradeResult(ctx, after, 20, guard, bad)
	require.ErrorIs(t, err, service.ErrGroupDegradeStale)
	guard.IncludePaused = true
	paused, err = r.ApplyGroupDegradeResult(ctx, after, 20, guard, service.GroupDegradeResult{})
	require.NoError(t, err)
	require.False(t, paused)
	recovered := groupDegradeSnapshot(t, db, 1)
	require.False(t, recovered.Schedulable)
	normal, ok := recovered.Extra[groupDegradeMarker].(map[string]any)
	require.True(t, ok)
	require.Equal(t, false, normal["degraded"])
	require.Equal(t, true, normal["auto_paused"])
	require.NotContains(t, normal, "degraded_since")
	require.Equal(t, m["paused_at"], normal["paused_at"])
	require.NoError(t, r.SetSchedulable(ctx, 1, true))
	_, err = r.ApplyGroupDegradeResult(ctx, recovered, 20, guard, bad)
	require.ErrorIs(t, err, service.ErrGroupDegradeStale)
	restarted := groupDegradeSnapshot(t, db, 1)
	resumed, ok := restarted.Extra[groupDegradeMarker].(map[string]any)
	require.True(t, ok)
	require.Equal(t, false, resumed["auto_paused"])
	late := *recovered
	late.Extra = map[string]any{groupDegradeMarker: m, groupDegradeResumeEpoch: "forged"}
	require.NoError(t, preserveGroupDegradeState(ctx, r.client, &late))
	require.True(t, late.Schedulable)
	require.Equal(t, restarted.Extra[groupDegradeResumeEpoch], late.Extra[groupDegradeResumeEpoch])
	paused, err = r.ApplyGroupDegradeResult(ctx, restarted, 20, guard, bad)
	require.NoError(t, err)
	require.True(t, paused)
	_, err = db.Exec(`DELETE FROM account_groups WHERE account_id=1;
		UPDATE settings SET value=(value::jsonb || '{"999":1}')::text WHERE key='quya_group_degrade_history:20'`)
	require.NoError(t, err)
	stats, err = r.GroupDegradeInterceptionStats(ctx, 20)
	require.NoError(t, err)
	require.Equal(t, int64(2), stats.TotalAccounts)
	require.Equal(t, int64(1), stats.TodayAccounts)
}

func TestGroupDegradePostgresStaleAndManualResume(t *testing.T) {
	db, r, guard := groupDegradePostgres(t)
	ctx := t.Context()
	bad := service.GroupDegradeResult{Degraded: true}
	stale := func(a *service.Account, g service.GroupDegradeGuard) {
		t.Helper()
		paused, err := r.ApplyGroupDegradeResult(ctx, a, 20, g, bad)
		require.ErrorIs(t, err, service.ErrGroupDegradeStale)
		require.False(t, paused)
	}
	a := groupDegradeSnapshot(t, db, 1)
	stale(a, service.GroupDegradeGuard{RunID: "old", Revision: 2})
	stale(a, service.GroupDegradeGuard{RunID: "run", Revision: 1})
	for _, bulk := range []bool{false, true} {
		a = groupDegradeSnapshot(t, db, 1)
		require.NoError(t, r.SetSchedulable(ctx, 1, false))
		if bulk {
			on := true
			n, err := r.BulkUpdate(ctx, []int64{1}, service.AccountBulkUpdate{Schedulable: &on, Extra: map[string]any{groupDegradeResumeEpoch: "forged", "other": true}})
			require.NoError(t, err)
			require.Equal(t, int64(1), n)
		} else {
			require.NoError(t, r.SetSchedulable(ctx, 1, true))
		}
		stale(a, guard)
		fresh := groupDegradeSnapshot(t, db, 1)
		require.True(t, fresh.Schedulable)
		require.NotEqual(t, "forged", fresh.Extra[groupDegradeResumeEpoch])
	}
	for _, change := range []string{
		`UPDATE accounts SET type='apikey' WHERE id=1`,
		`UPDATE accounts SET status='disabled' WHERE id=1`,
		`UPDATE accounts SET proxy_id=7 WHERE id=1`,
		`UPDATE accounts SET credentials='{"chatgpt_account_id":"different"}' WHERE id=1`,
		`UPDATE accounts SET credentials='{"openai_auth_mode":"pat"}' WHERE id=1`,
		`UPDATE groups SET status='disabled' WHERE id=20`,
		`UPDATE groups SET deleted_at=now() WHERE id=20`,
		`DELETE FROM account_groups WHERE account_id=1 AND group_id=20`,
		`UPDATE settings SET value=jsonb_set(value::jsonb,'{policy,enabled}','false')::text WHERE key='quya_group_degrade:20'`,
		`UPDATE settings SET value=jsonb_set(value::jsonb,'{lease_until}','1')::text WHERE key='quya_group_degrade:20'`,
	} {
		fresh := groupDegradeSnapshot(t, db, 1)
		tx, err := r.client.Tx(ctx)
		require.NoError(t, err)
		_, err = tx.Client().ExecContext(ctx, change)
		require.NoError(t, err)
		_, err = r.ApplyGroupDegradeResult(dbent.NewTxContext(ctx, tx), fresh, 20, guard, bad)
		require.NoError(t, tx.Rollback())
		require.ErrorIs(t, err, service.ErrGroupDegradeStale, change)
	}
}

func TestGroupDegradePostgresCASAndAtomicity(t *testing.T) {
	db, r, guard := groupDegradePostgres(t)
	ctx := t.Context()
	state := degradeRun
	check := func(prev *string, next string, expected bool) {
		t.Helper()
		ok, err := r.CompareAndSwapGroupDegradeSetting(ctx, 20, prev, next)
		require.NoError(t, err)
		require.Equal(t, expected, ok)
	}
	const manualOnly = `{"policy":{"enabled":true,"revision":2,"auto_pause":false},"run_id":"run","lease_until":4102444800}`
	check(nil, manualOnly, false)
	check(&state, manualOnly, true)
	check(&state, degradeRun, false)
	bad := service.GroupDegradeResult{Degraded: true}
	previous := groupDegradeSnapshot(t, db, 1)
	paused, err := r.ApplyGroupDegradeResult(ctx, previous, 20, guard, bad)
	require.NoError(t, err)
	require.False(t, paused)
	_, err = r.ApplyGroupDegradeResult(ctx, previous, 21, guard, bad)
	require.ErrorIs(t, err, service.ErrGroupDegradeStale)
	stats, err := r.GroupDegradeInterceptionStats(ctx, 20)
	require.NoError(t, err)
	require.Zero(t, stats)
	state = manualOnly
	check(&state, degradeRun, true)
	a := groupDegradeSnapshot(t, db, 2)
	var wg sync.WaitGroup
	var outcomes [2]bool
	var errs [2]error
	for i := range outcomes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outcomes[i], errs[i] = r.ApplyGroupDegradeResult(ctx, a, 20, guard, bad)
		}()
	}
	wg.Wait()
	require.NotEqual(t, outcomes[0], outcomes[1])
	for i := range outcomes {
		if outcomes[i] {
			require.NoError(t, errs[i])
		} else {
			require.ErrorIs(t, errs[i], service.ErrGroupDegradeStale)
		}
	}
	_, err = db.Exec("DROP TABLE scheduler_outbox")
	require.NoError(t, err)
	paused, err = r.ApplyGroupDegradeResult(ctx, groupDegradeSnapshot(t, db, 3), 20, guard, bad)
	require.Error(t, err)
	require.False(t, paused)
	a = groupDegradeSnapshot(t, db, 3)
	require.True(t, a.Schedulable)
	require.NotContains(t, a.Extra, groupDegradeMarker)
	stats, err = r.GroupDegradeInterceptionStats(ctx, 20)
	require.NoError(t, err)
	require.Equal(t, int64(1), stats.TotalAccounts)
}
