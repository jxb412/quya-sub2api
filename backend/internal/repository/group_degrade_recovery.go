package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/sqljson"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	dbaccount "github.com/Wei-Shaw/sub2api/ent/account"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// The caller holds the account and binding locks. Capture what was actually
// applied, including pre-existing destinations and live sync preferences.
func degradeMoveSnapshot(ctx context.Context, client *dbent.Client, a *service.Account, enableSync bool) (*service.GroupDegradeRestoration, error) {
	snapshot := &service.GroupDegradeRestoration{}
	// Some original groups are intentionally dormant. They can only be
	// reinstated as such from a fresh, locked record of their prior state.
	var inactive pq.Int64Array
	if err := scanSingleRow(ctx, client, `SELECT ARRAY(
		SELECT id FROM groups WHERE id=ANY($1) AND platform='openai'
		AND status='inactive' AND deleted_at IS NULL ORDER BY id FOR SHARE
	)`, []any{pq.Array(a.GroupIDs)}, &inactive); err != nil {
		return nil, err
	}
	for _, b := range a.AccountGroups {
		snapshot.Original = append(snapshot.Original, service.GroupDegradeBinding{GroupID: b.GroupID, Priority: b.Priority, CreatedAt: b.CreatedAt, Inactive: slices.Contains(inactive, b.GroupID)})
	}
	rows, err := client.QueryContext(ctx, `SELECT ag.group_id,ag.priority,ag.created_at, COALESCE(a.extra->'openai_disable_sync'='true'::jsonb,false)
 FROM account_groups ag JOIN accounts a ON a.id=ag.account_id WHERE a.id=$1 ORDER BY ag.group_id`, a.ID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var b service.GroupDegradeBinding
		var disabled bool
		if err := rows.Scan(&b.GroupID, &b.Priority, &b.CreatedAt, &disabled); err != nil {
			return nil, err
		}
		snapshot.Assigned = append(snapshot.Assigned, b)
		snapshot.DisabledSync = enableSync && disabled
	}
	return snapshot, rows.Err()
}

// Select by the marker's origin, not today's membership. A successful
// automatic reassignment removed the account from the source group.
func (r *accountRepository) recoveryAccounts(groupID int64) *dbent.AccountQuery {
	return r.client.Account.Query().Where(
		dbaccount.DeletedAtIsNil(), dbaccount.PlatformEQ(service.PlatformOpenAI),
		dbaccount.TypeEQ(service.AccountTypeOAuth), dbaccount.ParentAccountIDIsNil(),
		func(s *entsql.Selector) {
			s.Where(sqljson.ValueContains(dbaccount.FieldExtra, map[string]any{groupDegradeMarker: map[string]any{"group_id": groupID, "degraded": true}}))
		},
	).Order(dbent.Asc(dbaccount.FieldID))
}

func (r *accountRepository) ListGroupDegradeRecovery(ctx context.Context, groupID int64) ([]service.Account, error) {
	accounts, err := r.recoveryAccounts(groupID).All(ctx)
	if err != nil {
		return nil, err
	}
	return r.accountsToService(ctx, accounts)
}

func restoreDegradeBindings(ctx context.Context, client *dbent.Client, id int64, targets []int64, priorities []int64) error {
	_, err := client.ExecContext(ctx, `INSERT INTO account_groups (account_id,group_id,priority)
 SELECT $1, group_id, priority FROM unnest($2::bigint[], $3::integer[]) AS b(group_id,priority)
 ON CONFLICT (account_id,group_id) DO UPDATE SET priority=EXCLUDED.priority`, id, pq.Array(targets), pq.Array(priorities))
	if err != nil {
		return err
	}
	_, err = client.ExecContext(ctx, `DELETE FROM account_groups WHERE account_id=$1 AND NOT (group_id=ANY($2))`, id, pq.Array(targets))
	return err
}

// ApplyGroupDegradeRecovery is called only after every saved check passed.
// A candidate and its plan must still be identical after waiting for locks.
func (r *accountRepository) ApplyGroupDegradeRecovery(ctx context.Context, a *service.Account, groupID int64, guard service.GroupDegradeGuard) error {
	targets, legacy, blocked := service.GroupDegradeRestorePlan(a, groupID, guard.LegacyGroupIDs)
	if blocked != "" || guard.Revision <= 0 || guard.RunID == "" || guard.Recheck {
		return service.ErrGroupDegradeStale
	}
	previous, err := json.Marshal(a.Extra[groupDegradeMarker])
	if err != nil {
		return err
	}
	var mark struct {
		Snapshot *service.GroupDegradeRestoration `json:"restoration"`
	}
	if err := json.Unmarshal(previous, &mark); err != nil {
		return service.ErrGroupDegradeStale
	}
	move := legacy || mark.Snapshot != nil
	tx, err := clientFromContext(ctx, r.client).Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	if move {
		var inactive []int64
		if mark.Snapshot != nil {
			for _, b := range mark.Snapshot.Original {
				if b.Inactive {
					inactive = append(inactive, b.GroupID)
				}
			}
		}
		if err := lockDegradeReassignment(ctx, client, a.ID, targets, inactive); err != nil {
			return err
		}
	}
	var raw string
	err = scanSingleRow(ctx, client, `SELECT s.value FROM groups g
 JOIN settings s ON s.key=$2 JOIN accounts a ON a.id=$3
 WHERE g.id=$1 AND g.deleted_at IS NULL AND g.platform='openai' AND g.status='active'
 AND a.deleted_at IS NULL AND a.status='active' AND a.platform='openai' AND a.type='oauth'
 AND a.parent_account_id IS NULL AND a.schedulable=$4 AND a.extra->'fast_degrade_check'=$5::jsonb
 AND COALESCE(a.extra->>'quya_degrade_resume_epoch','')=$6 AND a.proxy_id IS NOT DISTINCT FROM $7
 AND COALESCE(a.credentials->>'chatgpt_account_id','')=$8
 AND COALESCE(a.credentials->>'auth_mode','')=$9 AND COALESCE(a.credentials->>'openai_auth_mode','')=$10
 FOR SHARE OF g,s FOR UPDATE OF a`, []any{groupID, groupDegradeKey(groupID), a.ID, a.Schedulable, string(previous),
		a.GetExtraString(groupDegradeResumeEpoch), a.ProxyID, a.GetChatGPTAccountID(), a.GetCredential("auth_mode"), a.GetCredential("openai_auth_mode")}, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrGroupDegradeStale
	}
	if err != nil {
		return err
	}
	var state struct {
		Trigger    string `json:"trigger"`
		RunID      string `json:"run_id"`
		LeaseUntil int64  `json:"lease_until"`
		Recovery   struct {
			Policy service.GroupDegradeRecoveryPolicy `json:"policy"`
		} `json:"recovery"`
	}
	if json.Unmarshal([]byte(raw), &state) != nil || state.Trigger != "recovery" || state.RunID != guard.RunID || state.Recovery.Policy.Revision != guard.Revision ||
		!slices.Equal(state.Recovery.Policy.LegacyGroupIDs, guard.LegacyGroupIDs) {
		return service.ErrGroupDegradeStale
	}
	if err := verifyDegradeBindings(ctx, client, a); err != nil {
		return err
	}
	restoreSync := false
	event := service.SchedulerOutboxEventAccountChanged
	var payload any
	if move {
		priorities := make([]int64, len(targets))
		for i := range targets {
			if legacy {
				priorities[i] = int64(i + 1)
			} else {
				priorities[i] = int64(mark.Snapshot.Original[i].Priority)
			}
		}
		if err := restoreDegradeBindings(ctx, client, a.ID, targets, priorities); err != nil {
			return err
		}
		restoreSync = mark.Snapshot != nil && mark.Snapshot.DisabledSync
		event = service.SchedulerOutboxEventAccountGroupsChanged
		payload = buildSchedulerGroupPayload(mergeGroupIDs(a.GroupIDs, targets))
	}
	marker, err := json.Marshal(map[string]any{
		"group_id": groupID, "status": "normal", "degraded": false, "auto_paused": false, "trigger": "recovery",
		"reason": "recovery_passed", "message": "手动恢复检测全部通过", "checked_at": time.Now().UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		return err
	}
	// Preserve any explicitly set sync value. Only an absent flag that was
	// removed by the automatic move can be reinstated.
	res, err := client.ExecContext(ctx, `UPDATE accounts SET
  extra=extra || jsonb_build_object('fast_degrade_check',$2::jsonb,'quya_degrade_resume_epoch',gen_random_uuid()::text)
  || CASE WHEN $3 AND NOT (extra ? 'openai_disable_sync') THEN '{"openai_disable_sync":true}'::jsonb ELSE '{}'::jsonb END,
  schedulable=true,updated_at=clock_timestamp()
 WHERE id=$1 AND clock_timestamp()<to_timestamp($4)
 AND (expires_at IS NULL OR expires_at>clock_timestamp())
 AND (overload_until IS NULL OR overload_until<=clock_timestamp())
 AND (rate_limit_reset_at IS NULL OR rate_limit_reset_at<=clock_timestamp())
 AND (temp_unschedulable_until IS NULL OR temp_unschedulable_until<=clock_timestamp())`, a.ID, string(marker), restoreSync, state.LeaseUntil)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return service.ErrGroupDegradeStale
	}
	if err := enqueueSchedulerOutbox(ctx, client, event, &a.ID, nil, payload); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	r.syncSchedulerAccountSnapshotDetached(ctx, a.ID)
	return nil
}
