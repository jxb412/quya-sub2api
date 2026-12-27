package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// 2026-12-06: synchronous callers can receive the same encrypted-history
// rejection as HTTP 400, in either a JSON failure envelope or buffered SSE.
// Keep their recovery inside Forward's shared one-retry budget; passthrough
// callers classify the failure but never rewrite or replay their request.
type openAINonStreamEncryptedOptions struct {
	allowRecovery bool
	passthrough   bool
}

func openAINonStreamEncryptedFailureSSE(body []byte) ([]byte, bool) {
	if !gjson.ValidBytes(body) || !openAIStreamInvalidEncryptedContentEvent(body) {
		return nil, false
	}
	eventType := gjson.GetBytes(body, "type").String()
	switch {
	case eventType == "response.failed", eventType == "error":
	case gjson.GetBytes(body, "status").String() == "failed" && gjson.GetBytes(body, "error").IsObject():
		body = append(append([]byte(`{"type":"response.failed","response":`), body...), '}')
		eventType = "response.failed"
	case eventType == "" && gjson.GetBytes(body, "error").IsObject() && !gjson.GetBytes(body, "status").Exists():
		// 2026-12-06 review: compatible relays sometimes keep HTTP 200 while
		// returning a plain error envelope. Its explicit encrypted error still
		// belongs to the request; do not record it as a successful JSON turn.
		eventType = "error"
	default:
		return nil, false
	}
	return []byte("event: " + eventType + "\ndata: " + string(body) + "\n\n"), true
}

// A failed response may contain a final output snapshot even without deltas.
// Feed it into Quya's existing partial-output recovery, retaining raw item data.
func openAIEncryptedFailureRecoveryFrames(body string, terminal []byte) string {
	var frames strings.Builder
	sawSnapshot := false
	seenMessageIDs := make(map[string]bool)
	seenMessageIndexes := make(map[int64]bool)
	markMessage := func(id string, index gjson.Result) {
		if id != "" {
			seenMessageIDs[id] = true
		}
		if index.Type == gjson.Number && index.Int() >= 0 && index.Float() == float64(index.Int()) {
			seenMessageIndexes[index.Int()] = true
		}
	}
	appendSnapshot := func(payload []byte, eventType string) {
		items := openAIEncryptedErrorOutput(payload).Array()
		sawSnapshot = sawSnapshot || len(items) > 0
		for index, item := range items {
			if !item.IsObject() {
				continue
			}
			if itemType := item.Get("type").String(); (itemType == "function_call" || itemType == "custom_tool_call") && item.Get("status").String() != "completed" {
				// A failed snapshot is not evidence that a tool call completed.
				// Only real done events or explicit completed items are executable.
				continue
			}
			if item.Get("type").String() == "message" {
				id := item.Get("id").String()
				if item.Get("status").String() != "completed" && (seenMessageIndexes[int64(index)] || (id != "" && seenMessageIDs[id])) {
					// A later unfinished snapshot may repeat an initial prefix or
					// include deltas already seen. It cannot replace actual output
					// or redefine the prefix and cause those deltas to be duplicated.
					continue
				}
				seenMessageIndexes[int64(index)] = true
				if id != "" {
					seenMessageIDs[id] = true
				}
			}
			snapshotEvent := "response.output_item.done"
			if item.Get("status").String() != "completed" && (item.Get("type").String() == "message" || (eventType != "error" && eventType != "response.failed")) {
				// A progressive text snapshot is an initial prefix, not a final
				// item that may override subsequent deltas or a real done event.
				snapshotEvent = "response.output_item.added"
			}
			event, err := json.Marshal(gin.H{"type": snapshotEvent, "output_index": index, "item": json.RawMessage(item.Raw)})
			if err == nil {
				_, _ = frames.WriteString("\nevent: " + snapshotEvent + "\ndata: ")
				_, _ = frames.Write(event)
				_, _ = frames.WriteString("\n\n")
			}
		}
	}
	// Compatible relays may report usable snapshots before a later bare error.
	// Preserve those observations as well as the failed terminal, in their
	// original order; reconstruction still marks the overall turn incomplete.
	forEachOpenAISSEFrame(body, func(eventType string, payload []byte) {
		// This stream is internal to the JSON recovery parser. Preserve data
		// and event ordering, including multiline JSON, while inserting a
		// snapshot immediately after its source instead of after later output.
		_, _ = frames.WriteString("event: " + eventType + "\n")
		for _, line := range strings.Split(string(payload), "\n") {
			_, _ = frames.WriteString("data: " + line + "\n")
		}
		_, _ = frames.WriteString("\n")
		switch eventType {
		case "response.output_item.added", "response.output_item.done":
			if item := gjson.GetBytes(payload, "item"); item.Get("type").String() == "message" {
				markMessage(item.Get("id").String(), gjson.GetBytes(payload, "output_index"))
			}
		case "response.output_text.delta", "response.output_text.done", "response.refusal.delta", "response.refusal.done", "response.content_part.added", "response.content_part.done":
			markMessage(gjson.GetBytes(payload, "item_id").String(), gjson.GetBytes(payload, "output_index"))
		}
		appendSnapshot(payload, eventType)
	})
	if !sawSnapshot {
		appendSnapshot(terminal, gjson.GetBytes(terminal, "type").String())
	}
	return frames.String()
}

func openAIEncryptedErrorHasOutput(body []byte) bool {
	return openAIEncryptedErrorOutput(body).Exists()
}

func openAIEncryptedErrorOutput(body []byte) gjson.Result {
	for _, path := range []string{"output", "response.output", "data.output", "data.response.output"} {
		if value := gjson.GetBytes(body, path); len(value.Array()) > 0 {
			return value
		}
	}
	return gjson.Result{}
}

// A rate-limit response can arrive after the provider has already produced
// output or counted tokens. Retry and fallback policies apply only before
// that boundary, including when a compatibility relay returns another status.
func openAIMeteredRateLimitResult(ctx context.Context, c *gin.Context, resp *http.Response, account *Account, payload []byte, model, upstreamModel string, stream bool, started time.Time) (*OpenAIForwardResult, bool) {
	policyAccount := openAIStreamPolicyAccount(c, openAIRejectionPolicyAccount(ctx, account))
	if resp == nil || !eligibleForOpenAIConcurrencyPolicy(policyAccount) {
		return nil, false
	}
	ordinaryLimit := openAIConcurrencyPolicyStatus(policyAccount, resp.StatusCode, payload) == http.StatusTooManyRequests
	rejectedTool := openAIOAuthRetryRejection(policyAccount, resp.StatusCode, payload) && openAIRetryHasToolOutput(payload)
	if !ordinaryLimit && !rejectedTool {
		return nil, false
	}
	if !openAIRateLimitHasOutputOrUsage(payload) {
		return nil, false
	}
	if c != nil {
		setOpsUpstreamError(c, resp.StatusCode, "upstream rate limit after output or usage", "")
		appendOpsUpstreamError(c, OpsUpstreamErrorEvent{Platform: account.Platform, AccountID: account.ID,
			UpstreamStatusCode: resp.StatusCode, UpstreamRequestID: resp.Header.Get("x-request-id"),
			Kind: "rate_limit_after_generation", Message: "upstream reported output or usage before rate limiting"})
	}
	return openAIEncryptedHTTPFailureResult(c, resp, payload, model, upstreamModel, stream, started), true
}

func openAIRateLimitHasOutputOrUsage(payload []byte) bool {
	emitted := openAIEncryptedErrorHasOutput(payload)
	if !emitted {
		for _, path := range []string{"choices", "data.choices", "response.choices"} {
			for _, choice := range gjson.GetBytes(payload, path).Array() {
				for _, key := range []string{"text", "message.content", "message.tool_calls", "delta.content", "delta.tool_calls"} {
					field := choice.Get(key)
					if (field.Type == gjson.String && field.Str != "") || (field.IsArray() && len(field.Array()) > 0) {
						emitted = true
						break
					}
				}
			}
		}
	}
	return emitted || openAIEncryptedErrorHasReportedUsage(payload)
}

func finishOpenAIMeteredRateLimit(c *gin.Context, result *OpenAIForwardResult, billingModel string, write func(*gin.Context, int, string, string)) (*OpenAIForwardResult, error) {
	const message = "The upstream rate-limited this request after generation began; the gateway did not retry it"
	if result != nil {
		result.BillingModel = billingModel
	}
	if c != nil && c.Writer != nil {
		MarkResponseCommitted(c)
		write(c, http.StatusTooManyRequests, "rate_limit_error", message)
	}
	return result, errors.New("upstream rate-limited request after generation began")
}

// Preserve only actual upstream counters on an HTTP rejection. Never estimate
// error-page usage or bind its response ID as a successful continuation.
func openAIEncryptedHTTPFailureResult(c *gin.Context, resp *http.Response, payload []byte, model, upstreamModel string, stream bool, started time.Time) *OpenAIForwardResult {
	usage, _ := extractOpenAIUsageFromJSONBytes(payload)
	if !openAIUsageHasTokens(&usage) {
		// A relay may include an empty outer usage and the real counters in
		// its nested error. Select one report; never add duplicate snapshots.
		for _, path := range []string{"response.usage", "error.usage", "data.usage", "data.response.usage"} {
			if nested, ok := openAIUsageFromGJSON(gjson.GetBytes(payload, path)); ok && openAIUsageHasTokens(&nested) {
				usage = nested
				break
			}
		}
	}
	images := newOpenAIImageOutputCounter()
	images.AddJSONResponse(payload)
	if wrapped := gjson.GetBytes(payload, "data"); wrapped.IsObject() {
		images.AddJSONResponse([]byte(wrapped.Raw))
	}
	if !openAIUsageHasTokens(&usage) && images.Count() == 0 {
		return nil
	}
	result := &OpenAIForwardResult{
		RequestID: resp.Header.Get("x-request-id"), UpstreamHeaders: resp.Header,
		Usage: usage, Model: model, UpstreamModel: upstreamModel, Stream: stream,
		Duration:   time.Since(started),
		ImageCount: images.Count(), ImageOutputSizes: images.Sizes(),
	}
	stampOpenAIResponsesUpstreamEndpoint(c, result)
	return result
}

func prepareOpenAINonStreamEncryptedRetry(ctx context.Context, c *gin.Context, body string, terminal []byte, requestBody []byte, allowed bool) error {
	if !allowed || !openAIEncryptedRecoveryTransportAllowed(ctx) ||
		(c != nil && c.Request != nil && c.Request.Context().Err() != nil) ||
		(c != nil && c.Writer != nil && c.Writer.Size() > 0) {
		return nil
	}
	unsafe := false
	forEachOpenAISSEFrame(body, func(eventType string, data []byte) {
		if openAIEncryptedErrorHasReportedUsage(data) {
			unsafe = true
		}
		// Neither error nor response.failed is model output. Inspect the
		// response snapshot separately; any produced item prohibits replay.
		if openAIEncryptedErrorHasOutput(data) ||
			(eventType != "error" && eventType != "response.failed" && openAIStreamDataStartsClientOutput(string(data), eventType)) {
			unsafe = true
		}
	})
	if unsafe {
		return nil
	}
	message := extractOpenAISSEErrorMessage(terminal)
	if retryBody, strategy, err := prepareOpenAIEncryptedContentRecovery(ctx, requestBody, message); err == nil && len(retryBody) > 0 {
		return &openAIStreamInvalidEncryptedContentError{message: message, retryBody: retryBody, strategy: strategy}
	}
	return nil
}
