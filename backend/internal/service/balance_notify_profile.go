package service

import (
	"context"
	"math"
	"net/mail"
	"slices"
	"strconv"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// The legacy enabled flag defaults to true, even on accounts that have never
// opted in. Only this explicit fixed-amount variant may target the login email.
// Store no address here: eligibility follows the current verified identity.
const thresholdTypeFixedMain = "fixed_main"

func (u *User) BalanceNotifyUsesPrimary() bool {
	return u.BalanceNotifyThresholdType == thresholdTypeFixedMain
}

func (u *User) BalanceThresholdType() string {
	if u.BalanceNotifyUsesPrimary() {
		return thresholdTypeFixed
	}
	return u.BalanceNotifyThresholdType
}

func (u *User) BalanceReminderEnabled(primaryEmail string, excluded ...string) bool {
	if !u.BalanceNotifyEnabled {
		return false
	}
	if !u.BalanceNotifyUsesPrimary() {
		primaryEmail = ""
	}
	entries := []NotifyEmailEntry{{Email: primaryEmail, Verified: true}}
	for _, email := range filterVerifiedEmails(append(entries, u.BalanceNotifyExtraEmails...)) {
		if !slices.ContainsFunc(excluded, func(other string) bool { return strings.EqualFold(email, other) }) {
			return true
		}
	}
	return false
}

func balanceProfileAddresses(user *User, primary string) []string {
	entries := []NotifyEmailEntry{{Email: primary, Verified: true}}
	for _, entry := range user.BalanceNotifyExtraEmails {
		entry.Disabled = false // Show opt-outs even on disabled addresses.
		entries = append(entries, entry)
	}
	return filterVerifiedEmails(entries)
}

func balancePreferenceKeys(addresses []string) []string {
	keys := make([]string, 0, 2*len(addresses))
	for _, address := range addresses {
		keys = append(keys, notificationEmailPreferenceKey(NotificationEmailEventBalanceLow, address),
			legacyNotificationEmailPreferenceKey(NotificationEmailEventBalanceLow, address))
	}
	return keys
}

func balanceUnsubscribed(addresses []string, settings map[string]string) []string {
	var excluded []string
	for _, address := range addresses {
		preference, ok := settings[notificationEmailPreferenceKey(NotificationEmailEventBalanceLow, address)]
		if !ok {
			preference = settings[legacyNotificationEmailPreferenceKey(NotificationEmailEventBalanceLow, address)]
		}
		if strings.EqualFold(strings.TrimSpace(preference), "unsubscribed") {
			excluded = append(excluded, address)
		}
	}
	return excluded
}

func balanceNotifySender(settings map[string]string) string {
	if strings.TrimSpace(settings[SettingKeySMTPHost]) == "" {
		return ""
	}
	from, err := mail.ParseAddress(strings.TrimSpace(settings[SettingKeySMTPFrom]))
	if err != nil {
		return ""
	}
	return from.Address
}

func verifiedBalancePrimary(user *User, records []UserAuthIdentityRecord) string {
	if user == nil {
		return ""
	}
	email := strings.TrimSpace(user.Email)
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || isReservedEmail(strings.ToLower(email)) {
		return ""
	}
	for _, r := range records {
		if r.ProviderType == "email" && r.VerifiedAt != nil && !r.VerifiedAt.IsZero() &&
			strings.EqualFold(strings.TrimSpace(r.ProviderSubject), email) {
			return email
		}
	}
	return ""
}

func (req UpdateProfileRequest) changesBalanceNotify() bool {
	return req.BalanceNotifyEnabled != nil || req.BalanceNotifyThreshold != nil || req.BalanceNotifyPrimary != nil
}

func validBalanceNotifyAmount(v float64) bool {
	if math.IsNaN(v) || v < 0.01 || v > 999999999999.99 {
		return false
	}
	_, fraction, _ := strings.Cut(strconv.FormatFloat(v, 'f', -1, 64), ".")
	return len(fraction) <= 2
}

func (s *UserService) applyBalanceNotifyChoice(ctx context.Context, user *User, req UpdateProfileRequest) error {
	if req.BalanceNotifyThreshold != nil && !validBalanceNotifyAmount(*req.BalanceNotifyThreshold) {
		// Legacy clients clear the amount with zero to use the administrator's default.
		if *req.BalanceNotifyThreshold != 0 || req.BalanceNotifyPrimary != nil || user.BalanceNotifyUsesPrimary() {
			return infraerrors.BadRequest("INVALID_BALANCE_NOTIFY_THRESHOLD", "Enter a positive balance amount with at most two decimal places")
		}
	}
	if req.BalanceNotifyPrimary == nil {
		return nil
	}
	if req.BalanceNotifyEnabled == nil || !*req.BalanceNotifyEnabled || req.BalanceNotifyThreshold == nil {
		return infraerrors.BadRequest("INVALID_BALANCE_NOTIFY_SETTINGS", "Enable notifications and specify the balance amount together")
	}
	if s.settingRepo == nil {
		return ErrEmailNotConfigured
	}
	primary := ""
	if *req.BalanceNotifyPrimary {
		records, err := s.listUserAuthIdentities(ctx, user.ID)
		if err != nil {
			return err
		}
		primary = verifiedBalancePrimary(user, records)
		if primary == "" {
			return infraerrors.BadRequest("BALANCE_NOTIFY_PRIMARY_UNVERIFIED", "Verify your account email first")
		}
		user.BalanceNotifyThresholdType = thresholdTypeFixedMain
	} else {
		user.BalanceNotifyThresholdType = thresholdTypeFixed
	}
	addresses := balanceProfileAddresses(user, primary)
	keys := []string{SettingKeyBalanceLowNotifyEnabled, SettingKeySMTPHost, SettingKeySMTPFrom}
	settings, err := s.settingRepo.GetMultiple(ctx, append(keys, balancePreferenceKeys(addresses)...))
	if err != nil {
		return err
	}
	if settings[SettingKeyBalanceLowNotifyEnabled] != "true" || balanceNotifySender(settings) == "" {
		return infraerrors.BadRequest("BALANCE_NOTIFY_UNAVAILABLE", "Balance reminder emails are unavailable")
	}
	user.BalanceNotifyEnabled = true
	if !user.BalanceReminderEnabled(primary, balanceUnsubscribed(addresses, settings)...) {
		return infraerrors.BadRequest("BALANCE_NOTIFY_NO_RECIPIENT", "Select at least one verified notification email that has not unsubscribed")
	}
	return nil
}

func (s *UserService) saveBalanceNotifyEmails(ctx context.Context, user *User) error {
	if err := s.userRepo.Update(ctx, user, UserUpdateFields{BalanceNotifyExtraEmails: true}); err != nil {
		return err
	}
	if s.authCacheInvalidator != nil {
		s.authCacheInvalidator.InvalidateAuthCacheByUserID(ctx, user.ID)
	}
	return nil
}
