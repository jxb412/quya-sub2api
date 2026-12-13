//go:build unit

package service

import (
	"encoding/json"
	"math"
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
			require.Equal(t, 0.9, account.OpenAIWSDialRate())
			require.Equal(t, 2, account.OpenAIWSDialBurst())
			require.Equal(t, 2, account.OpenAIWSDialConcurrent())
			require.False(t, account.OpenAIWSHTTPReplayEnabled())
			require.Equal(t, time.Minute, account.OpenAIWSUnsupportedCacheTTL())
			account.Extra = map[string]any{
				OpenAIWSConnectTimeoutMSExtraKey:           json.Number("1"),
				OpenAIWSConnectRetryCountExtraKey:          float64(0),
				OpenAIWSDialRateExtraKey:                   json.Number("0.1"),
				OpenAIWSDialBurstExtraKey:                  float64(1),
				OpenAIWSDialConcurrentExtraKey:             json.Number("100"),
				OpenAIWSHTTPReplayEnabledExtraKey:          true,
				OpenAIWSUnsupportedCacheTTLSecondsExtraKey: json.Number("1"),
			}
			require.NoError(t, validateOpenAIRetryPolicyExtra(account.Platform, account.Type, account.Extra))
			require.Equal(t, time.Millisecond, account.OpenAIWSConnectTimeout())
			require.Zero(t, account.OpenAIWSConnectRetryCount())
			require.Equal(t, 0.1, account.OpenAIWSDialRate())
			require.Equal(t, 1, account.OpenAIWSDialBurst())
			require.Equal(t, 100, account.OpenAIWSDialConcurrent())
			require.True(t, account.OpenAIWSHTTPReplayEnabled())
			require.Equal(t, time.Second, account.OpenAIWSUnsupportedCacheTTL())
			account.Extra = map[string]any{
				OpenAIWSConnectTimeoutMSExtraKey:           60000,
				OpenAIWSConnectRetryCountExtraKey:          10,
				OpenAIWSDialRateExtraKey:                   100,
				OpenAIWSDialBurstExtraKey:                  100,
				OpenAIWSDialConcurrentExtraKey:             1,
				OpenAIWSHTTPReplayEnabledExtraKey:          false,
				OpenAIWSUnsupportedCacheEnabledExtraKey:    true,
				OpenAIWSUnsupportedCacheTTLSecondsExtraKey: 86400,
			}
			require.NoError(t, validateOpenAIRetryPolicyExtra(account.Platform, account.Type, account.Extra))
			require.Equal(t, time.Minute, account.OpenAIWSConnectTimeout())
			require.Equal(t, 10, account.OpenAIWSConnectRetryCount())
			require.Equal(t, 100.0, account.OpenAIWSDialRate())
			require.Equal(t, 100, account.OpenAIWSDialBurst())
			require.Equal(t, 1, account.OpenAIWSDialConcurrent())
			require.False(t, account.OpenAIWSHTTPReplayEnabled())
			require.Equal(t, 24*time.Hour, account.OpenAIWSUnsupportedCacheTTL())
			account.Extra[OpenAIWSUnsupportedCacheEnabledExtraKey] = false
			require.Zero(t, account.OpenAIWSUnsupportedCacheTTL())
		})
	}
	for key, invalid := range map[string][]any{
		OpenAIWSConnectTimeoutMSExtraKey:           {nil, "5", false, 0, -1, 0.5, 60001},
		OpenAIWSConnectRetryCountExtraKey:          {nil, "1", false, -1, 1.5, 11},
		OpenAIWSDialRateExtraKey:                   {nil, "0.9", true, 0, 0.09, 100.1, math.NaN(), math.Inf(1), math.Inf(-1), json.Number("1e999")},
		OpenAIWSDialBurstExtraKey:                  {nil, "1", true, 0, 1.5, 101},
		OpenAIWSDialConcurrentExtraKey:             {nil, "1", false, 0, 2.1, 101},
		OpenAIWSHTTPReplayEnabledExtraKey:          {nil, "true", 1},
		OpenAIWSUnsupportedCacheEnabledExtraKey:    {nil, "true", 1},
		OpenAIWSUnsupportedCacheTTLSecondsExtraKey: {nil, true, "5", -1, 0, 0.5, 86401},
		OpenAIWS403BackoffEnabledExtraKey:          {nil, "true", 1},
		OpenAIWS403ThresholdExtraKey:               {nil, "1", false, 0, -1, 1.5, 101},
		OpenAIWS403WindowMSExtraKey:                {nil, "1", false, 0, -1, 1.5, 600001},
		OpenAIWS403BackoffMSExtraKey:               {nil, "1", false, 0, -1, 1.5, 600001},
		OpenAIOAuth429RetryIntervalMSExtraKey:      {nil, "0", false, -1, 0.5, 60001},
	} {
		for _, value := range invalid {
			account := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{key: value}}
			err := validateOpenAIRetryPolicyExtra(account.Platform, account.Type, account.Extra)
			require.Equal(t, http.StatusBadRequest, infraerrors.Code(err), "%s=%v", key, value)
			require.Equal(t, 5*time.Second, account.OpenAIWSConnectTimeout())
			require.Equal(t, 3, account.OpenAIWSConnectRetryCount())
			require.Equal(t, 0.9, account.OpenAIWSDialRate())
			require.Equal(t, 2, account.OpenAIWSDialBurst())
			require.Equal(t, 2, account.OpenAIWSDialConcurrent())
			require.False(t, account.OpenAIWSHTTPReplayEnabled())
			require.Equal(t, time.Minute, account.OpenAIWSUnsupportedCacheTTL())
			require.True(t, account.OpenAIWS403BackoffEnabled())
			require.Equal(t, 2, account.OpenAIWS403Threshold())
			require.Equal(t, 5*time.Second, account.OpenAIWS403Window())
			require.Equal(t, 3*time.Second, account.OpenAIWS403Backoff())
			require.Equal(t, 500*time.Millisecond, account.OpenAIOAuth429RetryInterval())
		}
	}
}

func TestOpenAIWS403AccountPolicy(t *testing.T) {
	for _, accountType := range []string{AccountTypeOAuth, AccountTypeSetupToken} {
		t.Run(accountType, func(t *testing.T) {
			a := &Account{Platform: PlatformOpenAI, Type: accountType}
			require.True(t, a.OpenAIWS403BackoffEnabled())
			require.Equal(t, 2, a.OpenAIWS403Threshold())
			require.Equal(t, 5*time.Second, a.OpenAIWS403Window())
			require.Equal(t, 3*time.Second, a.OpenAIWS403Backoff())

			a.Extra = map[string]any{
				OpenAIWS403BackoffEnabledExtraKey: false,
				OpenAIWS403ThresholdExtraKey:      json.Number("1"),
				OpenAIWS403WindowMSExtraKey:       float64(600000),
				OpenAIWS403BackoffMSExtraKey:      1,
			}
			require.NoError(t, validateOpenAIRetryPolicyExtra(a.Platform, a.Type, a.Extra))
			require.False(t, a.OpenAIWS403BackoffEnabled())
			require.Equal(t, 1, a.OpenAIWS403Threshold())
			require.Equal(t, 10*time.Minute, a.OpenAIWS403Window())
			require.Equal(t, time.Millisecond, a.OpenAIWS403Backoff())

			a.Extra[OpenAIWS403BackoffEnabledExtraKey] = true
			a.Extra[OpenAIWS403ThresholdExtraKey] = float64(100)
			a.Extra[OpenAIWS403WindowMSExtraKey] = json.Number("1")
			a.Extra[OpenAIWS403BackoffMSExtraKey] = 600000
			require.NoError(t, validateOpenAIRetryPolicyExtra(a.Platform, a.Type, a.Extra))
			require.True(t, a.OpenAIWS403BackoffEnabled())
			require.Equal(t, 100, a.OpenAIWS403Threshold())
			require.Equal(t, time.Millisecond, a.OpenAIWS403Window())
			require.Equal(t, 10*time.Minute, a.OpenAIWS403Backoff())
		})
	}
	for _, a := range []*Account{nil, {Platform: PlatformOpenAI, Type: AccountTypeAPIKey}, {Platform: PlatformAnthropic, Type: AccountTypeOAuth}} {
		require.False(t, a.OpenAIWS403BackoffEnabled())
		if a != nil {
			a.Extra = map[string]any{OpenAIWS403BackoffEnabledExtraKey: true}
			require.False(t, a.OpenAIWS403BackoffEnabled())
			require.Equal(t, http.StatusBadRequest, infraerrors.Code(validateOpenAIRetryPolicyExtra(a.Platform, a.Type, a.Extra)))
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
		OpenAIWS403BackoffEnabledExtraKey:          false,
		OpenAIWS403ThresholdExtraKey:               4,
		OpenAIWS403WindowMSExtraKey:                8000,
		OpenAIWS403BackoffMSExtraKey:               740,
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
	require.False(t, account.OpenAIWS403BackoffEnabled())
	require.Equal(t, 4, account.OpenAIWS403Threshold())
	require.Equal(t, 8*time.Second, account.OpenAIWS403Window())
	require.Equal(t, 740*time.Millisecond, account.OpenAIWS403Backoff())
	require.Zero(t, account.OpenAIOAuth429RetryInterval())

	account, err = svc.UpdateAccount(ctx, 1, &UpdateAccountInput{Type: AccountTypeAPIKey, Extra: map[string]any{OpenAIWSHTTPReplayEnabledExtraKey: false}})
	require.NoError(t, err)
	require.NotContains(t, account.Extra, OpenAIOAuth429RetryIntervalMSExtraKey)
	for _, key := range openAIWS403PolicyExtraKeys {
		require.NotContains(t, account.Extra, key)
	}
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

func TestOpenAIWSDialPolicyAdminWrites(t *testing.T) {
	ctx := t.Context()
	repo := &longContextBillingRepoStub{}
	svc := &adminServiceImpl{accountRepo: repo}
	input := &CreateAccountInput{
		Platform:             PlatformOpenAI,
		Type:                 AccountTypeAPIKey,
		SkipDefaultGroupBind: true,
		Extra: map[string]any{
			OpenAIWSDialRateExtraKey:       0.75,
			OpenAIWSDialBurstExtraKey:      4,
			OpenAIWSDialConcurrentExtraKey: 0,
		},
	}
	_, err := svc.CreateAccount(ctx, input)
	require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
	require.Nil(t, repo.createdAccount)
	input.Extra[OpenAIWSDialConcurrentExtraKey] = 3
	account, err := svc.CreateAccount(ctx, input)
	require.NoError(t, err)
	require.Equal(t, 0.75, account.OpenAIWSDialRate())

	// A partial edit must not reset the two omitted limits or round the rate.
	account, err = svc.UpdateAccount(ctx, account.ID, &UpdateAccountInput{Extra: map[string]any{OpenAIWSDialRateExtraKey: 1.25}})
	require.NoError(t, err)
	require.Equal(t, 1.25, account.OpenAIWSDialRate())
	require.Equal(t, 4, account.OpenAIWSDialBurst())
	require.Equal(t, 3, account.OpenAIWSDialConcurrent())
	err = svc.UpdateAccountExtra(ctx, account.ID, map[string]any{OpenAIWSDialBurstExtraKey: 1.5})
	require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
	require.Zero(t, repo.updateExtraCalls)

	repo.accounts = []*Account{account, {ID: 2, Platform: PlatformAnthropic, Type: AccountTypeOAuth}}
	bulk := &BulkUpdateAccountsInput{AccountIDs: []int64{account.ID, 2}, Extra: map[string]any{OpenAIWSDialRateExtraKey: 0.65}}
	_, err = svc.BulkUpdateAccounts(ctx, bulk)
	require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
	require.Zero(t, repo.bulkUpdateCalls)
	repo.accounts[1].Platform = PlatformOpenAI
	_, err = svc.BulkUpdateAccounts(ctx, bulk)
	require.NoError(t, err)
	require.Equal(t, 1, repo.bulkUpdateCalls)
	require.Equal(t, map[string]any{OpenAIWSDialRateExtraKey: 0.65}, bulk.Extra)
}

func TestOpenAIWS403PolicyAdminPatches(t *testing.T) {
	ctx := t.Context()
	a := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	repo := &longContextBillingRepoStub{account: a, accounts: []*Account{a, {ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}}}
	svc := &adminServiceImpl{accountRepo: repo}
	err := svc.UpdateAccountExtra(ctx, 1, map[string]any{OpenAIWS403BackoffMSExtraKey: 0})
	require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
	require.Zero(t, repo.updateExtraCalls)
	require.NoError(t, svc.UpdateAccountExtra(ctx, 1, map[string]any{OpenAIWS403BackoffMSExtraKey: 1800}))
	require.Equal(t, 1, repo.updateExtraCalls)

	bulk := &BulkUpdateAccountsInput{AccountIDs: []int64{1, 2}, Extra: map[string]any{OpenAIWS403BackoffEnabledExtraKey: false}}
	_, err = svc.BulkUpdateAccounts(ctx, bulk)
	require.Error(t, err)
	require.Zero(t, repo.bulkUpdateCalls)
	repo.accounts[1].Type = AccountTypeSetupToken
	_, err = svc.BulkUpdateAccounts(ctx, bulk)
	require.NoError(t, err)
	require.Equal(t, 1, repo.bulkUpdateCalls)
	require.Equal(t, map[string]any{OpenAIWS403BackoffEnabledExtraKey: false}, bulk.Extra)
}
