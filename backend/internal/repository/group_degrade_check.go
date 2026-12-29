package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

const (
	groupDegradeMarker      = "fast_degrade_check"
	groupDegradeResumeEpoch = "quya_degrade_resume_epoch"
)

// An explicit pause owns the decision even if the account was already paused.
// Change the marker in the same UPDATE as the scheduling/status flag, fencing
// any in-flight recheck that still holds the previous marker.
func groupDegradeRevokeSQL(extra string) string {
	return "(" + extra + `) || CASE
		WHEN platform = 'openai' AND type = 'oauth' AND parent_account_id IS NULL
		     AND jsonb_typeof(extra->'fast_degrade_check') = 'object'
		THEN jsonb_build_object('fast_degrade_check',
			((extra->'fast_degrade_check') - 'paused_at' - 'recheck_epoch' - 'recheck_since') ||
			'{"auto_paused":false}'::jsonb)
		ELSE '{}'::jsonb END`
}

// A manual false -> true transition fences even an older check which observed
// true before the pause. Do not treat routine usage or quota writes as resumes.
func groupDegradeResumeSQL(extra string) string {
	return groupDegradeRevokeSQL(extra) + ` || CASE
		WHEN platform = 'openai' AND type = 'oauth' AND parent_account_id IS NULL AND NOT schedulable
		THEN jsonb_build_object('quya_degrade_resume_epoch', gen_random_uuid()::text)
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
	}
	// Saving an unrelated field on an already-paused account is not a pause.
	if schedulable != account.Schedulable || account.Status != service.StatusActive {
		if m, ok := extra[groupDegradeMarker].(map[string]any); ok {
			m["auto_paused"] = false
			delete(m, "paused_at")
			delete(m, "recheck_epoch")
			delete(m, "recheck_since")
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

// Lock destinations against deletion/disable, then serialize account changes
// before taking any membership locks. FOR UPDATE also blocks new FK inserts.
func lockDegradeReassignment(ctx context.Context, client *dbent.Client, id int64, targets, originallyInactive []int64) error {
	var count int
	var requiresPrivacy, private bool
	err := scanSingleRow(ctx, client, `
		SELECT count(*), COALESCE(bool_or(require_privacy_set),false)
		FROM (SELECT require_privacy_set FROM groups
			WHERE id=ANY($1) AND platform='openai' AND deleted_at IS NULL
			  AND (status='active' OR (status='inactive' AND id=ANY($2)))
			ORDER BY id FOR SHARE) live`, []any{pq.Array(targets), pq.Array(originallyInactive)}, &count, &requiresPrivacy)
	if err != nil {
		return err
	}
	if count != len(targets) {
		return service.ErrGroupDegradeTargets
	}
	err = scanSingleRow(ctx, client, `
		SELECT COALESCE(extra->>'privacy_mode','')=$2 FROM accounts WHERE id=$1 FOR UPDATE`,
		[]any{id, service.PrivacyModeTrainingOff}, &private)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrGroupDegradeStale
	}
	if err != nil {
		return err
	}
	if requiresPrivacy && !private {
		return service.ErrGroupDegradeTargets
	}
	return nil
}

// Do not replace bindings edited during an in-flight probe. Comparing the
// original timestamps also catches a remove/re-add of the same group.
func verifyDegradeBindings(ctx context.Context, client *dbent.Client, account *service.Account) error {
	expected := make(map[int64]service.AccountGroup, len(account.AccountGroups))
	for _, binding := range account.AccountGroups {
		expected[binding.GroupID] = binding
	}
	if len(expected) != len(account.GroupIDs) || len(expected) != len(account.AccountGroups) {
		return service.ErrGroupDegradeStale
	}
	for _, id := range account.GroupIDs {
		if _, ok := expected[id]; !ok {
			return service.ErrGroupDegradeStale
		}
	}
	rows, err := client.QueryContext(ctx, `
		SELECT group_id, priority, created_at FROM account_groups
		WHERE account_id=$1 ORDER BY group_id FOR UPDATE`, account.ID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var priority int
		var created time.Time
		if err := rows.Scan(&id, &priority, &created); err != nil {
			return err
		}
		original, ok := expected[id]
		if !ok || !original.CreatedAt.Equal(created) || original.Priority != priority {
			return service.ErrGroupDegradeStale
		}
		delete(expected, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(expected) != 0 {
		return service.ErrGroupDegradeStale
	}
	return nil
}

func reassignDegradedAccount(ctx context.Context, client *dbent.Client, account *service.Account, source int64, targets []int64) error {
	if !slices.Contains(account.GroupIDs, source) {
		return service.ErrGroupDegradeStale
	}
	if err := verifyDegradeBindings(ctx, client, account); err != nil {
		return err
	}
	// Retain an existing destination binding (including priority and age).
	_, err := client.ExecContext(ctx, `
		INSERT INTO account_groups(account_id,group_id,priority)
		SELECT $1, id, ord::integer FROM unnest($2::bigint[]) WITH ORDINALITY AS dst(id,ord)
		ON CONFLICT (account_id,group_id) DO NOTHING`, account.ID, pq.Array(targets))
	if err != nil {
		return err
	}
	_, err = client.ExecContext(ctx, `
		DELETE FROM account_groups WHERE account_id=$1 AND NOT (group_id=ANY($2))`, account.ID, pq.Array(targets))
	return err
}

// ApplyGroupDegradeResult commits the marker, any pause or move, history and the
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
	move := result.Degraded && account.Schedulable && len(guard.ReassignGroupIDs) != 0
	if move {
		if err := lockDegradeReassignment(ctx, client, account.ID, guard.ReassignGroupIDs, nil); err != nil {
			return false, err
		}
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
		Policy       service.GroupDegradePolicy `json:"policy"`
		RunID        string                     `json:"run_id"`
		LeaseUntil   int64                      `json:"lease_until"`
		Trigger      string                     `json:"trigger"`
		RecheckEpoch string                     `json:"recheck_epoch"`
		StartedAt    string                     `json:"started_at"`
	}
	if json.Unmarshal([]byte(raw), &state) != nil || !state.Policy.Enabled || state.Policy.Revision != guard.Revision || state.RunID != guard.RunID {
		return false, service.ErrGroupDegradeStale
	}
	if state.Trigger == "recovery" || service.GroupDegradePendingMove(account) {
		return false, service.ErrGroupDegradeStale
	}

	if !state.Policy.ValidReassignment(groupID) || !slices.Equal(state.Policy.ReassignGroupIDs, guard.ReassignGroupIDs) ||
		state.Policy.EnableSyncOnReassign != guard.EnableSyncOnReassign {
		return false, service.ErrGroupDegradeStale
	}
	pause := result.Degraded && state.Policy.AutoPause && account.Schedulable
	old, _ := account.Extra[groupDegradeMarker].(map[string]any)
	if guard.Recheck != (state.Trigger == "recheck") || (result.Inconclusive && !guard.Recheck) {
		return false, service.ErrGroupDegradeStale
	}
	if guard.Recheck {
		due, ok := service.GroupDegradeRecheckAt(account, groupID, state.RecheckEpoch, state.Policy)
		if !ok || due.After(time.Now()) || !guard.IncludePaused {
			return false, service.ErrGroupDegradeStale
		}
	} else if !account.Schedulable && old["auto_paused"] == true && old["recheck_epoch"] != nil {
		// Manual probes must not clear a pending recheck. An obsolete grant
		// from this group can be dropped after its rule was switched off.
		var owner struct {
			GroupID int64 `json:"group_id"`
		}
		if old["recheck_epoch"] == state.RecheckEpoch || json.Unmarshal(previous, &owner) != nil || owner.GroupID != groupID {
			return false, nil
		}
	}
	resume := guard.Recheck && !result.Degraded && !result.Inconclusive
	wasDegraded := old["degraded"] == true
	checked := time.Now().UTC().Format(time.RFC3339Nano)
	marker := map[string]any{
		"status": "normal", "degraded": result.Degraded, "group_id": groupID,
		"method": result.Method, "reason": result.Reason, "message": result.Message,
		"checked_at": checked, "trigger": state.Trigger, "probe_started_at": state.StartedAt,
		"probe_model": service.GroupDegradeProbeModel, "auto_paused": pause,
	}
	if state.Policy.AnswerRetryOnce {
		marker["answer_retry_once"] = true
	}
	if state.Policy.KnowledgeDateRetries > 0 {
		marker["knowledge_date_retries"] = state.Policy.KnowledgeDateRetries
	}
	switch {
	case state.Policy.Mode == "profiled":
		// Use the locked policy that authorized this verdict. A quick check
		// that passed never ran the optional follow-up questions.
		checks := state.Policy.Checks
		if len(checks) == 0 {
			return false, service.ErrGroupDegradeStale
		}
		if state.Policy.VerifyAnswer && strings.HasSuffix(result.Method, "_questions") {
			checks = []string{"quick", "answer"}
		}
		profiles := make(map[string]service.GroupDegradeProfile, len(checks))
		for _, key := range checks {
			profiles[key] = state.Policy.CheckProfile(key)
		}
		marker["checks"], marker["check_profiles"] = checks, profiles
		marker["probe_model"] = profiles[checks[0]].Model
		if state.Policy.AnswerQuestion != "" {
			marker["answer_question"] = state.Policy.AnswerQuestion
		}
		if checks[0] == "quick" && len(checks) > 1 {
			marker["answer_model"] = profiles[checks[1]].Model
		}
	case state.Policy.Mode == "custom":
		marker["checks"] = state.Policy.Checks
		if state.Policy.AnswerQuestion != "" {
			marker["answer_question"] = state.Policy.AnswerQuestion
		}
		if slices.Contains(state.Policy.Checks, "quick") {
			marker["answer_model"] = service.GroupDegradeAnswerModel
		} else {
			marker["probe_model"] = service.GroupDegradeAnswerModel
		}
	case state.Policy.Mode == "both":
		marker["answer_model"] = service.GroupDegradeAnswerModel
	case state.Policy.Mode == "answer" || result.Method == service.GroupDegradeAnswerMethod:
		// Quick confirmation can also pass without entering the answer check.
		marker["probe_model"] = service.GroupDegradeAnswerModel
	}
	if result.Degraded {
		marker["status"] = "degraded"
		marker["degraded_since"] = checked
		if since, ok := old["degraded_since"].(string); wasDegraded && ok && since != "" {
			marker["degraded_since"] = since
		}
	}
	if move {
		if err := reassignDegradedAccount(ctx, client, account, groupID, state.Policy.ReassignGroupIDs); err != nil {
			return false, err
		}
		marker["reassigned_group_ids"] = state.Policy.ReassignGroupIDs
		snapshot, err := degradeMoveSnapshot(ctx, client, account, state.Policy.EnableSyncOnReassign)
		if err != nil {
			return false, err
		}
		marker["restoration"] = snapshot
	} else if pause {
		marker["paused_at"] = checked
		if state.Policy.RecheckMinutes > 0 && state.RecheckEpoch != "" {
			marker["recheck_epoch"] = state.RecheckEpoch
			marker["recheck_since"] = checked
		}
	} else if !resume && !account.Schedulable && old["auto_paused"] == true {
		if result.Inconclusive {
			// Keep the last definite diagnosis, never store transport errors.
			marker = maps.Clone(old)
		}
		if guard.Recheck {
			marker["recheck_epoch"] = state.RecheckEpoch
			marker["recheck_since"] = checked
		}
		marker["auto_paused"] = true
		marker["paused_at"] = old["paused_at"]
	}
	data, err := json.Marshal(marker)
	if err != nil {
		return false, err
	}
	// Check wall-clock lease expiry after all lock waits, not at tx start.
	// Clear only the client sync restriction on the live row, together with
	// the successful move. Transport settings and other concurrent edits stay intact.
	update := `
		UPDATE accounts SET extra = COALESCE(CASE WHEN $5 THEN extra - 'openai_disable_sync' ELSE extra END, '{}'::jsonb)
				|| jsonb_build_object('fast_degrade_check', $2::jsonb),
			schedulable = schedulable AND NOT $3, updated_at = clock_timestamp()
		WHERE id = $1 AND clock_timestamp() < to_timestamp($4)`
	args := []any{account.ID, string(data), pause, state.LeaseUntil, move && state.Policy.EnableSyncOnReassign}
	if resume {
		// A fresh resume epoch invalidates pre-pause failure streaks in every group.
		// Eligibility can change between the start of the probe and this write.
		update = `UPDATE accounts SET extra=extra || jsonb_build_object('fast_degrade_check',$2::jsonb,
			'quya_degrade_resume_epoch',gen_random_uuid()::text), schedulable=TRUE,updated_at=clock_timestamp()
			WHERE id=$1 AND NOT schedulable AND status='active' AND deleted_at IS NULL
			AND (NOT auto_pause_on_expired OR expires_at IS NULL OR expires_at>clock_timestamp())
			AND (overload_until IS NULL OR overload_until<=clock_timestamp())
			AND (rate_limit_reset_at IS NULL OR rate_limit_reset_at<=clock_timestamp())
			AND (temp_unschedulable_until IS NULL OR temp_unschedulable_until<=clock_timestamp())
			AND clock_timestamp()<to_timestamp($3)`
		args = []any{account.ID, string(data), state.LeaseUntil}
	}
	res, err := client.ExecContext(ctx, update, args...)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return false, err
	} else if n != 1 {
		return false, service.ErrGroupDegradeStale
	}
	if pause || move {
		_, err := client.ExecContext(ctx, `
			INSERT INTO settings(key,value,updated_at)
			VALUES ($1,jsonb_build_object($2::text,floor(extract(epoch FROM clock_timestamp()))::bigint)::text,clock_timestamp())
			ON CONFLICT (key) DO UPDATE SET value=(settings.value::jsonb || EXCLUDED.value::jsonb)::text, updated_at=clock_timestamp()`,
			groupDegradeHistoryKey(groupID), strconv.FormatInt(account.ID, 10))
		if err != nil {
			return false, err
		}
	}
	changed := pause || move || resume || (!result.Inconclusive && result.Degraded != wasDegraded)
	if changed {
		event := service.SchedulerOutboxEventAccountChanged
		var payload any
		if move {
			event = service.SchedulerOutboxEventAccountGroupsChanged
			payload = buildSchedulerGroupPayload(mergeGroupIDs(account.GroupIDs, state.Policy.ReassignGroupIDs))
		}
		if err := enqueueSchedulerOutbox(ctx, client, event, &account.ID, nil, payload); err != nil {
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
