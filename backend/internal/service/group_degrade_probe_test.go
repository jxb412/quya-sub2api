package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const groupProbeUnsupported = "{\"error\":{\"code\":\"unsupported_value\",\"param\":\"reasoning.effort\",\"message\":\"Unsupported value: 'minimal' is not supported with the 'gpt-6.2-astra' model. Supported values are: 'low', 'medium', 'high', 'xhigh', and 'max'.\"}}"

func TestGroupDegradeProbeClassifier(t *testing.T) {
	none := strings.Replace(groupProbeUnsupported, "'low'", "'none', 'low'", 1)
	sse := func(event string) string { return ": keepalive\r\n\r\ndata: " + event + "\r\n\r\n" }
	created := func(model string) string {
		return sse(fmt.Sprintf("{\"type\":\"response.created\",\"response\":{\"model\":%q,\"status\":\"in_progress\"}}", model))
	}
	for _, tc := range []struct {
		name                  string
		status                int
		body, verdict, reason string
	}{
		{"supported", 400, groupProbeUnsupported, "normal", "oauth_minimal_normal"},
		{"implicit effort", 400, strings.Replace(groupProbeUnsupported, "reasoning.effort", "", 1), "normal", "oauth_minimal_normal"},
		{"none", 400, none, "degraded", "oauth_minimal_none_supported"},
		{"only other parameter", 400, strings.Replace(none, "reasoning.effort", "foo", 1), "inconclusive", ""},
		{"unknown choices", 400, strings.Replace(none, "'max'", "'never-seen'", 1), "inconclusive", ""},
		{"unknown response", 400, "<html>model_not_found</html>", "inconclusive", ""},
		{"not found", 404, "{\"error\":{\"code\":\"model_not_found\",\"message\":\"private upstream detail\"}}", "degraded", "model_not_accessible"},
		{"catalog", 400, "{\"error\":{\"subreason\":\"model_not_in_accessible_catalog\"}}", "degraded", "model_not_accessible"},
		{"generic 404", 404, "{\"error\":{\"message\":\"does not exist\"}}", "inconclusive", ""},
		{"forbidden", 403, none, "inconclusive", "http_403"},
		{"rate", 429, none, "inconclusive", "http_429"},
		{"subscription", 401, none, "inconclusive", "http_401"},
		{"empty 200", 200, "", "inconclusive", ""},
		{"unrecognized model", 200, created("unknown"), "inconclusive", ""},
		{"missing model", 200, created(""), "inconclusive", ""},
		{"ambiguous first event", 200, sse(`{"type":"response.metadata"}`) + created("gpt-6.2-astra") + sse(`{"type":"response.failed","status":429}`), "inconclusive", ""},
		{"created", 200, created("gpt-6.2-astra"), "degraded", "oauth_minimal_accepted"},
		{"alias", 200, created("gpt-6.2-astra-2026-11-01"), "degraded", "oauth_minimal_accepted"},
		{"rewrite", 200, created("gpt-6-luna"), "degraded", "silent_model_rewrite"},
		{"answer model rewrite", 200, created("gpt-6.3-astra"), "degraded", "silent_model_rewrite"},
		{"error frame", 200, sse("{\"type\":\"error\"," + groupProbeUnsupported[1:]), "normal", "oauth_minimal_normal"},
		{"failed", 200, sse("{\"type\":\"response.failed\",\"response\":" + none + "}"), "degraded", "oauth_minimal_none_supported"},
		{"rate disguised", 200, sse("{\"type\":\"error\",\"status\":429," + none[1:]), "inconclusive", ""},
		{"rate top-level status_code", 200, sse("{\"type\":\"error\",\"status_code\":429," + none[1:]), "inconclusive", ""},
		{"contradictory reasoning", 200, sse("{\"type\":\"response.created\",\"response\":{\"model\":\"gpt-6.2-astra\",\"reasoning\":{\"effort\":\"high\"}}}"), "inconclusive", ""},
		{"duplicate", 200, sse("{\"type\":\"response.created\",\"response\":{\"model\":\"gpt-6-luna\",\"model\":null}}"), "inconclusive", ""},
		{"unfinished SSE", 200, strings.TrimSpace(created("gpt-6-luna")), "inconclusive", ""},
		{"oversize", 400, none + strings.Repeat(" ", groupDegradeBodyLimit), "inconclusive", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, retry := classifyGroupProbeResponse(&http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))})
			require.False(t, retry)
			require.Equal(t, tc.verdict, got.verdict)
			if tc.reason != "" {
				require.Equal(t, tc.reason, got.reason)
			}
			require.NotContains(t, got.message, "private upstream")
		})
	}
}

type groupProbeDialer struct {
	*httpWSTestDialer
	proxy string
}

func (d *groupProbeDialer) Dial(ctx context.Context, url string, headers http.Header, proxy string) (openAIWSClientConn, int, http.Header, error) {
	d.proxy = proxy
	return d.httpWSTestDialer.Dial(ctx, url, headers, proxy)
}

func TestGroupDegradeProbeTransport(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		err    error
		dial   bool
	}{
		{"normal", 400, groupProbeUnsupported, nil, false},
		{"401", 401, "", nil, false},
		{"403", 403, "", nil, false},
		{"429", 429, "", nil, false},
		{"hidden 403", 502, "Upstream access forbidden", nil, false},
		{"hidden 429", 503, "too many concurrent requests", nil, false},
		{"metered", 502, "{\"usage\":{\"input_tokens\":12}}", nil, false},
		{"unknown error", 0, "", errors.New("private upstream detail"), false},
		{"force HTTP", 503, "", nil, false},
		{"no pool", 503, "", nil, false},
		{"force WS off", 503, "", nil, false},
		{"network", 0, "", io.ErrUnexpectedEOF, true},
		{"unavailable", 503, "unavailable", nil, true},
		{"handshake rejected", 502, "", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, account, rec := newHTTPWSPolicyTestService(t, "https://unused.example")
			account.Type = AccountTypeOAuth
			account.Credentials = map[string]any{"access_token": "fixture-token", "chatgpt_account_id": "fixture-account"}
			account.Proxy = &Proxy{ID: 4, Protocol: "http", Host: "proxy.example", Port: 8123}
			account.ProxyID = &account.Proxy.ID
			account.Extra = map[string]any{"openai_oauth_responses_websockets_v2_mode": "ctx_pool", OpenAIWSConnectTimeoutMSExtraKey: 1500}
			d := &groupProbeDialer{httpWSTestDialer: &httpWSTestDialer{events: []string{"{\"type\":\"error\"," + groupProbeUnsupported[1:]}}}
			s.getOpenAIWSConnPool().setClientDialerForTest(d)
			switch tc.name {
			case "force HTTP":
				s.cfg.Gateway.OpenAIWS.ForceHTTP = true
			case "force WS off":
				s.cfg.Gateway.OpenAIWS.OAuthEnabled = false
			case "no pool":
				account.Extra = nil
			case "handshake rejected":
				d.status = http.StatusForbidden
			}
			rec.err = tc.err
			rec.resp = &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}
			got := s.probeGroupDegrade(t.Context(), account)
			require.NotContains(t, got.message, "private upstream")
			require.Len(t, rec.requests, 1)
			require.Equal(t, account.Proxy.URL(), rec.lastProxyURL)
			require.Equal(t, "Bearer fixture-token", rec.lastReq.Header.Get("Authorization"))
			require.Equal(t, "fixture-account", rec.lastReq.Header.Get("ChatGPT-Account-ID"))
			require.NotEmpty(t, rec.lastReq.Header.Get("Originator"))
			require.Equal(t, "gpt-6.2-astra", gjson.GetBytes(rec.lastBody, "model").Str)
			require.Equal(t, "minimal", gjson.GetBytes(rec.lastBody, "reasoning.effort").Str)
			require.Equal(t, gjson.False, gjson.GetBytes(rec.lastBody, "store").Type)
			require.Equal(t, tc.dial, got.usedWS)
			if tc.dial {
				require.Equal(t, 1, d.count)
				require.Equal(t, rec.lastProxyURL, d.proxy)
				require.LessOrEqual(t, d.deadlines[0], 1500*time.Millisecond)
				require.Equal(t, "oauth_minimal_ws", got.method)
			} else {
				require.Zero(t, d.count)
			}
			if tc.name == "normal" || tc.name == "network" || tc.name == "unavailable" {
				require.Equal(t, "normal", got.verdict, got.reason)
			} else {
				require.Equal(t, "inconclusive", got.verdict, got.reason)
			}
		})
	}
}

func TestGroupDegradeProbeInvalidAccount(t *testing.T) {
	s, account, rec := newHTTPWSPolicyTestService(t, "https://unused.example")
	require.Equal(t, "unsupported_account", s.probeGroupDegrade(t.Context(), account).reason)
	account.Type = AccountTypeOAuth
	account.Credentials = map[string]any{}
	require.Equal(t, "token_unavailable", s.probeGroupDegrade(t.Context(), account).reason)
	account.Credentials["access_token"] = "fixture"
	account.Credentials["expires_at"] = "100"
	require.Equal(t, "token_unavailable", s.probeGroupDegrade(t.Context(), account).reason)
	delete(account.Credentials, "expires_at")
	account.ProxyID = &account.ID
	require.Equal(t, "proxy_unavailable", s.probeGroupDegrade(t.Context(), account).reason)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.Equal(t, "cancelled", s.probeGroupDegrade(ctx, account).reason)
	require.Empty(t, rec.requests)
}
