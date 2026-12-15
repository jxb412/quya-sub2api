//go:build unit

package service

import (
	"encoding/json"
	"math"
	"net/http"
	"testing"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestOpenAIMaxInputTokensAdminWrites(t *testing.T) {
	ctx := t.Context()
	key := OpenAIMaxInputTokensExtraKey
	enabled := OpenAIInputLimitEnabledExtraKey
	for _, typ := range []string{AccountTypeOAuth, AccountTypeSetupToken, AccountTypeAPIKey} {
		t.Run(typ, func(t *testing.T) {
			repo := &longContextBillingRepoStub{}
			svc := &adminServiceImpl{accountRepo: repo}
			input := &CreateAccountInput{Name: "test", Type: typ, Platform: PlatformOpenAI, SkipDefaultGroupBind: true}
			account, err := svc.CreateAccount(ctx, input)
			require.NoError(t, err)
			require.Equal(t, 922000, account.OpenAIMaxInputTokens())
			require.NotContains(t, account.Extra, key)

			input.Extra = map[string]any{enabled: true}
			account, err = svc.CreateAccount(ctx, input)
			require.NoError(t, err)
			require.Equal(t, 922000, account.OpenAIMaxInputTokens())

			// Both account import and the editor decode JSON numbers into extra.
			input.Extra = map[string]any{key: float64(340000)}
			account, err = svc.CreateAccount(ctx, input)
			require.NoError(t, err)
			require.Equal(t, 340000, account.OpenAIMaxInputTokens())
			account, err = svc.UpdateAccount(ctx, 1, &UpdateAccountInput{Extra: map[string]any{enabled: true}})
			require.NoError(t, err)
			require.Equal(t, 340000, account.OpenAIMaxInputTokens())
			account, err = svc.UpdateAccount(ctx, 1, &UpdateAccountInput{Extra: map[string]any{"openai_disable_sync": true}})
			require.NoError(t, err)
			require.Equal(t, 340000, account.OpenAIMaxInputTokens())
			account, err = svc.UpdateAccount(ctx, 1, &UpdateAccountInput{Extra: map[string]any{enabled: false}})
			require.NoError(t, err)
			require.Zero(t, account.OpenAIMaxInputTokens())
			require.Equal(t, float64(340000), account.Extra[key])
			account, err = svc.UpdateAccount(ctx, 1, &UpdateAccountInput{Extra: map[string]any{enabled: true, key: json.Number("1")}})
			require.NoError(t, err)
			require.Equal(t, 1, account.OpenAIMaxInputTokens())
			account, err = svc.UpdateAccount(ctx, 1, &UpdateAccountInput{Extra: map[string]any{key: int64(10000000)}})
			require.NoError(t, err)
			require.Equal(t, 10000000, account.OpenAIMaxInputTokens())
		})
	}
}

func TestOpenAIMaxInputTokensRejectsInvalidWrites(t *testing.T) {
	ctx := t.Context()
	key := OpenAIMaxInputTokensExtraKey
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	repo := &longContextBillingRepoStub{account: account}
	svc := &adminServiceImpl{accountRepo: repo}
	enabled := OpenAIInputLimitEnabledExtraKey
	for _, extra := range []map[string]any{
		{key: nil}, {key: false}, {key: "10"}, {key: 0}, {key: -1}, {key: 10000001}, {key: 0.9}, {key: math.NaN()}, {key: math.Inf(1)},
		{enabled: nil}, {enabled: "true", key: 10}, {enabled: 1}, {enabled: true, key: 0},
	} {
		_, err := svc.CreateAccount(ctx, &CreateAccountInput{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: extra, SkipDefaultGroupBind: true})
		require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
		_, err = svc.UpdateAccount(ctx, 1, &UpdateAccountInput{Extra: extra})
		require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
		require.Equal(t, http.StatusBadRequest, infraerrors.Code(svc.UpdateAccountExtra(ctx, 1, extra)))
		_, err = svc.BulkUpdateAccounts(ctx, &BulkUpdateAccountsInput{AccountIDs: []int64{1}, Extra: extra})
		require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
	}
	require.Nil(t, repo.createdAccount)
	require.Zero(t, repo.updateExtraCalls)
	require.Zero(t, repo.bulkUpdateCalls)
	repo.accounts = []*Account{account, {ID: 2, Platform: PlatformAnthropic, Type: AccountTypeAPIKey}}
	patch := &BulkUpdateAccountsInput{AccountIDs: []int64{1, 2}, Extra: map[string]any{enabled: false}}
	_, err := svc.BulkUpdateAccounts(ctx, patch)
	require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
	require.Zero(t, repo.bulkUpdateCalls)
	repo.accounts[1].Platform = PlatformOpenAI
	_, err = svc.BulkUpdateAccounts(ctx, patch)
	require.NoError(t, err)
	require.Equal(t, 1, repo.bulkUpdateCalls)
	require.NotContains(t, patch.Extra, key)
	patch.Extra = map[string]any{enabled: true, key: 1000}
	_, err = svc.BulkUpdateAccounts(ctx, patch)
	require.NoError(t, err)
	require.Equal(t, 2, repo.bulkUpdateCalls)
}
