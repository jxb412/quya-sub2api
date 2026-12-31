//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGPTUsageRawChat(t *testing.T) {
	const start = `data: {"id":"chatcmpl_luna","created":123,"choices":[{"index":0,"delta":{"content":"hello "}}]}` + "\n\n"
	const stop = `data: {"id":"chatcmpl_luna","choices":[{"index":0,"delta":{"content":"world"},"finish_reason":"stop"}]}` + "\n\n"
	const done = "data: [DONE]\n\n"
	const jsonCompletion = `{"id":"chatcmpl_luna","object":"chat.completion","extra":42,"choices":[{"index":0,"message":{"role":"assistant","content":"hello world"},"finish_reason":"stop"}]`
	const usageChunk = `data: {"choices":[],"usage":{"prompt_tokens":71,"completion_tokens":9,"total_tokens":80}}` + "\n\n"
	for _, tc := range []struct {
		name     string
		body     string
		stream   bool
		skip     bool
		real     bool
		canceled bool
	}{
		{name: "json", body: jsonCompletion + "}"},
		{name: "null", body: jsonCompletion + `,"usage":null}`},
		{name: "json explicit zero", body: jsonCompletion + `,"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}`, skip: true},
		{name: "non-gpt", body: jsonCompletion + "}", skip: true},
		{name: "json failed", body: jsonCompletion + `,"error":{"message":"failed"}}`, skip: true},
		{name: "stream before done", body: start + stop + done, stream: true},
		{name: "stream clean eof", body: start + stop, stream: true},
		{name: "stream late usage", body: start + stop + usageChunk + done, stream: true, real: true},
		{name: "drain without usage", body: start + stop + done, stream: true, skip: true, canceled: true},
		{name: "drain with usage", body: start + stop + usageChunk + done, stream: true, real: true, canceled: true},
		{name: "whitespace", body: strings.Replace(jsonCompletion, "hello world", "  ", 1) + "}", skip: true},
		{name: "reasoning only", body: strings.Replace(jsonCompletion, "content", "reasoning_content", 1) + "}", skip: true},
		{name: "stream explicit zero", body: start + stop + `data: {"choices":[],"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}` + "\n\n" + done, stream: true, skip: true},
		{name: "stream no finish", body: start + done, stream: true, skip: true},
		{name: "stream length", body: start + strings.Replace(stop, `"stop"`, `"length"`, 1) + done, stream: true, skip: true},
		{name: "stream error", body: start + stop + `data: {"error":{"message":"bad"}}` + "\n\n" + done, stream: true, skip: true},
		{name: "tool", body: `data: {"id":"chatcmpl_luna","created":123,"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"x","type":"function","function":{"name":"count","arguments":"{"}}]}}]}` + "\n\n" + `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"}"}}]},"finish_reason":"tool_calls"}]}` + "\n\n" + done, stream: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := "gpt-6-luna"
			if tc.name == "non-gpt" {
				model = "deepseek-v4-pro"
			}
			stream, ct := "false", "application/json"
			if tc.stream {
				stream, ct = "true", "text/event-stream"
			}
			req := `{"model":"` + model + `","messages":[{"role":"user","content":"Say hello"}],"stream":` + stream + `}`
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(req))
			if tc.canceled {
				ctx, cancel := context.WithCancel(c.Request.Context())
				c.Request = c.Request.WithContext(ctx)
				cancel()
			}
			resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{ct}}, Body: io.NopCloser(strings.NewReader(tc.body))}
			svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: &httpUpstreamRecorder{resp: resp}}
			result, err := svc.forwardAsRawChatCompletions(context.Background(), c, rawChatCompletionsTestAccount(), []byte(req), "")
			require.NoError(t, err)
			require.NotNil(t, result)
			out := rec.Body.String()
			if tc.skip {
				require.Equal(t, tc.body, out)
				require.Zero(t, result.Usage.InputTokens)
				require.Zero(t, result.Usage.OutputTokens)
				return
			}
			if tc.real {
				require.Equal(t, tc.body, out)
				require.Equal(t, 71, result.Usage.InputTokens)
				require.Equal(t, 9, result.Usage.OutputTokens)
				return
			}
			require.Positive(t, result.Usage.InputTokens)
			require.Positive(t, result.Usage.OutputTokens)
			usage := gjson.Get(out, "usage")
			if tc.stream {
				require.Equal(t, 1, strings.Count(out, `"usage":`))
				require.True(t, strings.HasPrefix(out, strings.TrimSuffix(tc.body, done)))
				if strings.HasSuffix(tc.body, done) {
					require.True(t, strings.HasSuffix(out, done))
				}
				for _, line := range strings.Split(out, "\n") {
					if strings.Contains(line, `"usage":`) {
						chunk := gjson.Parse(strings.TrimPrefix(line, "data: "))
						require.Equal(t, "chatcmpl_luna", chunk.Get("id").String())
						require.Equal(t, "chat.completion.chunk", chunk.Get("object").String())
						require.Equal(t, model, chunk.Get("model").String())
						require.Equal(t, "[]", chunk.Get("choices").Raw)
						usage = chunk.Get("usage")
					}
				}
			} else {
				require.Equal(t, "42", gjson.Get(out, "extra").Raw)
			}
			require.Equal(t, int64(result.Usage.InputTokens), usage.Get("prompt_tokens").Int())
			require.Equal(t, int64(result.Usage.OutputTokens), usage.Get("completion_tokens").Int())
			require.Equal(t, int64(result.Usage.InputTokens+result.Usage.OutputTokens), usage.Get("total_tokens").Int())
			require.NotContains(t, out, "local_estimate")
		})
	}
}

func TestGPTUsageCompatResponses(t *testing.T) {
	const model = "gpt-6-luna"
	req := []byte(`{"model":"gpt-6-luna","input":"Say hello","stream":true}`)
	const events = `data: {"type":"response.created","response":{"id":"resp_luna","model":"gpt-6-luna"}}

data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"hello world"}

data: {"type":"response.completed","response":{"id":"resp_luna","model":"gpt-6-luna","status":"completed","output":[]}}

`
	for _, kind := range []string{"chat", "chat stream", "messages", "messages stream"} {
		t.Run(kind, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(events))}
			svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
			account := rawChatCompletionsTestAccount()
			fallback := newHTTPGPTUsageFallback(account, resp.StatusCode, model, req)
			var result *OpenAIForwardResult
			var err error
			switch kind {
			case "chat":
				result, err = svc.handleChatBufferedStreamingResponseWithRequest(resp, c, account, model, model, model, time.Now(), req)
			case "chat stream":
				result, err = svc.handleChatStreamingResponse(resp, c, account, model, model, model, time.Now(), len(req), fallback)
			case "messages":
				result, err = svc.handleAnthropicBufferedStreamingResponseWithUsage(resp, c, account, model, model, model, time.Now(), fallback)
			case "messages stream":
				result, err = svc.handleAnthropicStreamingResponse(resp, c, account, model, model, model, time.Now(), fallback)
			}
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Positive(t, result.Usage.InputTokens)
			require.Positive(t, result.Usage.OutputTokens)
			out := rec.Body.String()
			usage := gjson.Get(out, "usage")
			if strings.Contains(kind, "stream") {
				for _, line := range strings.Split(out, "\n") {
					if u := gjson.Get(strings.TrimPrefix(line, "data: "), "usage"); u.IsObject() {
						usage = u
					}
				}
			}
			if strings.HasPrefix(kind, "chat") {
				require.Equal(t, int64(result.Usage.InputTokens), usage.Get("prompt_tokens").Int())
				require.Equal(t, int64(result.Usage.OutputTokens), usage.Get("completion_tokens").Int())
				require.Equal(t, int64(result.Usage.InputTokens+result.Usage.OutputTokens), usage.Get("total_tokens").Int())
			} else {
				require.Equal(t, int64(result.Usage.InputTokens), usage.Get("input_tokens").Int())
				require.Equal(t, int64(result.Usage.OutputTokens), usage.Get("output_tokens").Int())
			}
			require.NotContains(t, out, "local_estimate")
		})
	}
}

func TestChatRefusalSnapshotsAndUsage(t *testing.T) {
	const model = "gpt-6-luna"
	const refusal = "I cannot help with that."
	const delta = `data: {"type":"response.refusal.delta","delta":"I cannot "}` + "\n\n"
	const done = `data: {"type":"response.refusal.done","refusal":"` + refusal + `"}` + "\n\n"
	const part = `data: {"type":"response.content_part.done","part":{"type":"refusal","refusal":"` + refusal + `"}}` + "\n\n"
	const message = `{"type":"message","role":"assistant","content":[{"type":"refusal","refusal":"` + refusal + `"}]}`
	const item = `data: {"type":"response.output_item.done","item":` + message + `}` + "\n\n"
	const terminal = `data: {"type":"response.completed","response":{"status":"completed","output":[]`
	request := []byte(`{"model":"gpt-6-luna","input":"Hello","stream":true}`)
	estimate, err := estimateOpenAINonStreamingRecoveredUsage(request, []byte("["+message+"]"), model)
	require.NoError(t, err)
	require.Positive(t, estimate.OutputTokens)
	for _, tc := range []struct {
		name, frames, usage string
		want                OpenAIUsage
	}{
		{"refusal done", done, "", estimate},
		{"content part done", part, "", estimate},
		{"partial then snapshots", delta + done + part, "", estimate},
		{"repeated snapshots", delta + done + part + item, "", estimate},
		{"actual usage", done, `,"usage":{"input_tokens":71,"output_tokens":9,"total_tokens":80}`, OpenAIUsage{InputTokens: 71, OutputTokens: 9}},
		{"explicit zero", part, `,"usage":{"input_tokens":0,"output_tokens":0,"total_tokens":0}`, OpenAIUsage{}},
	} {
		for _, mode := range []string{"stream", "buffered"} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
				resp := bufferedHostedItemsSSEResponse(tc.frames + terminal + tc.usage + "}}\n\n")
				svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
				account := rawChatCompletionsTestAccount()
				var result *OpenAIForwardResult
				var err error
				if mode == "stream" {
					meter := newHTTPGPTUsageFallback(account, resp.StatusCode, model, request)
					result, err = svc.handleChatStreamingResponse(resp, c, account, model, model, model, time.Now(), openAISilentRefusalMinRequestBodyBytes, meter)
				} else {
					result, err = svc.handleChatBufferedStreamingResponseWithRequest(resp, c, account, model, model, model, time.Now(), request)
				}
				require.NoError(t, err)
				require.NotNil(t, result)
				out := rec.Body.String()
				usage := gjson.Get(out, "usage")
				if mode == "stream" {
					require.Equal(t, refusal, bufferedParityStreamedText(out, "/v1/chat/completions", "refusal"))
					for _, line := range strings.Split(out, "\n") {
						if u := gjson.Get(strings.TrimPrefix(line, "data: "), "usage"); u.IsObject() {
							usage = u
						}
					}
				} else {
					require.Equal(t, refusal, gjson.Get(out, "choices.0.message.refusal").String())
				}
				require.Equal(t, 1, strings.Count(out, `"usage":`))
				require.Equal(t, tc.want.InputTokens, result.Usage.InputTokens)
				require.Equal(t, tc.want.OutputTokens, result.Usage.OutputTokens)
				require.Equal(t, int64(tc.want.InputTokens), usage.Get("prompt_tokens").Int())
				require.Equal(t, int64(tc.want.OutputTokens), usage.Get("completion_tokens").Int())
			})
		}
	}
}

func TestChatRefusalSnapshotWithoutUsageFallbackDoesNotSwitchAccount(t *testing.T) {
	const sse = `data: {"type":"response.refusal.done","refusal":"Declined."}

data: {"type":"response.completed","response":{"status":"completed","output":[]}}

`
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
	_, err := svc.handleChatStreamingResponse(bufferedHostedItemsSSEResponse(sse), c, rawChatCompletionsTestAccount(),
		"custom", "custom", "custom", time.Now(), openAISilentRefusalMinRequestBodyBytes)
	require.NoError(t, err)
	require.Equal(t, "Declined.", bufferedParityStreamedText(rec.Body.String(), "/v1/chat/completions", "refusal"))
	require.NotContains(t, rec.Body.String(), `"usage":`)
}
