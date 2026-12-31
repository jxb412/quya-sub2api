package service

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"go.uber.org/zap"
)

// Q30: per attempt, never per connection. An explicit numeric zero is still
// provider metering. Pricing and multipliers belong to RecordUsage, not here.
type gptUsageFallback struct {
	requestBody []byte
	model       string
	reported    bool
	prior       OpenAIUsage
	priorTotal  int
	acc         *apicompat.BufferedResponseAccumulator
	items       *responsesStreamOutputItems
	captured    int
}

func isGPTUsageModel(model string) bool {
	return isOpenAICodexGPTModel(lastOpenAIModelSegment(model))
}

func gptUsageClientCanceled(c *gin.Context) bool {
	return c != nil && c.Request != nil && c.Request.Context().Err() != nil
}

func hasGPTUsageNumbers(u gjson.Result) bool {
	if !u.IsObject() {
		return false
	}
	var found bool
	u.ForEach(func(key, value gjson.Result) bool {
		found = value.Type == gjson.Number && strings.HasSuffix(key.Str, "_tokens")
		if !found && strings.HasSuffix(key.Str, "_tokens_details") && value.IsObject() {
			value.ForEach(func(k, v gjson.Result) bool {
				found = v.Type == gjson.Number && strings.HasSuffix(k.Str, "_tokens")
				return !found
			})
		}
		return !found
	})
	return found
}

func gptReportedUsage(data []byte) gjson.Result {
	if bytes.Contains(data, []byte(`"usage"`)) {
		for _, path := range []string{"usage", "response.usage", "data.usage", "data.response.usage", "error.usage"} {
			if u := gjson.GetBytes(data, path); hasGPTUsageNumbers(u) {
				return u
			}
		}
	}
	return gjson.Result{}
}

func hasGPTUsage(data []byte) bool {
	return gptReportedUsage(data).Exists()
}

func newGPTUsageFallback(requestBody []byte, model string) *gptUsageFallback {
	if !isGPTUsageModel(model) {
		return nil
	}
	return &gptUsageFallback{requestBody: requestBody, model: model}
}

func newHTTPGPTUsageFallback(account *Account, status int, model string, requestBody ...[]byte) *gptUsageFallback {
	if status < 200 || status >= 300 || len(requestBody) == 0 || len(requestBody[0]) == 0 || (account != nil && account.IsGrok()) {
		return nil
	}
	return newGPTUsageFallback(requestBody[0], model)
}

func (f *gptUsageFallback) observeUsage(data []byte) {
	if f == nil {
		return
	}
	if report := gptReportedUsage(data); report.Exists() && gjson.ValidBytes(data) {
		value, _ := openAIUsageFromGJSON(report)
		f.reported = true
		f.priorTotal = max(f.priorTotal, int(report.Get("total_tokens").Int()))
		mergeOpenAIUsageNonZero(&f.prior, value)
		f.acc, f.items = nil, nil
	}
}

// Passthrough and WS do not always rebuild the terminal output. Keep bounded
// semantic state for delta-only responses, never the entire upstream stream.
// Ordinary Responses already reconstructs output; it only calls observeUsage.
func (f *gptUsageFallback) observe(data []byte) {
	if f != nil {
		f.observeEvent(data, gjson.GetBytes(data, "type").String())
	}
}

func (f *gptUsageFallback) observeEvent(data []byte, event string) {
	if f == nil {
		return
	}
	f.observeUsage(data)
	if f.reported {
		return
	}
	refusalSnapshot := event == "response.refusal.done" ||
		(event == "response.content_part.done" && gjson.GetBytes(data, "part.type").String() == "refusal")
	if !refusalSnapshot && !responsesStreamEventMayContributeToOutput(event) && event != "response.output_item.done" &&
		event != "response.refusal.delta" && event != "response.custom_tool_call_input.delta" {
		return
	}
	const maxCapture = 8 << 20
	f.captured += len(data)
	if f.captured > maxCapture {
		// Never charge for a truncated reconstruction. A complete terminal
		// output, if present, can still be used independently.
		f.acc, f.items = nil, nil
		return
	}
	if event == "response.output_item.done" {
		if f.items == nil {
			f.items = newResponsesStreamOutputItems()
		}
		f.items.Observe(data)
		return
	}
	var decoded apicompat.ResponsesStreamEvent
	if json.Unmarshal(data, &decoded) == nil {
		decoded.Type = event
		if f.acc == nil {
			f.acc = apicompat.NewBufferedResponseAccumulator()
		}
		f.acc.ProcessEvent(&decoded)
	}
}

func (f *gptUsageFallback) needsEstimate(data []byte) bool {
	return f != nil && !f.reported && !hasGPTUsage(data)
}

func (f *gptUsageFallback) complete(data []byte, usage *OpenAIUsage) []byte {
	return f.completeEvent(data, "", usage)
}

// Aggregation already reconstructed the output. Reuse its parsed usage and
// consult earlier frames only when the final response lacks a numeric report.
func ensureBufferedResponsesUsage(c *gin.Context, account *Account, status int, response []byte, sseBody, terminalType, model string, usage *OpenAIUsage, requestBody ...[]byte) ([]byte, error) {
	meter := newHTTPGPTUsageFallback(account, status, model, requestBody...)
	if meter == nil {
		return ensureOpenAISyncUpstreamUsage(c, account, response, sseBody, model, usage, requestBody...)
	}
	if (terminalType != "response.completed" && terminalType != "response.done") || hasGPTUsage(response) || gptUsageClientCanceled(c) {
		return response, nil
	}
	if strings.Contains(sseBody, `"usage"`) {
		forEachOpenAISSEFrame(sseBody, func(_ string, data []byte) {
			meter.observeUsage(data)
		})
	}
	return meter.completeEvent(response, terminalType, usage), nil
}

func (f *gptUsageFallback) completeEvent(data []byte, eventType string, usage *OpenAIUsage) []byte {
	if f == nil || hasGPTUsage(data) || !gjson.ValidBytes(data) {
		return data
	}
	kind := effectiveOpenAISSEEventType(data, eventType)
	if kind != "" && kind != "response.completed" && kind != "response.done" {
		return data
	}
	path := "usage"
	response := gjson.ParseBytes(data)
	if nested := response.Get("response"); nested.IsObject() {
		response = nested
		path = "response.usage"
	}
	if status := response.Get("status").String(); (status != "" && status != "completed") || openAIResponsesCompletedHasError(data) {
		return data
	}
	value := f.prior
	if !f.reported {
		if len(f.requestBody) == 0 {
			return data
		}
		output := response.Get("output")
		if !output.IsArray() || len(output.Array()) == 0 {
			raw, ok := f.items.BuildOutput()
			if !ok && f.acc != nil && f.acc.HasContent() {
				raw, ok = buildResponsesOutputJSON(f.acc, nil)
			}
			if !ok {
				return data
			}
			output = gjson.ParseBytes(raw)
		}
		if !openAIResponsesOutputHasVisibleProduct(output) {
			return data
		}
		estimated, err := estimateOpenAINonStreamingRecoveredUsage(gptUsageTextRequest(f.requestBody), []byte(output.Raw), f.model)
		if err != nil || estimated.OutputTokens == 0 {
			return data
		}
		value = estimated
	}
	mergeHostedImageGenToolUsage(response.Get("tool_usage.image_gen"), &value)
	fields := gptResponsesUsageFields(value)
	if f.priorTotal > 0 && value.InputTokens+value.OutputTokens == 0 {
		fields["total_tokens"] = f.priorTotal
	}
	patched, err := sjson.SetBytes(data, path, fields)
	if err != nil {
		return data
	}
	if usage != nil {
		*usage = value
	}
	if !f.reported {
		logGPTUsageEstimate(f.model, &value)
	}
	return patched
}

func gptResponsesUsageFields(value OpenAIUsage) map[string]any {
	details := map[string]any{"cached_tokens": value.CacheReadInputTokens}
	if value.ImageInputTokens > 0 {
		details["image_tokens"] = value.ImageInputTokens
	}
	if value.CacheCreationInputTokens > 0 {
		details["cache_write_tokens"] = value.CacheCreationInputTokens
		details["cache_write_tokens_details"] = map[string]int{"ttl_30m_tokens": value.CacheCreation30mInputTokens, "ttl_12h_tokens": value.CacheCreation12hInputTokens}
	}
	fields := map[string]any{"input_tokens": value.InputTokens, "output_tokens": value.OutputTokens,
		"total_tokens": value.InputTokens + value.OutputTokens, "input_tokens_details": details}
	if value.ImageOutputTokens > 0 {
		fields["output_tokens_details"] = map[string]int{"image_tokens": value.ImageOutputTokens}
	}
	return fields
}

func logGPTUsageEstimate(model string, usage *OpenAIUsage) {
	logger.L().Info("openai.gpt_usage_fallback", zap.String("usage_source", "local_estimate"),
		zap.String("model", strings.TrimSpace(model)), zap.Int("input_tokens", usage.InputTokens), zap.Int("output_tokens", usage.OutputTokens))
}
