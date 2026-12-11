package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func quyaPoolTestAccount(raw any) *Account {
	return &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{QuyaProxyPoolCredentialKey: raw}}
}

func TestQuyaProxyPoolConfigProtocolsAndSave(t *testing.T) {
	urls := []string{
		"http://127.0.0.1:80", "https://a:p%40ss@[2001:db8::1]:443/",
		"socks5://10.0.0.1:1080", "socks5h://proxy.local:1080",
	}
	account := quyaPoolTestAccount(map[string]any{"enabled": true, "urls": urls})
	require.NoError(t, normalizeQuyaPoolForSave(account, nil))
	pool, err := ReadQuyaProxyPool(account)
	require.NoError(t, err)
	require.Equal(t, &QuyaProxyPoolConfig{Enabled: true, Scope: "device", Selection: "random", URLs: urls}, pool)
	previous := account.Credentials
	account.Credentials = map[string]any{QuyaProxyPoolCredentialKey: map[string]any{
		"enabled": false, "scope": "conversation", "selection": "round_robin", "url_count": 4,
	}}
	require.NoError(t, normalizeQuyaPoolForSave(account, previous))
	pool, err = ReadQuyaProxyPool(account)
	require.NoError(t, err)
	require.Nil(t, pool)
	stored, ok := account.Credentials[QuyaProxyPoolCredentialKey].(map[string]any)
	require.True(t, ok)
	require.Equal(t, urls, stored["urls"])
	require.NotContains(t, stored, "url_count")
	previous = account.Credentials
	account.Credentials = map[string]any{QuyaProxyPoolCredentialKey: map[string]any{
		"enabled": true, "scope": "conversation", "selection": "round_robin",
	}}
	require.NoError(t, normalizeQuyaPoolForSave(account, previous))
	pool, err = ReadQuyaProxyPool(account)
	require.NoError(t, err)
	require.Equal(t, &QuyaProxyPoolConfig{Enabled: true, Scope: "conversation", Selection: "round_robin", URLs: urls}, pool)
	previous = account.Credentials
	account.Credentials = map[string]any{QuyaProxyPoolCredentialKey: map[string]any{"enabled": false, "urls": []any{}}}
	require.NoError(t, normalizeQuyaPoolForSave(account, previous))
	require.NotContains(t, account.Credentials, QuyaProxyPoolCredentialKey)
}

func TestQuyaProxyPoolConfigMalformedNeverFallsBackOrLeaksSecrets(t *testing.T) {
	for _, raw := range []any{
		nil, true, map[string]any{}, map[string]any{"enabled": "true"},
		map[string]any{"enabled": true}, map[string]any{"enabled": true, "urls": nil},
		map[string]any{"enabled": true, "urls": []any{true}},
		map[string]any{"enabled": true, "scope": "my-secret"},
		map[string]any{"enabled": true, "selection": false},
		map[string]any{"enabled": true, "my-secret": "ignored"},
		map[string]any{"enabled": true, "urls": []string{"socks5://host:80", "socks5h://HOST:80/"}},
		map[string]any{"enabled": true, "urls": make([]string, 129)},
	} {
		pool, err := ReadQuyaProxyPool(quyaPoolTestAccount(raw))
		require.Nil(t, pool)
		require.Error(t, err)
		require.NotContains(t, err.Error(), "my-secret")
	}
	for _, bad := range []string{
		"http://user:my-secret@host", "ftp://user:my-secret@host:444", "https://host:0",
		"https://host:65536", "http://user:my-secret%XX@host:80", "socks5://:80",
		"socks5h://[fake]:80", "socks5h://[::1", "https://2001:db8::1:443",
		"https://host:80/path", "https://host:80/?my-secret", "http://host:80#",
		"http://user:my-secret@ ho.st:47", "http://a:b@c@host:80", strings.Repeat("x", 2049),
	} {
		account := quyaPoolTestAccount(map[string]any{"enabled": true, "urls": []string{bad}})
		err := normalizeQuyaPoolForSave(account, nil)
		require.ErrorContains(t, err, "line 1")
		require.NotContains(t, err.Error(), "my-secret")
		_, err = ReadQuyaProxyPool(account)
		require.Error(t, err)
	}
}

func TestQuyaProxyPoolConfigAccountTypes(t *testing.T) {
	id := int64(10)
	for _, tc := range []struct {
		platform, accountType string
		parent                *int64
	}{
		{PlatformOpenAI, AccountTypeSetupToken, nil}, {PlatformOpenAI, AccountTypeAPIKey, nil},
		{PlatformAnthropic, AccountTypeOAuth, nil}, {PlatformOpenAI, AccountTypeOAuth, &id},
	} {
		account := quyaPoolTestAccount(map[string]any{"enabled": true, "urls": []any{"https://proxy:443"}})
		account.Platform, account.Type, account.ParentAccountID = tc.platform, tc.accountType, tc.parent
		require.Error(t, normalizeQuyaPoolForSave(account, nil))
		_, err := ReadQuyaProxyPool(account)
		require.Error(t, err)
	}
	pool, err := ReadQuyaProxyPool(&Account{Type: AccountTypeAPIKey})
	require.NoError(t, err)
	require.Nil(t, pool)
}
