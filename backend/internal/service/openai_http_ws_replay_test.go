package service

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestHTTPWSConfiguredAcquireBudget(t *testing.T) {
	for _, retries := range []int{0, 2} {
		dialer := &httpWSTestDialer{dialErr: errors.New("unavailable")}
		svc, account := newHTTPWSTestService(t, dialer)
		account.Extra = map[string]any{OpenAIWSConnectTimeoutMSExtraKey: 250, OpenAIWSConnectRetryCountExtraKey: retries, OpenAIWSDialBurstExtraKey: retries + 1}
		req, attempt := newHTTPWSTestRequest(t, "key:1/session:1", `{"input":[]}`)
		_, handled, err := svc.connectOpenAIHTTPWSPool(req, "", account, attempt)
		require.NoError(t, err)
		require.False(t, handled)
		require.True(t, attempt.fallback.Load())
		require.Len(t, dialer.deadlines, retries+1)
		for _, remaining := range dialer.deadlines {
			require.Positive(t, remaining)
			require.LessOrEqual(t, remaining, 250*time.Millisecond)
		}
	}
}

func TestHTTPWSOptionalReplayBeforeOutput(t *testing.T) {
	for _, tc := range []struct {
		name     string
		events   []string
		writeErr error
		httpErr  error
		stream   bool
	}{
		{name: "early EOF", events: []string{}, stream: true},
		{name: "metadata only", events: []string{`{"type":"response.created","response":{"id":"resp_discard","status":"in_progress","output":[]}}`}, stream: true},
		{name: "broken write", writeErr: io.ErrClosedPipe, stream: true},
		{name: "sync", events: []string{}},
		{name: "HTTP failure cannot dispatch again", events: []string{}, httpErr: io.ErrUnexpectedEOF, stream: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, account, httpUp := newHTTPWSPolicyTestService(t, "https://example.com")
			account.Extra[OpenAIWSHTTPReplayEnabledExtraKey] = true
			dialer := &httpWSTestDialer{events: tc.events, writeErr: tc.writeErr}
			svc.getOpenAIWSConnPool().setClientDialerForTest(dialer)
			c, rec := newHTTPWSPolicyTestContext("/v1/responses")
			body := `{"model":"gpt-6.1-sol","stream":false,"store":false,"input":"hello"}`
			if tc.stream {
				body = strings.Replace(body, "false", "true", 1)
				httpUp.resp.Header.Set("Content-Type", "text/event-stream")
				httpUp.resp.Body = io.NopCloser(strings.NewReader("data: " + `{"type":"response.output_text.delta","delta":"hello from pool"}` + "\n\ndata: " + `{"type":"response.completed","response":` + httpWSPolicyResponse + "}\n\n"))
			}
			httpUp.err = tc.httpErr
			result, err := svc.Forward(t.Context(), c, account, []byte(body))
			require.Len(t, httpUp.requests, 1)
			require.Equal(t, 1, dialer.count)
			require.Equal(t, "hello", gjson.GetBytes(httpUp.lastBody, "input").String())
			require.False(t, gjson.GetBytes(httpUp.lastBody, "type").Exists())
			if tc.httpErr != nil {
				require.Error(t, err)
				var failover *UpstreamFailoverError
				if errors.As(err, &failover) {
					require.False(t, failover.ShouldRetryNextAccount())
					require.False(t, failover.RetryableOnSameAccount)
				}
				return
			}
			require.NoError(t, err)
			require.NotNil(t, result)
			require.False(t, result.OpenAIWSMode)
			require.NotEqual(t, "resp_discard", result.ResponseID)
			require.NotContains(t, rec.Body.String(), "resp_discard")
			require.Contains(t, rec.Body.String(), "hello from pool")
		})
	}
}

func TestHTTPWSReplayRequiresUnambiguousStatelessRequest(t *testing.T) {
	require.True(t, openAIHTTPWSReplayable([]byte(`{"store":false,"tools":[{"type":"function","name":"lookup"}]}`)))
	for _, body := range []string{
		`{"input":"hi"}`,
		`{"store":null}`,
		`{"store":false,"store":true}`,
		`{"store":false,"tools":[],"tools":[{"type":"mcp"}]}`,
		`{"store":false,"tools":[{"type":"namespace","tools":[{"type":"function","type":"mcp"}]}]}`,
	} {
		require.False(t, openAIHTTPWSReplayable([]byte(body)), body)
	}
}

func TestHTTPWSRecoveryHonorsCancellationAndUsage(t *testing.T) {
	svc, account, upstream := newHTTPWSPolicyTestService(t, "https://example.com")
	account.Extra[OpenAIWSHTTPReplayEnabledExtraKey] = true
	c, _ := newHTTPWSPolicyTestContext("/v1/responses")
	clientCtx, disconnect := context.WithCancel(t.Context())
	defer disconnect()
	c.Request = c.Request.WithContext(clientCtx)
	original, attempt := newHTTPWSTestRequest(t, "test-session", `{"input":[],"store":false}`)
	replay := &openAIHTTPWSReplay{original: original, accountID: account.ID}
	replay.transportFailure(t.Context(), io.EOF)
	require.False(t, replay.prepare(t.Context(), c, &OpenAIForwardResult{Usage: OpenAIUsage{CacheCreation12hInputTokens: 1}}))
	require.True(t, replay.prepare(t.Context(), c, nil))
	require.False(t, replay.prepare(t.Context(), c, nil))
	attempt.sent.Store(true)
	attempt.replay = replay
	disconnect() // HTTP has a detached upstream context, but the client left during preparation.
	_, handled, err := svc.connectOpenAIHTTPWSPool(original, "", account, attempt)
	require.True(t, handled)
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, upstream.requests)
}

func TestHTTPWSOptionalReplayBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, extra, event string }{
		{"stored", `,"store":true`, ""},
		{"parent", `,"previous_response_id":"resp_prev"`, ""},
		{"conversation", `,"conversation":"conv_a"`, ""},
		{"tool", `,"tools":[{"type":"mcp","server_label":"demo","server_url":"https://example.com"}]`, ""},
		{"usage", "", `{"type":"response.in_progress","response":{"id":"resp_a","usage":{"input_tokens":3}}}`},
		{"output", "", `{"type":"response.output_text.delta","delta":"first token"}`},
		{"failed", "", `{"type":"response.failed","response":{"id":"resp_a","status":"failed","error":{"code":"server_error","message":"failed"}}}`},
		{"invalid", "", `bad`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, account, httpUp := newHTTPWSPolicyTestService(t, "https://example.com")
			account.Extra[OpenAIWSHTTPReplayEnabledExtraKey] = true
			dialer := &httpWSTestDialer{events: []string{}}
			if tc.event != "" {
				dialer.events = append(dialer.events, tc.event)
			}
			svc.getOpenAIWSConnPool().setClientDialerForTest(dialer)
			c, _ := newHTTPWSPolicyTestContext("/v1/responses")
			if tc.name != "stored" {
				tc.extra += `,"store":false`
			}
			_, _ = svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-6.1-sol","stream":true,"input":"hello"`+tc.extra+`}`))
			require.Empty(t, httpUp.requests)
			require.Len(t, dialer.conns, 1)
			require.Len(t, dialer.conns[0].writes, 1)
		})
	}
}
