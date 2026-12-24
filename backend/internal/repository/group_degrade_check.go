package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
)

const (
	groupDegradeMarker      = "fast_degrade_check"
	groupDegradeResumeEpoch = "quya_degrade_resume_epoch"
)

// A manual false -> true transition fences even an older check which observed
// true before the pause. Do not treat routine usage or quota writes as resumes.
func groupDegradeResumeSQL(extra string) string {
	return "(" + extra + `) || CASE
		WHEN platform = 'openai' AND type = 'oauth' AND parent_account_id IS NULL AND NOT schedulable
		THEN jsonb_build_object('quya_degrade_resume_epoch', gen_random_uuid()::text) ||
			CASE WHEN jsonb_typeof(extra->'fast_degrade_check') = 'object'
			THEN jsonb_build_object('fast_degrade_check', ((extra->'fast_degrade_check') - 'paused_at') || '{"auto_paused":false}'::jsonb)
			ELSE '{}'::jsonb END
		ELSE '{}'::jsonb END`
}

// The caller already holds FOR NO KEY UPDATE. A stale account-edit form must
// neither erase a concurrent diagnosis nor undo a pause or a manual resume.
func preserveGroupDegradeState(ctx context.Context, client *dbent.Client, account *service.Account) error {
	if !account.IsOpenAIOAuth() || account.IsCredentialShadow() {
		return nil
	}
	var marker, resume []byte
	var schedulable bool
	var updated time.Time
	err := scanSingleRow(ctx, client, `
		SELECT extra->'fast_degrade_check', extra->'quya_degrade_resume_epoch', schedulable, updated_at
		FROM accounts WHERE id=$1`, []any{account.ID}, &marker, &resume, &schedulable, &updated)
	if err != nil {
		return err
	}
	extra := normalizeJSONMap(account.Extra)
	account.Extra = extra
	for key, raw := range map[string][]byte{groupDegradeMarker: marker, groupDegradeResumeEpoch: resume} {
		delete(extra, key)
		if value, ok, err := decodeAccountExtraJSON(raw); err != nil {
			return err
		} else if ok {
			extra[key] = value
			if !account.UpdatedAt.Equal(updated) {
				account.Schedulable = schedulable
			}
		}
	}
	// A current whole-account update (e.g. CRS sync) can explicitly resume too.
	if !schedulable && account.Schedulable && account.Status != service.StatusError {
		extra[groupDegradeResumeEpoch] = uuid.NewString()
		if m, ok := extra[groupDegradeMarker].(map[string]any); ok {
			m["auto_paused"] = false
			delete(m, "paused_at")
		}
	}
	return nil
}

func groupDegradeKey(groupID int64) string {
	return service.GroupDegradePrefix + strconv.FormatInt(groupID, 10)
}

func groupDegradeHistoryKey(groupID int64) string {
	return "quya_group_degrade_history:" + strconv.FormatInt(groupID, 10)
}

// Never recreate a concurrently deleted setting on a stale update. The live
// group lock also serializes with group deletion without locking other groups.
func (r *accountRepository) CompareAndSwapGroupDegradeSetting(ctx context.Context, groupID int64, previous *string, next string) (bool, error) {
	const live = `WITH live AS (
		SELECT id FROM groups WHERE id = $1 AND deleted_at IS NULL AND platform = 'openai' AND status = 'active' FOR SHARE
	) `
	query := live + `INSERT INTO settings (key, value, updated_at)
		SELECT $2, $3, clock_timestamp() FROM live ON CONFLICT (key) DO NOTHING`
	args := []any{groupID, groupDegradeKey(groupID), next}
	if previous != nil {
		query = live + `UPDATE settings SET value = $3, updated_at = clock_timestamp()
			FROM live WHERE key = $2 AND value = $4`
		args = append(args, *previous)
	}
	res, err := clientFromContext(ctx, r.client).ExecContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// ApplyGroupDegradeResult commits the marker, any pause, its history and the
// scheduler event together. No Redis snapshot is published before commit.
func (r *accountRepository) ApplyGroupDegradeResult(ctx context.Context, account *service.Account, groupID int64, guard service.GroupDegradeGuard, result service.GroupDegradeResult) (bool, error) {
	if account == nil || account.ID <= 0 || groupID <= 0 || guard.RunID == "" || guard.Revision <= 0 ||
		!account.IsOpenAIOAuth() || account.IsCredentialShadow() || account.IsOpenAIAgentIdentity() || account.IsOpenAIPersonalAccessToken() ||
		(!account.Schedulable && !guard.IncludePaused) {
		return false, service.ErrGroupDegradeStale
	}
	client := clientFromContext(ctx, r.client)
	tx, err := client.Tx(ctx)
	if err != nil && !errors.Is(err, dbent.ErrTxStarted) {
		return false, err
	}
	if tx != nil {
		defer func() { _ = tx.Rollback() }()
		client = tx.Client()
	}

	// The setting cannot change while applying this verdict. Recheck the
	// generation observed before the probe: updated_at alone is unsuitable
	// because every last-used flush advances it even on an unchanged account.
	previous, err := json.Marshal(account.Extra[groupDegradeMarker])
	if err != nil {
		return false, err
	}
	var raw string
	err = scanSingleRow(ctx, client, `
		SELECT s.value FROM groups g
		JOIN settings s ON s.key = $2
		JOIN account_groups ag ON ag.group_id = g.id
		JOIN accounts a ON a.id = ag.account_id
		WHERE g.id = $1 AND g.deleted_at IS NULL AND g.platform = 'openai' AND g.status = 'active'
		  AND a.id = $3 AND a.deleted_at IS NULL AND a.status = 'active'
		  AND a.platform = 'openai' AND a.type = 'oauth' AND a.parent_account_id IS NULL
		  AND a.schedulable = $4 AND COALESCE(a.extra->'fast_degrade_check', 'null'::jsonb) = $5::jsonb
		  AND COALESCE(a.extra->>'quya_degrade_resume_epoch','') = $6
		  AND a.proxy_id IS NOT DISTINCT FROM $7 AND COALESCE(a.credentials->>'chatgpt_account_id','') = $8
		  AND COALESCE(a.credentials->>'auth_mode','') = $9
		  AND COALESCE(a.credentials->>'openai_auth_mode','') = $10
		FOR SHARE OF g, s, ag FOR NO KEY UPDATE OF a`,
		[]any{groupID, groupDegradeKey(groupID), account.ID, account.Schedulable, string(previous),
			account.GetExtraString(groupDegradeResumeEpoch), account.ProxyID, account.GetChatGPTAccountID(),
			account.GetCredential("auth_mode"), account.GetCredential("openai_auth_mode")}, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, service.ErrGroupDegradeStale
	}
	if err != nil {
		return false, err
	}
	var state struct {
		Policy     service.GroupDegradePolicy `json:"policy"`
		RunID      string                     `json:"run_id"`
		LeaseUntil int64                      `json:"lease_until"`
		Trigger    string                     `json:"trigger"`
		StartedAt  string                     `json:"started_at"`
	}
	if json.Unmarshal([]byte(raw), &state) != nil || !state.Policy.Enabled || state.Policy.Revision != guard.Revision || state.RunID != guard.RunID {
		return false, service.ErrGroupDegradeStale
	}

	pause := result.Degraded && state.Policy.AutoPause && account.Schedulable
	old, _ := account.Extra[groupDegradeMarker].(map[string]any)
	wasDegraded := old["degraded"] == true
	checked := time.Now().UTC().Format(time.RFC3339Nano)
	marker := map[string]any{
		"status": "normal", "degraded": result.Degraded, "group_id": groupID,
		"method": result.Method, "reason": result.Reason, "message": result.Message,
		"checked_at": checked, "trigger": state.Trigger, "probe_started_at": state.StartedAt,
		"probe_model": "gpt-6.2-astra", "auto_paused": pause,
	}
	if result.Degraded {
		marker["status"] = "degraded"
		marker["degraded_since"] = checked
		if since, ok := old["degraded_since"].(string); wasDegraded && ok && since != "" {
			marker["degraded_since"] = since
		}
	}
	if pause {
		marker["paused_at"] = checked
	} else if !account.Schedulable && old["auto_paused"] == true {
		marker["auto_paused"] = true
		marker["paused_at"] = old["paused_at"]
	}
	data, err := json.Marshal(marker)
	if err != nil {
		return false, err
	}
	// Check wall-clock lease expiry after all lock waits, not at tx start.
	res, err := client.ExecContext(ctx, `
		UPDATE accounts SET extra = COALESCE(extra, '{}'::jsonb) || jsonb_build_object('fast_degrade_check', $2::jsonb),
			schedulable = schedulable AND NOT $3, updated_at = clock_timestamp()
		WHERE id = $1 AND clock_timestamp() < to_timestamp($4)`, account.ID, string(data), pause, state.LeaseUntil)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return false, err
	} else if n != 1 {
		return false, service.ErrGroupDegradeStale
	}
	if pause {
		_, err := client.ExecContext(ctx, `
			INSERT INTO settings(key,value,updated_at)
			VALUES ($1,jsonb_build_object($2::text,floor(extract(epoch FROM clock_timestamp()))::bigint)::text,clock_timestamp())
			ON CONFLICT (key) DO UPDATE SET value=(settings.value::jsonb || EXCLUDED.value::jsonb)::text, updated_at=clock_timestamp()`,
			groupDegradeHistoryKey(groupID), strconv.FormatInt(account.ID, 10))
		if err != nil {
			return false, err
		}
	}
	changed := pause || result.Degraded != wasDegraded
	if changed {
		if err := enqueueSchedulerOutbox(ctx, client, service.SchedulerOutboxEventAccountChanged, &account.ID, nil, nil); err != nil {
			return false, err
		}
	}
	if tx != nil {
		if err := tx.Commit(); err != nil {
			return false, err
		}
		if changed {
			r.syncSchedulerAccountSnapshotDetached(ctx, account.ID)
		}
	}
	return pause, nil
}

// History is independent of today's group membership, and keyed by account ID.
func (r *accountRepository) GroupDegradeInterceptionStats(ctx context.Context, groupID int64) (service.GroupDegradeInterceptionStats, error) {
	var stats service.GroupDegradeInterceptionStats
	err := scanSingleRow(ctx, clientFromContext(ctx, r.client), `
		SELECT count(*), count(*) FILTER (WHERE (to_timestamp(h.value::bigint) AT TIME ZONE 'Asia/Shanghai')::date
			= (statement_timestamp() AT TIME ZONE 'Asia/Shanghai')::date)
		FROM settings s CROSS JOIN LATERAL jsonb_each_text(s.value::jsonb) h
		WHERE s.key = $1`, []any{groupDegradeHistoryKey(groupID)}, &stats.TotalAccounts, &stats.TodayAccounts)
	return stats, err
}
