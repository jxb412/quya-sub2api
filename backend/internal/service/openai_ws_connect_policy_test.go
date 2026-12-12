//go:build unit

package service

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestOpenAIWSConnectAccountPolicy(t *testing.T) {
	for _, accountType := range []string{AccountTypeOAuth, AccountTypeSetupToken, AccountTypeAPIKey} {
		t.Run(accountType, func(t *testing.T) {
			account := &Account{Platform: PlatformOpenAI, Type: accountType}
			require.Equal(t, 5*time.Second, account.OpenAIWSConnectTimeout())
			require.Equal(t, 3, account.OpenAIWSConnectRetryCount())
			require.False(t, account.OpenAIWSHTTPReplayEnabled())
			require.Equal(t, time.Minute, account.OpenAIWSUnsupportedCacheTTL())
			account.Extra = map[string]any{
				OpenAIWSConnectTimeoutMSExtraKey:           json.Number("1"),
				OpenAIWSConnectRetryCountExtraKey:          float64(0),
				OpenAIWSHTTPReplayEnabledExtraKey:          true,
				OpenAIWSUnsupportedCacheTTLSecondsExtraKey: json.Number("1"),
			}
			require.NoError(t, validateOpenAIRetryPolicyExtra(account.Platform, account.Type, account.Extra))
			require.Equal(t, time.Millisecond, account.OpenAIWSConnectTimeout())
			require.Zero(t, account.OpenAIWSConnectRetryCount())
			require.True(t, account.OpenAIWSHTTPReplayEnabled())
			require.Equal(t, time.Second, account.OpenAIWSUnsupportedCacheTTL())
			account.Extra = map[string]any{
				OpenAIWSConnectTimeoutMSExtraKey:           60000,
				OpenAIWSConnectRetryCountExtraKey:          10,
				OpenAIWSHTTPReplayEnabledExtraKey:          false,
				OpenAIWSUnsupportedCacheEnabledExtraKey:    true,
				OpenAIWSUnsupportedCacheTTLSecondsExtraKey: 86400,
			}
			require.NoError(t, validateOpenAIRetryPolicyExtra(account.Platform, account.Type, account.Extra))
			require.Equal(t, time.Minute, account.OpenAIWSConnectTimeout())
			require.Equal(t, 10, account.OpenAIWSConnectRetryCount())
			require.False(t, account.OpenAIWSHTTPReplayEnabled())
			require.Equal(t, 24*time.Hour, account.OpenAIWSUnsupportedCacheTTL())
			account.Extra[OpenAIWSUnsupportedCacheEnabledExtraKey] = false
			require.Zero(t, account.OpenAIWSUnsupportedCacheTTL())
		})
	}
	for key, invalid := range map[string][]any{
		OpenAIWSConnectTimeoutMSExtraKey:           {nil, "5", false, 0, -1, 0.5, 60001},
		OpenAIWSConnectRetryCountExtraKey:          {nil, "1", false, -1, 1.5, 11},
		OpenAIWSHTTPReplayEnabledExtraKey:          {nil, "true", 1},
		OpenAIWSUnsupportedCacheEnabledExtraKey:    {nil, "true", 1},
		OpenAIWSUnsupportedCacheTTLSecondsExtraKey: {nil, true, "5", -1, 0, 0.5, 86401},
		OpenAIOAuth429RetryIntervalMSExtraKey:      {nil, "0", false, -1, 0.5, 60001},
	} {
		for _, value := range invalid {
			account := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{key: value}}
			err := validateOpenAIRetryPolicyExtra(account.Platform, account.Type, account.Extra)
			require.Equal(t, http.StatusBadRequest, infraerrors.Code(err), "%s=%v", key, value)
			require.Equal(t, 5*time.Second, account.OpenAIWSConnectTimeout())
			require.Equal(t, 3, account.OpenAIWSConnectRetryCount())
			require.False(t, account.OpenAIWSHTTPReplayEnabled())
			require.Equal(t, time.Minute, account.OpenAIWSUnsupportedCacheTTL())
			require.Equal(t, 500*time.Millisecond, account.OpenAIOAuth429RetryInterval())
		}
	}
}

func TestOpenAIWSConnectPolicyAdminWrites(t *testing.T) {
	ctx := t.Context()
	repo := &longContextBillingRepoStub{account: &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{
		OpenAIWSConnectTimeoutMSExtraKey:           175,
		OpenAIWSConnectRetryCountExtraKey:          0,
		OpenAIWSHTTPReplayEnabledExtraKey:          true,
		OpenAIWSUnsupportedCacheEnabledExtraKey:    false,
		OpenAIWSUnsupportedCacheTTLSecondsExtraKey: 300,
		OpenAIOAuth429RetryIntervalMSExtraKey:      0,
	}}}
	svc := &adminServiceImpl{accountRepo: repo}
	account, err := svc.UpdateAccount(ctx, 1, &UpdateAccountInput{Extra: map[string]any{"openai_disable_sync": true}})
	require.NoError(t, err)
	require.Equal(t, 175*time.Millisecond, account.OpenAIWSConnectTimeout())
	require.Zero(t, account.OpenAIWSConnectRetryCount())
	require.True(t, account.OpenAIWSHTTPReplayEnabled())
	require.Zero(t, account.OpenAIWSUnsupportedCacheTTL())
	require.Equal(t, 300, account.Extra[OpenAIWSUnsupportedCacheTTLSecondsExtraKey])
	require.Zero(t, account.OpenAIOAuth429RetryInterval())

	account, err = svc.UpdateAccount(ctx, 1, &UpdateAccountInput{Type: AccountTypeAPIKey, Extra: map[string]any{OpenAIWSHTTPReplayEnabledExtraKey: false}})
	require.NoError(t, err)
	require.NotContains(t, account.Extra, OpenAIOAuth429RetryIntervalMSExtraKey)
	require.Equal(t, 175*time.Millisecond, account.OpenAIWSConnectTimeout())
	require.Zero(t, account.OpenAIWSConnectRetryCount())
	require.False(t, account.OpenAIWSHTTPReplayEnabled())

	repo.accounts = []*Account{account, {ID: 2, Platform: PlatformAnthropic, Type: AccountTypeAPIKey}}
	bulk := &BulkUpdateAccountsInput{AccountIDs: []int64{1, 2}, Extra: map[string]any{OpenAIWSConnectRetryCountExtraKey: 0}}
	_, err = svc.BulkUpdateAccounts(ctx, bulk)
	require.Error(t, err)
	require.Zero(t, repo.bulkUpdateCalls)
	repo.accounts[1].Platform = PlatformOpenAI
	_, err = svc.BulkUpdateAccounts(ctx, bulk)
	require.NoError(t, err)
	require.Equal(t, map[string]any{OpenAIWSConnectRetryCountExtraKey: 0}, bulk.Extra)
}
