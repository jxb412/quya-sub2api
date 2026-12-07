//go:build unit

package service

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIOAuth429ConcurrencyKeywordScope(t *testing.T) {
	account := &Account{ID: 10, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   int
	}{
		{"plain message", 503, "Too many pending operations", 429},
		{"flat detail", 401, `{"detail":"tOo MaNy pending"}`, 429},
		{"old authentication", 401, `{"error":{"type":"authentication_error","message":"Authentication failed: status 503"}}`, 401},
		{"request echo", 401, `{"error":{"message":"authentication failed"},"input":"too many concurrent requests"}`, 401},
		{"serialized request echo", 401, `{"error":{"message":"{\"error\":{\"message\":\"failed\"},\"input\":\"too many\"}"}}`, 401},
		{"success", 200, `{"message":"too many"}`, 200},
		{"completed output", 200, `{"type":"response.completed","response":{"output_text":"too many"}}`, 200},
		{"incomplete JSON", 503, `{"error":{"message":"too many"}`, 503},
		{"revoked", 401, `{"error":{"code":"token_revoked","message":"too many login attempts"}}`, 401},
		{"workspace disabled", 403, `{"error":{"code":"workspace_disabled","message":"too many login attempts"}}`, 403},
		{"native rate limit", 429, `{"error":{"message":"please retry"}}`, 429},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, openAIConcurrencyPolicyStatus(account, tc.status, []byte(tc.body)))
		})
	}
	body := []byte(`{"error":{"message":"Too many pending tasks"}}`)
	require.Equal(t, 429, openAIConcurrencyPolicyStatus(&Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}, 503, body))
	require.Equal(t, 503, openAIConcurrencyPolicyStatus(&Account{Platform: PlatformGrok, Type: AccountTypeOAuth}, 503, body))
}

func TestOpenAIOAuth429ConcurrencyOverloadUsesSingleBudget(t *testing.T) {
	account := &Account{ID: 10, Platform: PlatformOpenAI, Type: AccountTypeOAuth,
		Extra: map[string]any{OpenAIOAuth429RetryEnabledExtraKey: false}}
	svc := &OpenAIGatewayService{}
	body := []byte(`{"error":{"code":"server_is_overloaded","message":"Server is overloaded: too many calls"}}`)
	fail := svc.newOpenAIAccountFailoverError(account, http.StatusServiceUnavailable, nil, body, "", false, true)
	require.Equal(t, http.StatusTooManyRequests, fail.StatusCode)
	require.True(t, fail.IsOpenAIOAuth429Retry())
	require.False(t, fail.RetryableOnSameAccount)
	require.False(t, fail.RequestScopedTransient)
}
