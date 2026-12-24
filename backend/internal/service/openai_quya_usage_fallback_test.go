package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func TestQuyaGPTUsageFallbackPreservesUnsuccessfulAndNonGPT(t *testing.T) {
	for _, tc := range []struct {
		model string
		data  string
	}{
		{"gpt-image-2", httpWSPolicyResponse}, {"claude-4", httpWSPolicyResponse},
		{"gpt-6.3-astra", `{"status":"failed","output":[{"type":"message","content":"partial"}]}`},
		{"gpt-6-luna", `{"status":"incomplete","output":[{"type":"message","content":"partial"}]}`},
		{"gpt-6-luna", `{"type":"response.cancelled","response":{"output":[{"type":"message","content":"partial"}]}}`},
		{"gpt-6-luna", `{"status":"queued","output":[{"type":"message","content":"partial"}]}`},
		{"gpt-6-luna", `{"status":"completed","error":{"message":"failed"},"output":[{"type":"message","content":"partial"}]}`},
		{"gpt-6-luna", `{"status":"completed","output":[{"type":"message","content":" "}]}`},
		{"gpt-6-luna", `{"status":"completed","output":[{"type":"reasoning","summary":[{"type":"summary_text","text":"partial"}]}]}`},
		{"gpt-6-luna", `{"status":"completed","output":[{"type":"message","content":"hi"}],"usage":{"total_tokens":21}}`},
	} {
		data := tc.data
		if data == httpWSPolicyResponse {
			data, _ = sjson.Delete(data, "usage")
		}
		f := newGPTUsageFallback([]byte(nonstreamSyntheticRequest), tc.model)
		var actual OpenAIUsage
		require.Equal(t, data, string(f.complete([]byte(data), &actual)), tc.model)
		require.Zero(t, actual)
	}
}

func TestQuyaGPTUsageFallbackToolAndSSEEventName(t *testing.T) {
	for _, model := range []string{"gpt-5.4", "openai/gpt-6.3-astra", "gpt-6.1-sol"} {
		f := newGPTUsageFallback([]byte(nonstreamSyntheticRequest), model)
		f.observeEvent([]byte(`{"output_index":0,"item":{"type":"function_call","name":"search"}}`), "response.output_item.added")
		f.observeEvent([]byte(`{"output_index":0,"delta":"{\"query\":\"weather\"}"}`), "response.function_call_arguments.delta")
		var usage OpenAIUsage
		out := f.completeEvent([]byte(`{"response":{"status":"completed","output":[]}}`), "response.done", &usage)
		require.Positive(t, usage.OutputTokens, model)
		require.EqualValues(t, usage.InputTokens+usage.OutputTokens, gjson.GetBytes(out, "response.usage.total_tokens").Int())
	}
}

func TestQuyaGPTUsageFallbackResponses(t *testing.T) {
	const message = `[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"A short answer"}]}]`
	const delta = "data: " + `{"type":"response.output_text.delta","delta":"A short answer"}` + "\n\n"
	const prior = "data: " + `{"type":"response.in_progress","response":{"usage":{"input_tokens":17,"output_tokens":5,"input_tokens_details":{"cached_tokens":11}}}}` + "\n\n"
	for _, pass := range []bool{false, true} {
		for _, kind := range []string{"json", "stream", "aggregate"} {
			for _, tc := range []struct{ name, frames, report string }{
				{"missing", "", ""}, {"empty", "", `{}`}, {"null", "", "null"},
				{"reported", "", `{"input_tokens":32,"output_tokens":9,"total_tokens":41,"output_tokens_details":{"reasoning_tokens":4}}`},
				{"zero", "", `{"input_tokens":0,"output_tokens":0,"total_tokens":0}`},
				{"progressive", prior, `{}`}, {"delta_only", delta, ""},
			} {
				if kind == "json" && tc.frames != "" {
					continue
				}
				t.Run(fmt.Sprintf("pass=%t/%s/%s", pass, kind, tc.name), func(t *testing.T) {
					svc, account, upstream := newHTTPWSPolicyTestService(t, "https://upstream.example")
					account.Extra["openai_passthrough"] = pass
					account.Extra["openai_apikey_responses_websockets_v2_mode"] = "off"
					final := `{"id":"resp_luna","object":"response","model":"gpt-6-luna","status":"completed","output":` + message + `}`
					if tc.name == "delta_only" {
						final, _ = sjson.SetRaw(final, "output", "[]")
					}
					if tc.report != "" {
						final, _ = sjson.SetRaw(final, "usage", tc.report)
					}
					contentType, response := "application/json", final
					if kind != "json" {
						contentType = "text/event-stream"
						response = tc.frames + "data: " + `{"type":"response.completed","response":` + final + `}` + "\n\ndata: [DONE]\n\n"
					}
					upstream.resp = &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(response))}
					c, rec := newHTTPWSPolicyTestContext("/v1/responses")
					req := fmt.Sprintf(`{"model":"gpt-6-luna","input":"Tell me a story","stream":%t}`, kind == "stream")
					result, err := svc.Forward(context.Background(), c, account, []byte(req))
					require.NoError(t, err)
					require.Len(t, upstream.requests, 1)
					require.NotContains(t, rec.Body.String(), "local_estimate")
					out := rec.Body.String()
					if kind == "stream" {
						terminal, data, found := extractOpenAISSETerminalEvent(out)
						require.True(t, found)
						require.Equal(t, "response.completed", terminal)
						out = gjson.GetBytes(data, "response").Raw
					}
					report := gjson.Get(out, "usage")
					require.True(t, report.IsObject(), out)
					u := result.Usage
					require.EqualValues(t, u.InputTokens, report.Get("input_tokens").Int())
					require.EqualValues(t, u.OutputTokens, report.Get("output_tokens").Int())
					require.EqualValues(t, u.InputTokens+u.OutputTokens, report.Get("total_tokens").Int())
					switch tc.name {
					case "reported", "zero":
						require.JSONEq(t, tc.report, report.Raw)
					case "progressive":
						require.Equal(t, 17, u.InputTokens)
						require.Equal(t, 5, u.OutputTokens)
						require.Equal(t, 11, u.CacheReadInputTokens)
						require.EqualValues(t, 11, report.Get("input_tokens_details.cached_tokens").Int())
					default:
						require.Positive(t, u.InputTokens)
						require.Positive(t, u.OutputTokens)
						require.Zero(t, u.CacheReadInputTokens)
						require.NotContains(t, report.Raw, "reasoning_tokens")
					}
				})
			}
		}
	}
}
