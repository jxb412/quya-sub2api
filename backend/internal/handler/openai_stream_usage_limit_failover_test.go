//go:build unit

package handler

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func usageLimitOAuthAccounts(count int) []service.Account {
	accounts := preContentAccounts(count)
	for i := range accounts {
		accounts[i].Name = "openai-oauth"
		accounts[i].Type = service.AccountTypeOAuth
		accounts[i].Credentials = map[string]any{"access_token": "test-token", "chatgpt_account_id": "test-account"}
	}
	return accounts
}

func TestOpenAIMessagesUsageLimitFailover(t *testing.T) {
	const (
		streamUsageLimit = `data: {"type":"response.failed","response":{"status":"failed","error":{"code":"usage_limit_reached","message":"The usage limit has been reached"}}}` + "\n\n"
		httpUsageLimit   = `{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached"}}`
	)
	streamFailure := func(frame string) func() *http.Response {
		return func() *http.Response {
			return preContentSSEResponse(io.NopCloser(strings.NewReader(preContentHandlerCreated + frame)))
		}
	}
	httpFailure := func() *http.Response {
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(httpUsageLimit)),
		}
	}

	for _, tt := range []struct {
		name      string
		accounts  []service.Account
		failures  int
		failure   func() *http.Response
		wantHits  []int64
		exhausted bool
	}{
		{
			name: "stream usage limit skips same-account retries within the OAuth budget", accounts: usageLimitOAuthAccounts(5), failures: 2,
			failure: streamFailure(streamUsageLimit), wantHits: []int64{9201, 9202, 9203},
		},
		{
			// Quya: a stream quota signal cannot reopen the request-wide OAuth budget.
			name: "stream usage limit exhausts the OAuth budget despite a later healthy account", accounts: usageLimitOAuthAccounts(5), failures: 4,
			failure: streamFailure(streamUsageLimit), wantHits: []int64{9201, 9202, 9203}, exhausted: true,
		},
		{
			name: "a direct API-key request retains the normal switch limit", accounts: preContentAccounts(5), failures: 4,
			failure: streamFailure(streamUsageLimit), wantHits: []int64{9201, 9202, 9203, 9204, 9205},
		},
		{
			name: "http usage limit without reset switches immediately", accounts: usageLimitOAuthAccounts(2), failures: 1,
			failure: httpFailure, wantHits: []int64{9201, 9202},
		},
		{
			name: "ordinary stream rate limit still retries the same account", accounts: usageLimitOAuthAccounts(2), failures: 1,
			failure: streamFailure(preContentRateLimitFailed), wantHits: []int64{9201, 9201},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec, upstream := serveMessagesScenario(t, preContentFailoverScenario{
				accounts:    tt.accounts,
				maxSwitches: 10,
				respond: func(call int) (*http.Response, error) {
					if call <= tt.failures {
						return tt.failure(), nil
					}
					return preContentSSEResponse(io.NopCloser(strings.NewReader(preContentHandlerSuccess))), nil
				},
			})

			body := rec.Body.String()
			require.Equal(t, tt.wantHits, upstream.hits, "body: %q", body)
			if tt.exhausted {
				require.Equal(t, http.StatusTooManyRequests, rec.Code, "body: %q", body)
				require.Contains(t, body, "rate_limit_error")
				require.NotContains(t, body, "answer from second account")
				return
			}
			require.Equal(t, http.StatusOK, rec.Code, "body: %q", body)
			require.Contains(t, body, "answer from second account")
		})
	}
}

func TestOpenAIOAuth429ChatAfterKeepaliveOnlyWrite(t *testing.T) {
	rec, upstream := serveMessagesScenario(t, preContentFailoverScenario{
		path:        "/v1/chat/completions",
		accounts:    usageLimitOAuthAccounts(2),
		requestBody: `{"model":"gpt-5.4","messages":[{"role":"user","content":"` + strings.Repeat("a", 70*1024) + `"}],"stream":true}`,
		respond: func(call int) (*http.Response, error) {
			if call == 1 {
				return chatKeepaliveStallThenEnd(preContentRateLimitFailed), nil
			}
			return preContentSSEResponse(io.NopCloser(strings.NewReader(preContentHandlerSuccess))), nil
		},
	})
	body := rec.Body.String()
	require.Equal(t, []int64{9201, 9201}, upstream.hits, "body: %q", body)
	require.True(t, strings.HasPrefix(body, ":\n\n"), "body: %q", body)
	require.Contains(t, body, "answer from second account")
	require.Equal(t, 1, strings.Count(body, "data: [DONE]"))
	requireNoBareJSONLine(t, body)
}

func TestOpenAIOAuth429ChatRetryDiscardsPreviousRefusalMark(t *testing.T) {
	accounts := usageLimitOAuthAccounts(1)
	accounts[0].GroupIDs = []int64{3132}
	accounts[0].Extra = map[string]any{service.OpenAIOAuth429RetryIntervalMSExtraKey: 0}
	// The bridge sees the refusal metadata before the attempt fails, but
	// no refusal delta or other semantic output is sent to the client.
	const refused = `data: {"type":"response.refusal.done","refusal":"discarded refusal"}` + "\n\n"
	upstream := newAstraProCapturedUpstream(
		preContentSSEResponse(io.NopCloser(strings.NewReader(refused+preContentRateLimitFailed))),
		preContentSSEResponse(io.NopCloser(strings.NewReader(preContentHandlerSuccess))),
	)
	h, _ := newRequestFilteredHandler(t, accounts, upstream, &filteredFixture{})
	c, rec := newAstraProFailoverContext(t, `{"model":"gpt-5.4","messages":[{"role":"user","content":"hello"}],"stream":true}`)
	c.Request.URL.Path = "/v1/chat/completions"
	h.ChatCompletions(c)

	_, ids, _ := upstream.snapshot()
	require.Equal(t, []int64{9201, 9201}, ids, rec.Body.String())
	require.Contains(t, rec.Body.String(), "answer from second account")
	require.NotContains(t, rec.Body.String(), "discarded refusal")
	require.Nil(t, service.GetOpsOpenAISafety(c))
}
