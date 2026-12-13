//go:build unit

package service

import (
	"net/http"
	"testing"
	"time"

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

func TestOpenAIOAuth429PayloadAndOverloadScope(t *testing.T) {
	svc := &OpenAIGatewayService{}
	account := &Account{ID: 11, Platform: PlatformOpenAI, Type: AccountTypeOAuth,
		Extra: map[string]any{OpenAIOAuth429RetryCountExtraKey: 1, OpenAIOAuth429RetryIntervalMSExtraKey: 250}}
	key := &Account{ID: 12, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	const overload = `{"error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later."}}`
	for _, tc := range []struct {
		name    string
		account *Account
		code    int
		body    string
		want    bool
	}{
		{"local payload", account, 502, "HTTP Responses WebSocket payload exceeds the message limit or cannot be read", true},
		{"wrapped payload", account, 502, `{"error":{"message":"remote WEBSOCKET PAYLOAD EXCEEDS limit"}}`, true},
		{"overload", account, 503, overload, true},
		{"wrong status", account, 502, overload, false},
		{"different overload", account, 503, "The servers are currently overloaded", false},
		{"echo", account, 503, `{"error":{"message":"unavailable"},"input":"Our servers are currently overloaded"}`, false},
		{"quota", account, 503, `{"error":{"code":"insufficient_quota","message":"Our servers are currently overloaded"}}`, false},
		{"image", accountForOpenAIImageRejectionPolicy(account), 503, overload, false},
		{"api key", key, 503, overload, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := http.Header{"Retry-After": {"315"}}
			fail := svc.newOpenAIAccountFailoverError(tc.account, tc.code, headers, []byte(tc.body), "", false, false)
			require.Equal(t, tc.want, fail.IsOpenAIOAuth429Retry())
			if tc.want {
				require.True(t, fail.RetryableOnSameAccount)
				require.Equal(t, 1, fail.SameAccountRetryMax)
				require.Equal(t, 250*time.Millisecond, fail.SameAccountRetryDelay)
				require.False(t, fail.RequestScopedTransient)
				require.Zero(t, fail.UpstreamRetryAfter)
			}
		})
	}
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
