//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type oauth429AdmissionRepo struct {
	AccountRepository
	latest *Account
	err    error
	reads  int
}

func (r *oauth429AdmissionRepo) GetByID(context.Context, int64) (*Account, error) {
	r.reads++
	return r.latest, r.err
}

func TestRecheckOpenAIOAuth429RetryAccount(t *testing.T) {
	groupID := int64(12)
	initial := &Account{ID: 7, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive,
		Schedulable: true, GroupIDs: []int64{groupID}, Credentials: map[string]any{"access_token": "old-test-token"}}
	for _, tc := range []struct {
		name   string
		mutate func(*Account)
		want   bool
	}{
		{"refreshed credentials accepted", func(a *Account) { a.Credentials = map[string]any{"access_token": "new-test-token"} }, true},
		{"disabled", func(a *Account) { a.Schedulable = false }, false},
		{"account error", func(a *Account) { a.Status = StatusError }, false},
		{"moved to other group", func(a *Account) { a.GroupIDs = []int64{99} }, false},
		{"account type changed", func(a *Account) { a.Type = AccountTypeAPIKey }, false},
		{"concurrent quota cooldown", func(a *Account) { until := time.Now().Add(time.Hour); a.RateLimitResetAt = &until }, false},
		{"concurrent temp cooldown", func(a *Account) { until := time.Now().Add(time.Hour); a.TempUnschedulableUntil = &until }, false},
		{"responses only restriction", func(a *Account) { a.Extra = map[string]any{"openai_responses_only": true} }, false},
		{"sync restriction", func(a *Account) { a.Extra = map[string]any{"openai_disable_sync": true} }, false},
		{"client restriction", func(a *Account) { a.Extra = map[string]any{"codex_cli_only": true} }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			latest := *initial
			tc.mutate(&latest)
			repo := &oauth429AdmissionRepo{latest: &latest}
			svc := &OpenAIGatewayService{accountRepo: repo, cfg: &config.Config{}}
			ctx := WithOpenAIInboundRequestPolicy(context.Background(), OpenAIInboundProtocolChatCompletions,
				func(a *Account) bool { return !a.IsCodexCLIOnlyEnabled() }, RequestTypeSync)
			actual := svc.RecheckOpenAIOAuth429RetryAccount(ctx, initial, &groupID, PlatformOpenAI,
				"gpt-5.2", false, OpenAIEndpointCapabilityChatCompletions, OpenAIUpstreamTransportAny)
			require.Equal(t, tc.want, actual != nil)
			require.Equal(t, 1, repo.reads, "retry must fetch DB even without scheduler snapshot")
			if tc.want {
				require.Same(t, &latest, actual)
			}
		})
	}
	t.Run("database failure closes retry admission", func(t *testing.T) {
		repo := &oauth429AdmissionRepo{latest: initial, err: errors.New("DB unavailable")}
		svc := &OpenAIGatewayService{accountRepo: repo}
		require.Nil(t, svc.RecheckOpenAIOAuth429RetryAccount(context.Background(), initial, &groupID, PlatformOpenAI,
			"gpt-5.2", false, OpenAIEndpointCapabilityChatCompletions, OpenAIUpstreamTransportAny))
	})
	t.Run("cancelled request does not query or retry", func(t *testing.T) {
		repo := &oauth429AdmissionRepo{latest: initial}
		svc := &OpenAIGatewayService{accountRepo: repo}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		require.Nil(t, svc.RecheckOpenAIOAuth429RetryAccount(ctx, initial, &groupID, PlatformOpenAI,
			"gpt-5.2", false, OpenAIEndpointCapabilityChatCompletions, OpenAIUpstreamTransportAny))
		require.Zero(t, repo.reads)
	})
}
