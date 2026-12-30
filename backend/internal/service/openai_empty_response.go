package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

const OpenAIEmptyResponseReason GatewayFailureReason = "empty_response"
const openAIEmptyResponseMessage = "The upstream model returned no usable output. Please retry."

// Per upstream attempt. Keep evidence, never retain the generated text.
// Progress (including reasoning) can start TTFT without being a usable answer.
type openAIEmptyDetector struct {
	beforeFailure                       func(string) error
	wsClient                            bool
	ctx                                 context.Context
	c                                   *gin.Context
	policy                              OpenAIEmptyResponsePolicy
	accountID                           int64
	model, transport, responseID        string
	requestBody                         []byte
	product, unsafe, reported, observed bool
	tools                               int
}

func (s *OpenAIGatewayService) newOpenAIEmptyDetector(ctx context.Context, c *gin.Context, account *Account, resp *http.Response, model, mapped string, body ...[]byte) *openAIEmptyDetector {
	if account == nil || account.Platform != PlatformOpenAI || (!isGPTUsageModel(model) && !isGPTUsageModel(mapped)) ||
		c == nil || c.Request == nil || c.Request.URL == nil || !strings.HasSuffix(strings.TrimRight(c.Request.URL.Path, "/"), "/responses") {
		return nil
	}
	if IsOpenAINativeCompactionV2(c) || (len(body) > 0 && HasCompactionTriggerInInput(body[0])) {
		return nil
	}
	policy := s.settingService.GetOpenAIEmptyResponsePolicy(ctx)
	if !policy.Enabled {
		return nil
	}
	d := &openAIEmptyDetector{ctx: ctx, c: c, policy: policy, accountID: account.ID, model: model, transport: "http"}
	if len(body) > 0 {
		d.requestBody = body[0]
	}
	if resp == nil {
		d.transport = "websocket"
		d.unsafe = true
	} else {
		if resp.StatusCode != http.StatusOK {
			return nil
		}
		if a := openAIHTTPWSAttemptFromContext(ctx); a != nil && a.sent.Load() {
			d.transport = "ctx_pool"
			d.unsafe = true
		}
	}
	return d
}

func (d *openAIEmptyDetector) observe(data []byte, event string) {
	if d == nil || d.product {
		return
	}
	d.observed = true
	if bytes.Contains(data, []byte(`"usage"`)) {
		d.reported = d.reported || openAIEncryptedErrorHasReportedUsage(data)
	}
	if bytes.Contains(data, []byte(`"tool_usage"`)) {
		for _, path := range []string{"response.tool_usage", "tool_usage"} {
			if tools := gjson.GetBytes(data, path); tools.IsObject() {
				tools.ForEach(func(_, v gjson.Result) bool {
					if v.Get("num_requests").Int() > 0 || v.Get("total_tokens").Int() > 0 {
						d.unsafe = true
						d.tools++
					}
					return true
				})
			}
		}
	}
	switch event {
	case "response.created", "response.in_progress", "response.queued":
		d.unsafe = d.unsafe || openAIEncryptedErrorHasOutput(data)
		if d.responseID == "" {
			d.responseID = extractOpenAIResponseIDFromJSONBytes(data)
		}
	case "response.output_text.delta", "response.refusal.delta", "response.audio.delta", "response.output_audio.delta":
		d.product = strings.TrimSpace(gjson.GetBytes(data, "delta").String()) != ""
	case "response.output_text.done", "response.refusal.done":
		d.product = hasOpenAIAnswerText(gjson.ParseBytes(data))
	case "response.content_part.added", "response.content_part.done":
		d.item(gjson.GetBytes(data, "part"), event == "response.content_part.done")
	case "response.output_item.added", "response.output_item.done":
		d.item(gjson.GetBytes(data, "item"), event == "response.output_item.done")
	case "response.function_call_arguments.done", "response.custom_tool_call_input.done":
		d.unsafe = true
		d.product = gjson.GetBytes(data, "arguments").Exists() || gjson.GetBytes(data, "input").Exists()
	case "response.image_generation_call.partial_image":
		d.unsafe = true
		d.product = gjson.GetBytes(data, "partial_image_b64").Str != ""
	case "response.completed", "response.done", "json":
		if id := extractOpenAIResponseIDFromJSONBytes(data); id != "" {
			d.responseID = id
		}
		if out, ok := openAIResponsesCompletedOutput(data); ok {
			out.ForEach(func(_, item gjson.Result) bool { d.item(item, true); return !d.product })
		}
		if !d.product {
			d.product = hasOpenAIAnswerText(gjson.GetBytes(data, "response")) || hasOpenAIAnswerText(gjson.ParseBytes(data))
		}
	default:
		if strings.Contains(event, "_call.") || strings.Contains(event, "_call_") {
			d.unsafe = true
		}
	}
}

func hasOpenAIAnswerText(v gjson.Result) bool {
	for _, key := range []string{"text", "output_text", "refusal", "function_call.name", "tool_calls.0.function.name"} {
		if strings.TrimSpace(v.Get(key).Str) != "" {
			return true
		}
	}
	return false
}

func (d *openAIEmptyDetector) item(item gjson.Result, done bool) {
	if !item.IsObject() {
		return
	}
	typ := item.Get("type").Str
	switch typ {
	case "reasoning", "reasoning_text", "summary_text", "metadata", "codex.rate_limits":
		return
	case "message", "":
		d.product = hasOpenAIAnswerText(item)
		if content := item.Get("content"); content.IsArray() {
			if !d.product {
				content.ForEach(func(_, part gjson.Result) bool { d.item(part, done); return !d.product })
			}
		} else if strings.TrimSpace(content.Str) != "" {
			d.product = true
		}
	case "output_text", "text", "refusal":
		d.product = hasOpenAIAnswerText(item)
	default:
		d.tools++
		d.unsafe = true
		if item.Get("tool_calls.0.function.name").Str != "" || item.Get("function_call.name").Str != "" {
			d.product = true
			return
		}
		switch item.Get("status").Str {
		case "failed", "cancelled", "in_progress", "incomplete", "searching":
			return
		}
		switch typ {
		case "image_generation_call":
			d.product = item.Get("result").Str != ""
		case "web_search_call", "file_search_call":
			d.product = done && (item.Get("status").Str == "completed" || len(item.Get("results").Array()) > 0 || item.Get("action").IsObject())
		default:
			d.product = done || item.Get("status").Str == "completed"
		}
	}
}

type openAIEmptyResponseError struct{ free bool }

func (*openAIEmptyResponseError) Error() string { return openAIEmptyResponseMessage }

func markOpenAIEmptyResponse(result *OpenAIForwardResult, err error) {
	var empty *openAIEmptyResponseError
	if result != nil && errors.As(err, &empty) {
		result.EmptyResponse = true
		result.EmptyResponseFree = empty.free
	}
}

// check runs before any usage estimation or successful terminal is forwarded.
func (d *openAIEmptyDetector) check(terminal string, data []byte, usage *OpenAIUsage, started bool) error {
	if d == nil || d.product {
		return nil
	}
	switch terminal {
	case "eof":
		if !d.observed {
			return nil
		}
	case "[DONE]":
	case "json", "response.completed", "response.done":
		if openAIResponsesCompletedHasError(data) || !gjson.ValidBytes(data) {
			return nil
		}
		for _, path := range []string{"response.status", "status"} {
			if status := gjson.GetBytes(data, path).Str; status != "" && status != "completed" && status != "done" {
				return nil
			}
		}
		d.observe(data, terminal)
		if d.product {
			return nil
		}
	default:
		return nil
	}
	if usage == nil {
		usage = &OpenAIUsage{}
	}
	if d.ctx.Err() != nil || gptUsageClientCanceled(d.c) {
		return context.Canceled
	}
	charged := d.reported || openAIUsageHasTokens(usage)
	canRetry := d.policy.RetryEnabled && d.policy.MaxRetries > 0 && !charged && !started && !d.unsafe &&
		!IsResponseCommitted(d.c) && !openAIStreamClientOutputStarted(d.c, false) && GetOpsCyberPolicy(d.c) == nil &&
		openAIEncryptedRecoveryTransportAllowed(d.ctx) && gjson.GetBytes(d.requestBody, "previous_response_id").Str == "" &&
		!gjson.GetBytes(d.requestBody, "background").Bool() && !gjson.GetBytes(d.requestBody, "conversation").Exists()
	if d.policy.LogEnabled {
		logger.FromContext(d.ctx).Warn("openai.empty_response", zap.Int64("account_id", d.accountID), zap.String("model", d.model),
			zap.String("transport", d.transport), zap.String("terminal", terminal), zap.Int("text_chars", 0),
			zap.Int("tool_events", d.tools), zap.Int("input_tokens", usage.InputTokens), zap.Int("output_tokens", usage.OutputTokens),
			zap.Int("cache_read_tokens", usage.CacheReadInputTokens), zap.Bool("may_failover", canRetry), zap.Bool("waive_charge", d.policy.Free))
	}
	setOpsUpstreamError(d.c, http.StatusBadGateway, openAIEmptyResponseMessage, "")
	if canRetry {
		return &UpstreamFailoverError{Reason: OpenAIEmptyResponseReason, StatusCode: http.StatusBadGateway, ClientMessage: openAIEmptyResponseMessage,
			ResponseBody: openAIEmptyErrorBody(), EmptyResponseMaxRetries: d.policy.MaxRetries,
			SafeToFailoverAfterWrite: d.c.Writer.Written()}
	}
	if !d.wsClient {
		if d.beforeFailure != nil {
			if err := d.beforeFailure(terminal); err != nil {
				return errors.Join(&openAIEmptyResponseError{free: d.policy.Free}, err)
			}
		}
		WriteOpenAIEmptyResponse(d.c, d.responseID, d.model)
	}
	return &openAIEmptyResponseError{free: d.policy.Free}
}

func openAIEmptyErrorBody() []byte {
	body, _ := json.Marshal(gin.H{"error": gin.H{"type": "upstream_error", "code": OpenAIEmptyResponseReason, "message": openAIEmptyResponseMessage}})
	return body
}

// WriteOpenAIEmptyResponse emits exactly one failure, including after an SSE heartbeat.
func WriteOpenAIEmptyResponse(c *gin.Context, responseID, model string) {
	if c == nil || c.Writer == nil || IsResponseCommitted(c) || gptUsageClientCanceled(c) {
		return
	}
	MarkResponseCommitted(c)
	body := openAIEmptyErrorBody()
	if c.Writer.Written() {
		_, _ = c.Writer.WriteString(buildOpenAIResponseFailedSSE(responseID, model, 0, body, openAIEmptyResponseMessage))
		c.Writer.Flush()
		return
	}
	c.Writer.Header().Del("Content-Length")
	c.Writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	c.Data(http.StatusBadGateway, "application/json; charset=utf-8", body)
}
