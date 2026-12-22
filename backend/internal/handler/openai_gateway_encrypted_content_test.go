package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 2026-12-04: a request-scoped encrypted-history failure must not lower account
// health and cause subsequent turns to escape to another incompatible account.
func TestOpenAIEncryptedContentAccountFailureAttribution(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{name: "no failure", err: nil, want: false},
		{name: "local input rejection", err: &service.OpenAIInputLimitError{Limit: 1000}, want: false},
		{name: "unclassified context text", err: errors.New("context_length_exceeded"), want: true},
		{name: "classified encrypted history", err: service.ErrOpenAIInvalidEncryptedContent, want: false},
		{name: "wrapped encrypted history", err: fmt.Errorf("response failed: %w", service.ErrOpenAIInvalidEncryptedContent), want: false},
		{name: "unclassified matching text", err: errors.New("Encrypted function output content could not be decrypted or decoded."), want: true},
		{name: "unclassified matching code", err: errors.New("invalid_encrypted_content"), want: true},
		{name: "network failure", err: errors.New("upstream connection reset"), want: true},
		{name: "authentication failure", err: &service.UpstreamFailoverError{StatusCode: 401}, want: true},
		{name: "rate limit", err: &service.UpstreamFailoverError{StatusCode: 429}, want: true},
		{name: "upstream timeout", err: context.DeadlineExceeded, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			require.Equal(t, tc.want, shouldReportOpenAIForwardAccountFailure(tc.err))
			require.Equal(t, tc.want, shouldReportOpenAIHTTPAccountFailure(c, tc.err))
			require.Equal(t, tc.want, shouldReportOpenAIWSProxyAccountFailure(tc.err))
		})
	}
}
