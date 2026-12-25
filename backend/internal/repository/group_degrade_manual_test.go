package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

const manualDegradeFixture = `UPDATE accounts
	SET schedulable=false, status='active', updated_at=clock_timestamp(), extra='{
		"keep":true,
		"fast_degrade_check":{"group_id":20,"degraded":true,"reason":"model","auto_paused":true,
			"paused_at":"2020-01-01T00:00:00Z","recheck_since":"2020-01-01T00:00:00Z","recheck_epoch":"original"}
	}'::jsonb WHERE id IN (1,2)`

func requireDegradeRecheckRevoked(t *testing.T, a *service.Account) {
	t.Helper()
	require.Equal(t, true, a.Extra["keep"])
	m, ok := a.Extra[groupDegradeMarker].(map[string]any)
	require.True(t, ok)
	require.Equal(t, true, m["degraded"])
	require.Equal(t, "model", m["reason"])
	require.Equal(t, false, m["auto_paused"])
	require.NotContains(t, m, "paused_at")
	require.NotContains(t, m, "recheck_since")
	require.NotContains(t, m, "recheck_epoch")
}

func TestGroupDegradePostgresManualSchedulingRevokesRecheck(t *testing.T) {
	db, r, guard := groupDegradePostgres(t)
	guard.IncludePaused = true
	guard.Recheck = true
	_, err := db.Exec(`UPDATE settings SET value=(jsonb_set(value::jsonb, '{policy,recheck_minutes}', '1'::jsonb)
		|| '{"trigger":"recheck","recheck_epoch":"original"}'::jsonb)::text WHERE key='quya_group_degrade:20'`)
	require.NoError(t, err)
	// Prove this same grant and successful verdict would otherwise resume.
	_, err = db.Exec(manualDegradeFixture)
	require.NoError(t, err)
	_, err = r.ApplyGroupDegradeResult(t.Context(), groupDegradeSnapshot(t, db, 1), 20, guard, service.GroupDegradeResult{})
	require.NoError(t, err)
	require.True(t, groupDegradeSnapshot(t, db, 1).Schedulable)
	for _, tc := range []struct {
		name         string
		bulk, resume bool
	}{
		{"pause already paused", false, false},
		{"resume", false, true},
		{"bulk pause already paused", true, false},
		{"bulk resume", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			_, err := db.Exec(manualDegradeFixture)
			require.NoError(t, err)
			old := groupDegradeSnapshot(t, db, 1)
			if tc.bulk {
				n, err := r.BulkUpdate(ctx, []int64{1, 2}, service.AccountBulkUpdate{
					Schedulable: &tc.resume,
					Extra:       map[string]any{"other": true, groupDegradeMarker: map[string]any{"recheck_epoch": "forged"}},
				})
				require.NoError(t, err)
				require.EqualValues(t, 2, n)
				other := groupDegradeSnapshot(t, db, 2)
				requireDegradeRecheckRevoked(t, other)
				require.Equal(t, true, other.Extra["other"])
			} else {
				require.NoError(t, r.SetSchedulable(ctx, 1, tc.resume))
			}
			a := groupDegradeSnapshot(t, db, 1)
			require.Equal(t, tc.resume, a.Schedulable)
			requireDegradeRecheckRevoked(t, a)
			if tc.resume {
				require.NotEmpty(t, a.Extra[groupDegradeResumeEpoch])
			} else {
				require.NotContains(t, a.Extra, groupDegradeResumeEpoch)
			}
			// A successful probe started before the manual action must not
			// restore the old authorization, even if schedulable stayed false.
			_, err = r.ApplyGroupDegradeResult(ctx, old, 20, guard, service.GroupDegradeResult{})
			require.ErrorIs(t, err, service.ErrGroupDegradeStale)
			require.NoError(t, preserveGroupDegradeState(ctx, r.client, old))
			require.Equal(t, tc.resume, old.Schedulable)
			requireDegradeRecheckRevoked(t, old)
		})
	}
}

func TestGroupDegradePostgresErrorsRevokeRecheck(t *testing.T) {
	db, r, _ := groupDegradePostgres(t)
	_, err := db.Exec("ALTER TABLE accounts ADD COLUMN IF NOT EXISTS error_message TEXT")
	require.NoError(t, err)
	for _, action := range []string{"error", "credential error", "bulk disable", "bulk error"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			_, err := db.Exec(manualDegradeFixture)
			require.NoError(t, err)
			switch action {
			case "error":
				require.NoError(t, r.SetError(ctx, 1, "test"))
			case "credential error":
				ok, err := r.SetOpenAIOAuthErrorIfCredentialsUnchanged(ctx, 1, map[string]any{}, nil, "test")
				require.NoError(t, err)
				require.True(t, ok)
			default:
				status := service.StatusDisabled
				if action == "bulk error" {
					status = service.StatusError
				}
				n, err := r.BulkUpdate(ctx, []int64{1}, service.AccountBulkUpdate{Status: &status})
				require.NoError(t, err)
				require.EqualValues(t, 1, n)
			}
			requireDegradeRecheckRevoked(t, groupDegradeSnapshot(t, db, 1))
			// Clearing the unrelated error must not restore permission to resume.
			require.NoError(t, r.ClearError(ctx, 1))
			a := groupDegradeSnapshot(t, db, 1)
			require.False(t, a.Schedulable)
			requireDegradeRecheckRevoked(t, a)
		})
	}
}

func TestGroupDegradePostgresAccountEditProtectsRecheck(t *testing.T) {
	db, r, _ := groupDegradePostgres(t)
	ctx := t.Context()
	_, err := db.Exec(manualDegradeFixture)
	require.NoError(t, err)
	before := groupDegradeSnapshot(t, db, 1)
	// A routine update must neither cancel a real pause nor inject a new grant.
	n, err := r.BulkUpdate(ctx, []int64{1}, service.AccountBulkUpdate{Extra: map[string]any{
		"other": true, groupDegradeMarker: map[string]any{"recheck_epoch": "forged"},
	}})
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	after := groupDegradeSnapshot(t, db, 1)
	require.Equal(t, before.Extra[groupDegradeMarker], after.Extra[groupDegradeMarker])
	require.Equal(t, true, after.Extra["other"])
	for _, status := range []string{service.StatusActive, service.StatusDisabled, service.StatusError} {
		a := groupDegradeSnapshot(t, db, 1)
		a.Extra = map[string]any{"keep": true}
		a.Status = status
		require.NoError(t, preserveGroupDegradeState(ctx, r.client, a))
		if status == service.StatusActive {
			require.Equal(t, before.Extra[groupDegradeMarker], a.Extra[groupDegradeMarker])
		} else {
			requireDegradeRecheckRevoked(t, a)
		}
	}
	after.Schedulable = true
	require.NoError(t, preserveGroupDegradeState(ctx, r.client, after))
	requireDegradeRecheckRevoked(t, after)
	require.NotEmpty(t, after.Extra[groupDegradeResumeEpoch])
}
