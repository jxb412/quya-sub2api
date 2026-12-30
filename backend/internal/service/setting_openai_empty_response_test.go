package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type emptyResponseSettingsRepo struct {
	gatewayTTLSettingRepo
	reads int
	err   error
}

func (r *emptyResponseSettingsRepo) GetMultiple(ctx context.Context, keys []string) (map[string]string, error) {
	r.reads++
	if r.err != nil {
		return nil, r.err
	}
	return r.gatewayTTLSettingRepo.GetMultiple(ctx, keys)
}

func TestOpenAIEmptyResponsePolicyCache(t *testing.T) {
	ctx := t.Context()
	defaults := OpenAIEmptyResponsePolicy{Enabled: true, RetryEnabled: true, MaxRetries: 1, Free: true, LogEnabled: true}
	require.Equal(t, defaults, (*SettingService)(nil).GetOpenAIEmptyResponsePolicy(ctx))
	require.Equal(t, defaults, (&SettingService{}).GetOpenAIEmptyResponsePolicy(ctx))
	for _, tc := range []struct {
		name string
		data map[string]string
		err  error
		want OpenAIEmptyResponsePolicy
	}{
		{name: "legacy", want: defaults},
		{name: "read error", err: errors.New("settings unavailable"), want: defaults},
		{name: "invalid stored limit", data: map[string]string{SettingKeyOpenAIEmptyResponseMaxRetries: "9"}, want: defaults},
		{name: "zero budget and explicit opt-outs", data: map[string]string{
			SettingKeyOpenAIEmptyResponseMaxRetries: "0",
			SettingKeyOpenAIEmptyResponseFree:       "false",
			SettingKeyOpenAIEmptyResponseLogEnabled: "false",
		}, want: OpenAIEmptyResponsePolicy{Enabled: true, RetryEnabled: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetGatewayForwardingSettingsCacheForTest(t)
			repo := &emptyResponseSettingsRepo{err: tc.err}
			repo.data = tc.data
			svc := NewSettingService(repo, &config.Config{})
			require.Equal(t, tc.want, svc.GetOpenAIEmptyResponsePolicy(ctx))
			svc.GetOpenAITTFTMode(ctx)
			require.Equal(t, tc.want, svc.GetOpenAIEmptyResponsePolicy(ctx))
			require.Equal(t, 1, repo.reads, "policy and TTFT must share one batch read, even on failure")
		})
	}
}
