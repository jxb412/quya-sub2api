//go:build unit

package service

import (
	"errors"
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

func TestOpenAIConcurrencyTerminalSSEUsesAccount429Policy(t *testing.T) {
	const authFailure = `{"type":"response.failed","response":{"status":"failed","error":{"type":"authentication_error","message":"Authentication failed: status 503: too many concurrent requests"}}}`
	const bareError = `{"type":"error","error":{"message":"Too many active upstream calls"}}`
	for _, tc := range []struct {
		name                               string
		frame                              string
		wireStatus                         int
		passthrough, buffered, afterOutput bool
	}{
		{"native failed", authFailure, http.StatusUnauthorized, false, false, false},
		{"passthrough error", bareError, http.StatusBadGateway, true, false, false},
		{"buffered bare error", bareError, http.StatusBadGateway, false, true, false},
		{"buffered passthrough failed", authFailure, http.StatusUnauthorized, true, true, false},
		{"already delivered output", authFailure, http.StatusUnauthorized, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			body := "data: " + tc.frame + "\n\n"
			if tc.afterOutput {
				body = "data: " + `{"type":"response.output_text.delta","delta":"visible"}` + "\n\n" + body
			}
			headers := http.Header{}
			headers.Set("Content-Type", "text/event-stream")
			// A successful transport handshake may report an old quota snapshot;
			// a terminal concurrency error must not turn that snapshot into a lock.
			headers.Set("x-codex-primary-used-percent", "100")
			headers.Set("x-codex-primary-reset-after-seconds", "1800")
			headers.Set("x-codex-primary-window-minutes", "300")
			resp := &http.Response{StatusCode: http.StatusOK, Header: headers, Body: io.NopCloser(strings.NewReader(body))}
			cfg := &config.Config{Gateway: config.GatewayConfig{MaxLineSize: defaultMaxLineSize}}
			repo := &rateLimitAccountRepoStub{}
			s := &OpenAIGatewayService{cfg: cfg, rateLimitService: NewRateLimitService(repo, nil, cfg, nil, nil)}
			s.rateLimitService.SetAccountRuntimeBlocker(s)
			account := &Account{ID: 33, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{"refresh_token": "test"}, Extra: map[string]any{OpenAIOAuth429RetryCountExtraKey: 2}}
			const model = "gpt-6.2-sol"
			var err error
			switch {
			case tc.buffered && tc.passthrough:
				_, err = s.handlePassthroughSSEToJSON(resp, c, account, []byte(body), model, model)
			case tc.buffered:
				_, err = s.handleSSEToJSON(resp, c, account, []byte(body), model, model)
			case tc.passthrough:
				_, err = s.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, time.Now(), model, model)
			default:
				_, err = s.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), model, model)
			}
			require.Zero(t, repo.tempCalls)
			require.Zero(t, repo.setErrorCalls)
			require.Zero(t, repo.rateLimitedCalls)
			require.False(t, s.isOpenAIAccountRuntimeBlocked(account))
			require.Equal(t, tc.wireStatus, c.GetInt(OpsUpstreamStatusCodeKey))
			var failover *UpstreamFailoverError
			if tc.afterOutput {
				require.True(t, c.Writer.Written())
				require.False(t, errors.As(err, &failover), "do not replay delivered output")
				return
			}
			require.False(t, c.Writer.Written())
			require.ErrorAs(t, err, &failover)
			require.Equal(t, http.StatusTooManyRequests, failover.StatusCode)
			require.True(t, failover.IsOpenAIOAuth429Retry())
			require.Equal(t, 2, failover.SameAccountRetryMax)
			require.Equal(t, 500*time.Millisecond, failover.SameAccountRetryDelay)
		})
	}
}
