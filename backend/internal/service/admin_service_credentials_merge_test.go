//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type updateAccountCredsRepoStub struct {
	mockAccountRepoForGemini
	account     *Account
	updateCalls int
}

func (r *updateAccountCredsRepoStub) GetByID(ctx context.Context, id int64) (*Account, error) {
	return r.account, nil
}

func (r *updateAccountCredsRepoStub) Update(ctx context.Context, account *Account) error {
	r.updateCalls++
	r.account = account
	return nil
}

func TestUpdateAccount_PreservesSensitiveCredsWhenIncomingOmits(t *testing.T) {
	accountID := int64(202)
	repo := &updateAccountCredsRepoStub{
		account: &Account{
			ID:       accountID,
			Platform: PlatformAnthropic,
			Type:     AccountTypeOAuth,
			Status:   StatusActive,
			Credentials: map[string]any{
				"refresh_token": "rt-existing",
				"access_token":  "at-existing",
				"id_token":      "id-existing",
				"base_url":      "https://old.example.com",
			},
		},
	}
	svc := &adminServiceImpl{accountRepo: repo}

	// 模拟前端编辑：仅修改 base_url，没有传 token（脱敏后前端 spread 拿不到敏感键）
	updated, err := svc.UpdateAccount(context.Background(), accountID, &UpdateAccountInput{
		Credentials: map[string]any{
			"base_url": "https://new.example.com",
		},
	})

	require.NoError(t, err)
	require.NotNil(t, updated)
	require.Equal(t, 1, repo.updateCalls)

	// 敏感键应保留
	require.Equal(t, "rt-existing", repo.account.Credentials["refresh_token"])
	require.Equal(t, "at-existing", repo.account.Credentials["access_token"])
	require.Equal(t, "id-existing", repo.account.Credentials["id_token"])
	// 非敏感键被替换
	require.Equal(t, "https://new.example.com", repo.account.Credentials["base_url"])
}

func TestQuyaProxyPoolAdminUpdatesPreserveStoredURLsAndValidateBeforeWriting(t *testing.T) {
	repo := &updateAccountCredsRepoStub{account: quyaPoolTestAccount(map[string]any{
		"enabled": true, "urls": []any{"socks5h://user:pw@proxy:1080"},
	})}
	repo.account.ID = 12
	svc := &adminServiceImpl{accountRepo: repo}
	ctx := context.Background()
	save := func(creds map[string]any) (*Account, error) {
		return svc.UpdateAccount(ctx, 12, &UpdateAccountInput{Credentials: creds})
	}
	updated, err := save(map[string]any{"model_mapping": map[string]any{"a": "b"}})
	require.NoError(t, err)
	pool, err := ReadQuyaProxyPool(updated)
	require.NoError(t, err)
	require.Equal(t, []string{"socks5h://user:pw@proxy:1080"}, pool.URLs)
	updated, err = save(map[string]any{QuyaProxyPoolCredentialKey: map[string]any{
		"enabled": true, "scope": "conversation", "selection": "round_robin", "url_count": 1,
	}})
	require.NoError(t, err)
	pool, err = ReadQuyaProxyPool(updated)
	require.NoError(t, err)
	require.Equal(t, []string{"socks5h://user:pw@proxy:1080"}, pool.URLs)
	require.Equal(t, "conversation", pool.Scope)
	require.Equal(t, "round_robin", pool.Selection)
	_, err = save(map[string]any{QuyaProxyPoolCredentialKey: map[string]any{"enabled": true, "urls": []any{}}})
	require.Error(t, err)
	require.Equal(t, 2, repo.updateCalls)
	_, err = svc.BulkUpdateAccounts(ctx, &BulkUpdateAccountsInput{
		AccountIDs: []int64{12, 13}, Credentials: map[string]any{QuyaProxyPoolCredentialKey: map[string]any{"enabled": false}},
	})
	require.Error(t, err)
	require.Error(t, svc.UpdateAccountExtra(ctx, 12, map[string]any{QuyaProxyPoolCredentialKey: "pw"}))
}

func TestQuyaProxyPoolOptionalOnCreate(t *testing.T) {
	for _, credentials := range []map[string]any{
		{"refresh_token": "test"},
		{QuyaProxyPoolCredentialKey: map[string]any{"enabled": false}},
	} {
		repo := &longContextBillingRepoStub{}
		svc := &adminServiceImpl{accountRepo: repo}
		account, err := svc.CreateAccount(t.Context(), &CreateAccountInput{
			Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: credentials, SkipDefaultGroupBind: true,
		})
		require.NoError(t, err)
		require.Same(t, account, repo.createdAccount)
		require.NotContains(t, account.Credentials, QuyaProxyPoolCredentialKey)
		require.Nil(t, account.ProxyID)
	}
}

func TestQuyaProxyPoolOptionalOnLegacyAccountEdit(t *testing.T) {
	marker := map[string]any{"enabled": false, "urls": []any{}, "scope": "device", "selection": "random"}
	for _, api := range []string{"admin", "account"} {
		for _, tc := range []struct {
			name        string
			extra       map[string]any
			configured  bool
			wantSetting string
		}{
			{name: "name only", wantSetting: "saved"},
			{name: "marker only", extra: map[string]any{QuyaProxyPoolCredentialKey: marker}, wantSetting: "saved"},
			{name: "marker with other settings", extra: map[string]any{QuyaProxyPoolCredentialKey: marker, "other_setting": "changed"}, wantSetting: "changed"},
			{name: "active credential pool", extra: map[string]any{QuyaProxyPoolCredentialKey: marker}, configured: true, wantSetting: "saved"},
			{name: "explicit empty extra", extra: map[string]any{}},
		} {
			t.Run(api+"/"+tc.name, func(t *testing.T) {
				credentials := map[string]any{"refresh_token": "saved-token"}
				if tc.configured {
					credentials[QuyaProxyPoolCredentialKey] = map[string]any{"enabled": true, "urls": []string{"http://proxy.test:8080"}}
				}
				repo := &updateAccountCredsRepoStub{account: &Account{
					ID: 17, Platform: PlatformOpenAI, Type: AccountTypeOAuth, ProxyID: new(int64(3)), Credentials: credentials,
					Extra: map[string]any{QuyaProxyPoolCredentialKey: marker, "other_setting": "saved"},
				}}
				var err error
				if api == "admin" {
					_, err = (&adminServiceImpl{accountRepo: repo}).UpdateAccount(t.Context(), 17, &UpdateAccountInput{Name: "renamed", Extra: tc.extra})
				} else {
					req := UpdateAccountRequest{Name: new("renamed")}
					if tc.extra != nil {
						req.Extra = &tc.extra
					}
					_, err = NewAccountService(repo, nil, nil).Update(t.Context(), 17, req)
				}
				require.NoError(t, err)
				require.Equal(t, 1, repo.updateCalls)
				require.Equal(t, "renamed", repo.account.Name)
				require.Equal(t, new(int64(3)), repo.account.ProxyID)
				require.Equal(t, "saved-token", repo.account.Credentials["refresh_token"])
				require.NotContains(t, repo.account.Extra, QuyaProxyPoolCredentialKey)
				if tc.wantSetting == "" {
					require.NotContains(t, repo.account.Extra, "other_setting")
				} else {
					require.Equal(t, tc.wantSetting, repo.account.Extra["other_setting"])
				}
				pool, err := ReadQuyaProxyPool(repo.account)
				require.NoError(t, err)
				if tc.configured {
					require.NotNil(t, pool)
					require.Equal(t, []string{"http://proxy.test:8080"}, pool.URLs)
				} else {
					require.Nil(t, pool)
				}
			})
		}
	}
}

func TestQuyaProxyPoolRejectsConfigurationInPublicExtra(t *testing.T) {
	for _, pool := range []map[string]any{
		{"enabled": true, "urls": []any{"http://user:secret@proxy.test:8080"}},
		{"enabled": false, "urls": []any{"http://user:secret@proxy.test:8080"}},
		{"enabled": false, "url_count": 1},
		{"enabled": "false"},
	} {
		repo := &updateAccountCredsRepoStub{account: &Account{ID: 17, Platform: PlatformOpenAI, Type: AccountTypeOAuth}}
		_, err := (&adminServiceImpl{accountRepo: repo}).UpdateAccount(t.Context(), 17, &UpdateAccountInput{
			Extra: map[string]any{QuyaProxyPoolCredentialKey: pool},
		})
		require.ErrorContains(t, err, "configure the proxy pool in account credentials")
		require.NotContains(t, err.Error(), "secret")
		require.Zero(t, repo.updateCalls)
	}
}

func TestUpdateAccount_ExplicitNewTokenOverwrites(t *testing.T) {
	accountID := int64(203)
	repo := &updateAccountCredsRepoStub{
		account: &Account{
			ID:       accountID,
			Platform: PlatformAnthropic,
			Type:     AccountTypeOAuth,
			Status:   StatusActive,
			Credentials: map[string]any{
				"refresh_token": "rt-old",
				"api_key":       "sk-old",
			},
		},
	}
	svc := &adminServiceImpl{accountRepo: repo}

	updated, err := svc.UpdateAccount(context.Background(), accountID, &UpdateAccountInput{
		Credentials: map[string]any{
			"refresh_token": "rt-new",
			// api_key 没传 → 应保留旧值
		},
	})
	require.NoError(t, err)
	require.NotNil(t, updated)

	require.Equal(t, "rt-new", repo.account.Credentials["refresh_token"])
	require.Equal(t, "sk-old", repo.account.Credentials["api_key"])
}

func TestUpdateAccount_EmptyCredentialsSkipsUpdate(t *testing.T) {
	accountID := int64(204)
	repo := &updateAccountCredsRepoStub{
		account: &Account{
			ID:       accountID,
			Platform: PlatformAnthropic,
			Type:     AccountTypeOAuth,
			Status:   StatusActive,
			Credentials: map[string]any{
				"refresh_token": "rt-existing",
			},
		},
	}
	svc := &adminServiceImpl{accountRepo: repo}

	_, err := svc.UpdateAccount(context.Background(), accountID, &UpdateAccountInput{
		Credentials: map[string]any{}, // len == 0 → 闸门跳过
		Name:        "renamed",
	})
	require.NoError(t, err)

	require.Equal(t, "rt-existing", repo.account.Credentials["refresh_token"], "空 credentials 不应触碰已有 token")
	require.Equal(t, "renamed", repo.account.Name)
}
