package service

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// Resolve usage before translating Responses into Chat/Messages. Both the
// downstream encoder and the billing result then consume the same numbers.
func patchGPTCompatUsage(c *gin.Context, disconnected bool, data []byte, usage *OpenAIUsage, fallback []*gptUsageFallback) []byte {
	if len(fallback) == 0 || fallback[0] == nil {
		return data
	}
	event := gjson.GetBytes(data, "type").String()
	switch event {
	case "response.completed", "response.done":
		if !fallback[0].reported && (disconnected || gptUsageClientCanceled(c)) {
			return data
		}
		return fallback[0].complete(data, usage)
	default:
		if disconnected {
			fallback[0].observeUsage(data)
		} else {
			fallback[0].observeEvent(data, event)
		}
		return data
	}
}

// Raw Chat streams can deliver real usage after the final finish_reason.
// Accumulate deltas without delaying forwarding, and wait for [DONE] or a
// clean EOF before deciding whether a usage-only chunk is necessary.
type gptRawChatUsageFallback struct {
	request   []byte
	model     string
	remaining int64
	id        string
	created   int64
	choices   syncChatChoices
}

func newGPTRawChatUsageFallback(resp *http.Response, account *Account, model string, limit int64, requests ...[]byte) *gptRawChatUsageFallback {
	if resp == nil || newHTTPGPTUsageFallback(account, resp.StatusCode, model, requests...) == nil {
		return nil
	}
	return &gptRawChatUsageFallback{request: requests[0], model: model, remaining: min(limit, 8<<20)}
}

func gptChatCanEstimate(root gjson.Result) bool {
	if !root.IsObject() || root.Get("error").Type != gjson.Null || hasGPTUsageNumbers(root.Get("usage")) {
		return false
	}
	switch root.Get("type").String() {
	case "error", "response.failed", "response.incomplete", "response.cancelled", "response.canceled":
		return false
	}
	switch root.Get("status").String() {
	case "", "completed":
		return true
	default:
		return false
	}
}

func (f *gptRawChatUsageFallback) observe(payload string) bool {
	if !gjson.Valid(payload) {
		return false
	}
	root := gjson.Parse(payload)
	if !gptChatCanEstimate(root) {
		return false
	}
	if f.id == "" {
		f.id = strings.Clone(root.Get("id").String())
	}
	if f.created == 0 {
		f.created = root.Get("created").Int()
	}
	if f.choices == nil {
		f.choices = syncChatChoices{}
	}
	choices := root.Get("choices")
	f.remaining -= int64(len(choices.Raw))
	if f.remaining < 0 {
		return false
	}
	for _, choice := range choices.Array() {
		if err := f.choices.add(choice); err != nil {
			return false
		}
	}
	return true
}

func (f *gptRawChatUsageFallback) estimate(body []byte) (*apicompat.ChatUsage, OpenAIUsage) {
	visible := false
	for _, choice := range gjson.GetBytes(body, "choices").Array() {
		switch choice.Get("finish_reason").String() {
		case "stop", "tool_calls", "function_call":
		default:
			return nil, OpenAIUsage{}
		}
		message := choice.Get("message")
		if text := message.Get("content"); text.Type == gjson.String && strings.TrimSpace(text.Str) != "" {
			visible = true
		}
		if strings.TrimSpace(message.Get("refusal").String()) != "" {
			visible = true
		}
		if fn := message.Get("function_call"); fn.IsObject() {
			if !validGPTChatFunction(fn) {
				return nil, OpenAIUsage{}
			}
			visible = true
		}
		for _, tool := range message.Get("tool_calls").Array() {
			if !validGPTChatFunction(tool.Get("function")) {
				return nil, OpenAIUsage{}
			}
			visible = true
		}
	}
	if !visible {
		return nil, OpenAIUsage{}
	}
	u, err := estimateSyncUpstreamChatUsage(f.request, body, f.model)
	if err != nil || u.OutputTokens == 0 {
		return nil, OpenAIUsage{}
	}
	return &apicompat.ChatUsage{
		PromptTokens: u.InputTokens, CompletionTokens: u.OutputTokens, TotalTokens: u.InputTokens + u.OutputTokens,
	}, u
}

func validGPTChatFunction(fn gjson.Result) bool {
	return syncChatCompleteFunction(apicompat.ChatFunctionCall{Name: fn.Get("name").String(), Arguments: fn.Get("arguments").String()})
}

func (f *gptRawChatUsageFallback) chunk(clientModel string, usage *OpenAIUsage) []byte {
	if len(f.choices) == 0 {
		return nil
	}
	choices, incomplete := f.choices.finish()
	if incomplete {
		return nil
	}
	body, err := json.Marshal(map[string]any{"choices": choices})
	if err != nil {
		return nil
	}
	estimated, u := f.estimate(body)
	if estimated == nil {
		return nil
	}
	data, err := json.Marshal(apicompat.ChatCompletionsChunk{
		ID: f.id, Object: "chat.completion.chunk", Created: f.created, Model: clientModel,
		Choices: []apicompat.ChatChunkChoice{}, Usage: estimated,
	})
	if err != nil {
		return nil
	}
	*usage = u
	logGPTUsageEstimate(f.model, usage)
	return data
}

func (f *gptRawChatUsageFallback) patchJSON(body []byte, usage *OpenAIUsage) []byte {
	if f == nil || *usage != (OpenAIUsage{}) || hasGPTUsage(body) || !gjson.ValidBytes(body) ||
		!gptChatCanEstimate(gjson.ParseBytes(body)) || !gjson.GetBytes(body, "choices").IsArray() {
		return body
	}
	estimated, u := f.estimate(body)
	if estimated == nil {
		return body
	}
	patched, err := sjson.SetBytes(body, "usage", estimated)
	if err != nil {
		return body
	}
	*usage = u
	logGPTUsageEstimate(f.model, usage)
	return patched
}
