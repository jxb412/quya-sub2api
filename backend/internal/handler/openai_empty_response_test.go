//go:build unit

package handler

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type emptySwitchUpstream struct {
	firstOutputSwitchUpstream
	empty string
}

func (u *emptySwitchUpstream) Do(req *http.Request, proxy string, id int64, concurrency int) (*http.Response, error) {
	if id == 2 && u.recoverAt == 2 {
		return u.firstOutputSwitchUpstream.Do(req, proxy, id, concurrency)
	}
	u.mu.Lock()
	u.accounts = append(u.accounts, id)
	u.mu.Unlock()
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(u.empty))}, nil
}

func TestOpenAIEmptyResponseFailover(t *testing.T) {
	const meta = "data: {\"type\":\"codex.rate_limits\"}\n\ndata: {\"type\":\"response.metadata\"}\n\n"
	for _, tc := range []struct {
		name, body        string
		recoverAt, status int
		ids               []int64
	}{
		{"metadata eof", meta, 2, 200, []int64{1, 2}},
		{"only done", meta + "data: [DONE]\n\n", 0, 502, []int64{1, 2}},
		{"no output", meta + `data: {"type":"response.completed","response":{"output":[]}}` + "\n\n", 0, 502, []int64{1, 2}},
		{"usage forbids replay", meta + `data: {"type":"response.completed","response":{"output":[],"usage":{"input_tokens":50,"output_tokens":4}}}` + "\n\n", 2, 502, []int64{1}},
		{"tool usage forbids replay", meta + `data: {"type":"response.done","response":{"output":[],"tool_usage":{"web_search":{"num_requests":1}}}}` + "\n\n", 2, 502, []int64{1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := &emptySwitchUpstream{empty: tc.body}
			u.recoverAt = tc.recoverAt
			h := newFirstOutputSwitchLimitHandler(t, 3, u)
			c, rec := newFirstOutputSwitchLimitContext(t)
			h.Responses(c)
			require.Equal(t, tc.ids, u.callIDs())
			require.Equal(t, tc.status, rec.Code)
			require.NotContains(t, rec.Body.String(), "codex.rate_limits")
			if tc.status == 502 {
				require.JSONEq(t, `{"error":{"type":"upstream_error","code":"empty_response","message":"The upstream model returned no usable output. Please retry."}}`, rec.Body.String())
				require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
			} else {
				require.Contains(t, rec.Body.String(), `"delta":"ok"`)
				require.NotContains(t, rec.Body.String(), "response.failed")
			}
		})
	}
}

func TestOpenAIEmptyResponseAfterHeartbeat(t *testing.T) {
	c, rec := newFirstOutputSwitchLimitContext(t)
	c.Header("Content-Type", "text/event-stream")
	_, _ = c.Writer.WriteString(":\n\n")
	c.Writer.Flush()
	h := newFirstOutputSwitchLimitHandler(t, 3, &emptySwitchUpstream{empty: "data: [DONE]\n\n"})
	h.Responses(c)
	require.Equal(t, 200, rec.Code)
	require.Equal(t, 1, strings.Count(rec.Body.String(), "event: response.failed"))
	_, data, ok := strings.Cut(rec.Body.String(), "data: ")
	require.True(t, ok)
	require.Equal(t, "empty_response", gjson.Get(data, "response.error.code").Str)
	require.NotContains(t, rec.Body.String(), "[DONE]")
}
