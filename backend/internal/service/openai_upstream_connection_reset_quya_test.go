package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIConnectionResetQuyaCtxPoolDoesNotReplay(t *testing.T) {
	for _, phase := range []string{"write", "read"} {
		t.Run(phase, func(t *testing.T) {
			svc, account, upstream := newHTTPWSPolicyTestService(t, "https://upstream.example")
			dialer := &httpWSTestDialer{events: []string{}}
			if phase == "write" {
				dialer.writeErr = syscall.ECONNRESET
			}
			svc.getOpenAIWSConnPool().setClientDialerForTest(dialer)
			c, _ := newHTTPWSPolicyTestContext("/v1/responses")

			_, err := svc.Forward(context.Background(), c, account,
				[]byte(`{"model":"gpt-6.1-sol","stream":true,"input":"hello"}`))

			require.Error(t, err)
			require.Equal(t, 1, dialer.count)
			require.Len(t, dialer.conns, 1)
			require.Len(t, dialer.conns[0].writes, 1)
			require.Empty(t, upstream.requests, "a dispatched WS generation cannot fall back to HTTP")
			// Before this guard the new reset loop tried Forward again, replacing
			// the original failure with the adapter's already-dispatched error.
			require.NotContains(t, err.Error(), "already dispatched")
			var failover *UpstreamFailoverError
			if phase == "read" {
				require.ErrorAs(t, err, &failover)
				require.False(t, failover.ShouldRetryNextAccount())
				require.False(t, failover.RetryableOnSameAccount)
			}
		})
	}
}

func TestOpenAIConnectionResetQuyaMetadataUsagePreventsReplay(t *testing.T) {
	for _, tc := range []struct {
		name  string
		usage string
		want  OpenAIUsage
	}{
		{"input", `{"input_tokens":9}`, OpenAIUsage{InputTokens: 9}},
		{"output", `{"output_tokens":4}`, OpenAIUsage{OutputTokens: 4}},
		{"cache", `{"input_tokens_details":{"cached_tokens":6}}`, OpenAIUsage{CacheReadInputTokens: 6}},
		{"image", `{"output_tokens_details":{"image_tokens":8}}`, OpenAIUsage{ImageOutputTokens: 8}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			metadata := "data: {\"type\":\"response.in_progress\",\"response\":{\"id\":\"resp_measured_reset\",\"usage\":" + tc.usage + "}}\n\n"
			upstream := &openAIResetRetryUpstream{responses: []*http.Response{
				openAIResetRetryStreamResponse("rid-measured-reset", &openAIStreamReadThenErrorCloser{
					reader: strings.NewReader(metadata), err: syscall.ECONNRESET,
				}),
				openAIResetRetryStreamResponse("rid-must-not-retry", io.NopCloser(strings.NewReader(openAIResetRetryCompletedStream))),
			}}
			c, rec, body, svc := newOpenAIResetRetryForward(t, upstream, nil)

			result, err := svc.Forward(c.Request.Context(), c, newOpenAIResetRetryAccount(), body)

			var failover *UpstreamFailoverError
			require.ErrorAs(t, err, &failover)
			require.True(t, failover.ConnectionResetBeforeOutput)
			require.False(t, failover.ShouldRetryNextAccount())
			require.False(t, failover.RetryableOnSameAccount)
			require.Len(t, upstream.requests, 1, "reported usage must not trigger another generation")
			require.NotNil(t, result, "the existing billing path needs the observed partial result")
			require.Equal(t, tc.want, result.Usage)
			require.Equal(t, "rid-measured-reset", result.RequestID)
			require.True(t, result.Stream)
			require.False(t, c.Writer.Written(), "metadata was staged before the reset")
			require.Empty(t, rec.Body.String())
		})
	}
}

func TestOpenAIConnectionResetQuyaZeroUsageKeepsOfficialRetry(t *testing.T) {
	upstream := &openAIResetRetryUpstream{responses: []*http.Response{
		openAIResetRetryStreamResponse("rid-zero-usage-reset", &openAIStreamReadThenErrorCloser{
			reader: strings.NewReader("data: {\"type\":\"response.in_progress\",\"response\":{\"usage\":{\"input_tokens\":0,\"output_tokens\":0}}}\n\n"),
			err:    syscall.ECONNRESET,
		}),
		openAIResetRetryStreamResponse("rid-retry", io.NopCloser(strings.NewReader(openAIResetRetryCompletedStream))),
	}}
	c, rec, body, svc := newOpenAIResetRetryForward(t, upstream, nil)

	result, err := svc.Forward(c.Request.Context(), c, newOpenAIResetRetryAccount(), body)

	require.NoError(t, err)
	require.Len(t, upstream.requests, 2)
	require.NotNil(t, result)
	require.Equal(t, 5, result.Usage.InputTokens)
	require.Equal(t, 2, result.Usage.OutputTokens)
	require.Contains(t, rec.Body.String(), "response.completed")
}

func TestOpenAIConnectionResetQuyaRetryIsolatesResponseMetadata(t *testing.T) {
	for _, tc := range []struct {
		name          string
		metadata      string
		completedMeta string
		wantModel     string
		wantTier      string
	}{
		{
			name:          "different_model",
			metadata:      `{"type":"response.created","response":{"model":"gpt-5.4"}}`,
			completedMeta: `"model":"gpt-5.5","service_tier":"default",`,
			wantModel:     "gpt-5.5",
			wantTier:      "default",
		},
		{
			name:          "missing_retry_tier",
			metadata:      `{"type":"response.created","response":{"model":"gpt-5.4","service_tier":"priority"}}`,
			completedMeta: `"model":"gpt-5.5",`,
			wantModel:     "gpt-5.5",
		},
		{
			name:     "missing_retry_metadata",
			metadata: `{"type":"response.created","response":{"model":"gpt-5.4","service_tier":"priority"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			completed := strings.Replace(openAIResetRetryCompletedStream, `"status":"completed",`, `"status":"completed",`+tc.completedMeta, 1)
			upstream := &openAIResetRetryUpstream{responses: []*http.Response{
				openAIResetRetryStreamResponse("rid-abandoned-metadata", &openAIStreamReadThenErrorCloser{
					reader: strings.NewReader("data: " + tc.metadata + "\n\n"),
					err:    syscall.ECONNRESET,
				}),
				openAIResetRetryStreamResponse("rid-retry", io.NopCloser(strings.NewReader(completed))),
			}}
			c, rec, body, svc := newOpenAIResetRetryForward(t, upstream, nil)

			result, err := svc.Forward(c.Request.Context(), c, newOpenAIResetRetryAccount(), body)

			require.NoError(t, err)
			require.Len(t, upstream.requests, 2)
			require.NotNil(t, result)
			require.Equal(t, tc.wantModel, result.UpstreamResponseModel)
			require.False(t, result.UpstreamResponseModelConflict, "abandoned attempt metadata cannot disable response-model billing")
			require.Equal(t, tc.wantModel, responseModelBillingDeclaration(BillingModelSourceResponse, result.UpstreamResponseModel, result.UpstreamResponseModelConflict, false))
			require.Equal(t, tc.wantTier, result.UpstreamResponseServiceTier, "the replay must not inherit the abandoned attempt's billing tier")
			require.Equal(t, "rid-retry", result.RequestID)
			require.NotContains(t, rec.Body.String(), "gpt-5.4")
			require.Contains(t, rec.Body.String(), "response.completed")
		})
	}
}
