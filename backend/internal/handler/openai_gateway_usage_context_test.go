package handler

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestVideoReadGroupRateSurvivesAsyncUsage(t *testing.T) {
	h := &OpenAIGatewayHandler{usageRecordWorkerPool: newUsageRecordTestPool(t)}
	result := &service.OpenAIForwardResult{Usage: service.OpenAIUsage{InputTokens: 100}}
	for _, turnErr := range []error{nil, context.Canceled} {
		parent, cancel := context.WithCancel(context.Background())
		parent = openaivideo.WithFile(parent, "file-test", []byte("media"))
		rate := 1.75
		parent = service.WithVideoReadGroupRate(parent, &rate)
		cancel()
		got := make(chan context.Context, 1)
		h.submitOpenAITurnUsage(parent, result, turnErr, func(ctx context.Context) { got <- ctx })
		select {
		case ctx := <-got:
			require.Equal(t, &rate, service.VideoReadGroupRate(ctx))
			require.Nil(t, openaivideo.File(ctx), "the worker must not retain staged video data")
		case <-time.After(3 * time.Second):
			t.Fatal("usage worker did not execute")
		}
	}
}

func TestSubmitUsageRecordTaskCopiesRequestContext(t *testing.T) {
	parent := context.WithValue(context.Background(), ctxkey.ClientRequestID, "client-request-123")
	parent = context.WithValue(parent, ctxkey.RequestID, "request-456")

	var gotClientRequestID string
	var gotRequestID string
	h := &GatewayHandler{}
	h.submitUsageRecordTask(parent, func(ctx context.Context) {
		gotClientRequestID, _ = ctx.Value(ctxkey.ClientRequestID).(string)
		gotRequestID, _ = ctx.Value(ctxkey.RequestID).(string)
	})

	require.Equal(t, "client-request-123", gotClientRequestID)
	require.Equal(t, "request-456", gotRequestID)
}

func TestOpenAISubmitUsageRecordTaskCopiesRequestContext(t *testing.T) {
	parent := context.WithValue(context.Background(), ctxkey.ClientRequestID, "openai-client-request-123")
	parent = context.WithValue(parent, ctxkey.RequestID, "openai-request-456")

	var gotClientRequestID string
	var gotRequestID string
	h := &OpenAIGatewayHandler{}
	h.submitUsageRecordTask(parent, func(ctx context.Context) {
		gotClientRequestID, _ = ctx.Value(ctxkey.ClientRequestID).(string)
		gotRequestID, _ = ctx.Value(ctxkey.RequestID).(string)
	})

	require.Equal(t, "openai-client-request-123", gotClientRequestID)
	require.Equal(t, "openai-request-456", gotRequestID)
}
