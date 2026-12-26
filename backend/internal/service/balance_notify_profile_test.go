//go:build unit

package service

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBalanceNotifyOptInAndVerifiedRecipients(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	user := &User{ID: 14, Status: StatusActive, Email: "member@example.org", BalanceNotifyEnabled: true, BalanceNotifyThresholdType: "fixed"}
	settings := &mockUserSettingRepo{values: map[string]string{
		SettingKeySMTPHost: "mail.internal", SettingKeySMTPFrom: "alerts@example.org", SettingKeyBalanceLowNotifyEnabled: "true",
	}}
	repo := &mockUserRepo{getByIDUser: user}
	cache := &mockAuthCacheInvalidator{}
	svc := NewUserService(repo, settings, cache, nil)
	deliver := &BalanceNotifyService{userRepo: repo}
	req := UpdateProfileRequest{BalanceNotifyEnabled: boolPtr(true), BalanceNotifyPrimary: boolPtr(true), BalanceNotifyThreshold: float64Ptr(19.99)}
	for _, id := range []UserAuthIdentityRecord{
		{ProviderType: "email", ProviderSubject: user.Email},
		{ProviderType: "email", ProviderSubject: "old@example.org", VerifiedAt: &now},
		{ProviderType: "oidc", ProviderSubject: user.Email, VerifiedAt: &now},
	} {
		repo.identities = []UserAuthIdentityRecord{id}
		_, err := svc.UpdateProfile(ctx, user.ID, req)
		require.Error(t, err)
	}
	require.Empty(t, cache.invalidatedUserIDs)
	repo.identities = []UserAuthIdentityRecord{{ProviderType: "email", ProviderSubject: "Member@example.org", VerifiedAt: &now}}
	profile, err := svc.GetProfileIdentitySummaries(ctx, user.ID, user)
	require.NoError(t, err)
	require.Equal(t, user.Email, profile.BalanceNotifyPrimaryEmail)
	require.Equal(t, "alerts@example.org", profile.BalanceNotifySender)
	require.False(t, user.BalanceReminderEnabled(profile.BalanceNotifyPrimaryEmail))
	require.Empty(t, deliver.balanceRecipientsForDelivery(ctx, user))
	saved, err := svc.UpdateProfile(ctx, user.ID, req)
	require.NoError(t, err)
	require.True(t, saved.BalanceReminderEnabled(user.Email))
	require.Equal(t, "fixed", saved.BalanceThresholdType())
	require.Equal(t, []string{user.Email}, deliver.balanceRecipientsForDelivery(ctx, saved))
	saved.BalanceNotifyExtraEmails = []NotifyEmailEntry{
		{Email: "MEMBER@example.org", Verified: true}, {Email: "backup@example.org", Verified: true},
		{Email: "disabled@example.org", Verified: true, Disabled: true}, {Email: "pending@example.org"},
	}
	require.Equal(t, []string{user.Email, "backup@example.org"}, deliver.balanceRecipientsForDelivery(ctx, saved))
	saved.BalanceNotifyExtraEmails = nil
	repo.identities = nil
	require.Empty(t, deliver.balanceRecipientsForDelivery(ctx, saved))
	repo.getByIDUser = saved
	settings.values[SettingKeyBalanceLowNotifyEnabled] = "false"
	off, err := svc.UpdateProfile(ctx, saved.ID, UpdateProfileRequest{BalanceNotifyEnabled: boolPtr(false)})
	require.NoError(t, err)
	require.False(t, off.BalanceNotifyEnabled)
	require.True(t, off.BalanceNotifyUsesPrimary())
	require.Equal(t, 19.99, *off.BalanceNotifyThreshold)
	require.Equal(t, []int64{14, 14}, cache.invalidatedUserIDs)
}

func TestBalanceNotifyAmountAndSender(t *testing.T) {
	for _, amount := range []float64{0.01, 0.07, 19.99, 999999999999.99} {
		require.True(t, validBalanceNotifyAmount(amount))
	}
	for _, amount := range []float64{-1, 0, 0.009, 5.001, 1e12, math.NaN(), math.Inf(1)} {
		require.False(t, validBalanceNotifyAmount(amount))
	}
	for _, from := range []string{"", "invalid", "a@example.org,b@example.org", "a@example.org\r\nBcc: b@example.org"} {
		require.Empty(t, balanceNotifySender(map[string]string{SettingKeySMTPHost: "mail", SettingKeySMTPFrom: from}))
	}
}

func TestBalanceNotifyExtraOnlyHonorsUnsubscribeAndGlobalSwitch(t *testing.T) {
	ctx := context.Background()
	const to = "backup@example.org"
	user := &User{ID: 11, Status: StatusActive, BalanceNotifyExtraEmails: []NotifyEmailEntry{
		{Email: to, Verified: true}, {Email: "pending@example.org"}, {Email: "off@example.org", Verified: true, Disabled: true},
	}}
	repo := &mockUserRepo{getByIDUser: user}
	settings := &mockUserSettingRepo{values: map[string]string{
		SettingKeySMTPHost: "mail.internal", SettingKeySMTPFrom: "alerts@example.org",
	}}
	svc := NewUserService(repo, settings, nil, nil)
	req := UpdateProfileRequest{BalanceNotifyEnabled: boolPtr(true), BalanceNotifyPrimary: boolPtr(false), BalanceNotifyThreshold: float64Ptr(10)}
	_, err := svc.UpdateProfile(ctx, user.ID, req)
	require.Error(t, err)
	settings.values[SettingKeyBalanceLowNotifyEnabled] = "true"
	for _, key := range balancePreferenceKeys([]string{to}) {
		settings.values[key] = "unsubscribed"
		profile, err := svc.GetProfileIdentitySummaries(ctx, user.ID, user)
		require.NoError(t, err)
		require.Equal(t, []string{to}, profile.BalanceNotifyUnsubscribed)
		_, err = svc.UpdateProfile(ctx, user.ID, req)
		require.Error(t, err)
		delete(settings.values, key)
	}
	require.Zero(t, repo.updateCalls)
	saved, err := svc.UpdateProfile(ctx, user.ID, req)
	require.NoError(t, err)
	require.True(t, saved.BalanceReminderEnabled(""))
	require.False(t, saved.BalanceReminderEnabled("", "BACKUP@example.org"))
	require.False(t, saved.BalanceNotifyUsesPrimary())
}
