package service

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestQuyaEncryptedPassthroughHTTPClassification(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want bool
	}{
		{"structured", `{"error":{"code":"invalid_encrypted_content","message":"rejected"}}`, true},
		{"message_only", `{"error":{"message":"Encrypted function output content could not be decrypted or decoded."}}`, true},
		{"signature_message_extracted", `{"error":{"code":"thinking_signature_invalid","message":"The encrypted content could not be verified"}}`, true},
		{"other_code", `{"error":{"code":"invalid_tool_call","message":"Encrypted function output content could not be decrypted or decoded."}}`, false},
		{"unrelated_signature", `{"error":{"code":"thinking_signature_invalid","message":"missing signature"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, isOpenAIInvalidEncryptedContentError(http.StatusBadRequest, "", []byte(tc.body)))
			require.False(t, isOpenAIInvalidEncryptedContentError(http.StatusTooManyRequests, "", []byte(tc.body)))
		})
	}
}

// 2026-12-04: the HTTP-facing parser also consumes ctx_pool responses. A
// recoverable body must never override that transport's dispatched-generation
// latch, including when no semantic output or usage reached the client.
func TestQuyaEncryptedRecoveryTransportLifecycle(t *testing.T) {
	require.True(t, openAIEncryptedRecoveryTransportAllowed(nil)) //nolint:staticcheck // Explicitly exercise the missing-context compatibility path.
	require.True(t, openAIEncryptedRecoveryTransportAllowed(context.Background()))
	for _, tc := range []struct {
		name     string
		used     bool
		sent     bool
		fallback bool
		want     bool
	}{
		{name: "not connected", want: true},
		{name: "connected before dispatch", used: true, want: true},
		{name: "HTTP fallback before dispatch", used: true, fallback: true, want: true},
		{name: "generation dispatched", used: true, sent: true, want: false},
		{name: "sent latch remains authoritative", used: true, sent: true, fallback: true, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempt := &openAIHTTPWSAttempt{}
			attempt.used.Store(tc.used)
			attempt.sent.Store(tc.sent)
			attempt.fallback.Store(tc.fallback)
			ctx := context.WithValue(context.Background(), openAIHTTPWSAttemptContextKey{}, attempt)
			require.Equal(t, tc.want, openAIEncryptedRecoveryTransportAllowed(ctx))
			canceled, cancel := context.WithCancel(ctx)
			cancel()
			require.False(t, openAIEncryptedRecoveryTransportAllowed(canceled))
		})
	}
}

type quyaEncryptedDispatchBoundaryUpstream struct {
	*httpUpstreamRecorder
	afterDispatch func()
}

func (u *quyaEncryptedDispatchBoundaryUpstream) Do(req *http.Request, proxyURL string, accountID int64, concurrency int) (*http.Response, error) {
	resp, err := u.httpUpstreamRecorder.Do(req, proxyURL, accountID, concurrency)
	if u.afterDispatch != nil {
		u.afterDispatch()
	}
	return resp, err
}

func TestQuyaEncryptedFailurePreservesFrameAtTransportBoundary(t *testing.T) {
	for _, boundary := range []string{"ctx_pool_dispatched", "client_canceled"} {
		t.Run(boundary, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			afterDispatch := cancel
			if boundary == "ctx_pool_dispatched" {
				attempt := &openAIHTTPWSAttempt{}
				// Use the recorder instead of opening a real WebSocket. The mock
				// latches dispatch when it returns the adapter's response, before
				// Forward decides whether the stream parser may recover.
				attempt.fallback.Store(true)
				ctx = context.WithValue(ctx, openAIHTTPWSAttemptContextKey{}, attempt)
				afterDispatch = func() {
					attempt.used.Store(true)
					attempt.sent.Store(true)
				}
			}
			svc, recorder := openAIStreamEncryptedRecoveryService(
				openAIStreamEncryptedRecoveryResponse(quyaEncryptedFailedEvent("")),
				openAIStreamEncryptedRecoveryResponse(openAIStreamEncryptedRecoveryCompletedEvent()),
			)
			svc.httpUpstream = &quyaEncryptedDispatchBoundaryUpstream{
				httpUpstreamRecorder: recorder,
				afterDispatch:        afterDispatch,
			}
			c, downstream := openAIStreamEncryptedRecoveryContext()
			_, err := svc.Forward(ctx, c, openAIStreamEncryptedRecoveryAccount(), openAIStreamEncryptedRecoveryBody())
			require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
			var retrySignal *openAIStreamInvalidEncryptedContentError
			require.NotErrorAs(t, err, &retrySignal, "the original failed frame must not be swallowed for an impossible replay")
			require.Len(t, recorder.requests, 1, "the dispatched/canceled request must not re-enter upstream forwarding")
			require.Equal(t, 1, strings.Count(downstream.Body.String(), "event: response.failed"))
			require.Contains(t, downstream.Body.String(), "invalid_encrypted_content")
			require.NotContains(t, downstream.Body.String(), "response.completed")
		})
	}
}
