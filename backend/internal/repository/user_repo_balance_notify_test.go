package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestBalanceNotifyRebindDoesNotTransferPrimaryOptIn(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name        string
		selfService bool
		extra       bool
		enabled     bool
	}{
		{"admin_primary_only", false, false, true},
		{"admin_with_extra", false, true, true},
		{"member_primary_only", true, false, true},
		{"member_with_extra", true, true, true},
		{"member_already_off", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, client := newUserEntRepo(t)
			user := &service.User{Email: "old@example.org", PasswordHash: "hash", Role: service.RoleUser, Status: service.StatusActive}
			require.NoError(t, repo.Create(ctx, user))
			extra := []service.NotifyEmailEntry{
				{Email: "extra@example.org", Verified: true, Disabled: !tc.extra},
				{Email: "unverified@example.org"},
			}
			require.NoError(t, client.User.UpdateOneID(user.ID).SetBalanceNotifyThresholdType("fixed_main").
				SetBalanceNotifyThreshold(9.99).SetBalanceNotifyEnabled(tc.enabled).
				SetBalanceNotifyExtraEmails(service.MarshalNotifyEmails(extra)).Exec(ctx))
			before, err := repo.GetByID(ctx, user.ID)
			require.NoError(t, err)
			user.Email = " OLD@example.org "
			require.NoError(t, repo.Update(ctx, user, service.UserUpdateFields{Email: true}))
			require.True(t, user.BalanceNotifyUsesPrimary())

			if tc.selfService {
				require.NoError(t, repo.WithUserProfileIdentityTx(ctx, func(txCtx context.Context) error {
					return repo.UpdateEmailWithAliasGuard(txCtx, user.ID, "new@example.org", "newhash")
				}))
			} else {
				user.Email = "new@example.org"
				require.NoError(t, repo.Update(ctx, user, service.UserUpdateFields{Email: true}))
				require.False(t, user.BalanceNotifyUsesPrimary())
			}
			// An older, already validated save may not re-enable a changed inbox.
			require.ErrorIs(t, repo.Update(ctx, before, service.UserUpdateFields{BalanceNotifySettings: true}),
				service.ErrBalanceNotifyRecipientsChanged)
			after, err := repo.GetByID(ctx, user.ID)
			require.NoError(t, err)
			require.Equal(t, "new@example.org", after.Email)
			require.False(t, after.BalanceNotifyUsesPrimary())
			require.Equal(t, tc.extra && tc.enabled, after.BalanceNotifyEnabled)
			require.Equal(t, 9.99, *after.BalanceNotifyThreshold)
			require.Equal(t, extra, after.BalanceNotifyExtraEmails)
		})
	}
}

type balanceOptOutSettings struct{ service.SettingRepository }

func (balanceOptOutSettings) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	// Simulate an opt-out of the only active (first) address, but not the newly enabled one.
	return map[string]string{keys[0]: "unsubscribed"}, nil
}

func TestBalanceNotifyAddressEditsRequirePriorActiveRecipient(t *testing.T) {
	ctx := context.Background()
	repo, client := newUserEntRepo(t)
	user := &service.User{Email: "member@example.org", PasswordHash: "hash", Role: service.RoleUser, Status: service.StatusActive}
	require.NoError(t, repo.Create(ctx, user))
	entries := []service.NotifyEmailEntry{
		{Email: "old@example.org", Verified: true},
		{Email: "new@example.org", Verified: true, Disabled: true},
	}
	require.NoError(t, client.User.UpdateOneID(user.ID).SetBalanceNotifyEnabled(true).
		SetBalanceNotifyExtraEmails(service.MarshalNotifyEmails(entries)).Exec(ctx))
	stale, err := repo.GetByID(ctx, user.ID)
	require.NoError(t, err)
	svc := service.NewUserService(repo, balanceOptOutSettings{}, nil, nil)
	require.NoError(t, svc.ToggleNotifyEmail(ctx, user.ID, entries[1].Email, false))
	require.NoError(t, svc.RemoveNotifyEmail(ctx, user.ID, entries[0].Email))
	require.ErrorIs(t, repo.Update(ctx, stale, service.UserUpdateFields{BalanceNotifySettings: true}),
		service.ErrBalanceNotifyRecipientsChanged)
	after, err := repo.GetByID(ctx, user.ID)
	require.NoError(t, err)
	require.False(t, after.BalanceNotifyEnabled)
	require.Equal(t, []service.NotifyEmailEntry{{Email: entries[1].Email, Verified: true}}, after.BalanceNotifyExtraEmails)

	// Editing the same list while the verified primary is active keeps it active.
	require.NoError(t, client.User.UpdateOneID(user.ID).SetBalanceNotifyEnabled(true).
		SetBalanceNotifyThresholdType("fixed_main").Exec(ctx))
	svc = service.NewUserService(repo, nil, nil, nil)
	require.NoError(t, svc.RemoveNotifyEmail(ctx, user.ID, entries[1].Email))
	after, err = repo.GetByID(ctx, user.ID)
	require.NoError(t, err)
	require.True(t, after.BalanceReminderEnabled(user.Email))
	require.Empty(t, after.BalanceNotifyExtraEmails)
}
