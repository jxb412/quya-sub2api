//go:build unit

package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpenAIConcurrencyEndpointsUseExisting429Policy(t *testing.T) {
	const rejection = `{"error":{"type":"authentication_error","message":"Authentication failed: status 503: too many concurrent requests"}}`
	for _, tc := range []struct {
		name, path, request, accountType string
		wantStatus                       int
	}{
		{"alpha OAuth", "/v1/alpha/search", `{"id":"search-session","model":"gpt-5.6-sol","commands":{}}`, AccountTypeSetupToken, http.StatusTooManyRequests},
		{"images OAuth", "/v1/images/generations", `{"model":"gpt-image-1","prompt":"cat","response_format":"b64_json"}`, AccountTypeOAuth, http.StatusUnauthorized},
		{"images API key", "/v1/images/generations", `{"model":"gpt-image-1","prompt":"cat","response_format":"b64_json"}`, AccountTypeAPIKey, http.StatusUnauthorized},
		{"embeddings API key", "/v1/embeddings", `{"model":"text-embedding-3-small","input":"hello"}`, AccountTypeAPIKey, http.StatusTooManyRequests},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(tc.request)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, bytes.NewReader(body))
			c.Request.Header.Set("Content-Type", "application/json")
			s := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusUnauthorized,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(rejection)),
			}}}
			account := &Account{ID: 45, Platform: PlatformOpenAI, Type: tc.accountType, Concurrency: 1,
				Credentials: map[string]any{"access_token": "test-access", "chatgpt_account_id": "test-account", "api_key": "test-key"},
				Extra:       map[string]any{OpenAIOAuth429RetryCountExtraKey: 2},
			}
			var err error
			switch tc.path {
			case "/v1/images/generations":
				parsed, parseErr := s.ParseOpenAIImagesRequest(c, body)
				require.NoError(t, parseErr)
				_, err = s.ForwardImages(context.Background(), c, account, body, parsed, "")
			case "/v1/alpha/search":
				_, err = s.ForwardAlphaSearch(context.Background(), c, account, body)
			case "/v1/embeddings":
				_, err = s.ForwardEmbeddings(context.Background(), c, account, body, "")
			}
			var failover *UpstreamFailoverError
			require.ErrorAs(t, err, &failover)
			require.Equal(t, tc.wantStatus, failover.StatusCode)
			require.False(t, c.Writer.Written())
			if tc.accountType == AccountTypeAPIKey || tc.wantStatus != http.StatusTooManyRequests {
				require.False(t, failover.IsOpenAIOAuth429Retry())
				require.False(t, failover.RetryableOnSameAccount)
			} else {
				require.True(t, failover.IsOpenAIOAuth429Retry())
				require.Equal(t, 2, failover.SameAccountRetryMax)
				require.Equal(t, 500*time.Millisecond, failover.SameAccountRetryDelay)
			}
		})
	}
}
