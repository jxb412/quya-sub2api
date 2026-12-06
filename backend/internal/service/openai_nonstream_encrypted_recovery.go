package service

import (
	"context"
	"encoding/json"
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
	default:
		return nil, false
	}
	return []byte("event: " + eventType + "\ndata: " + string(body) + "\n\n"), true
}

// A failed response may contain a final output snapshot even without deltas.
// Feed it into Quya's existing partial-output recovery, retaining raw item data.
func openAIEncryptedFailureRecoveryFrames(body string, terminal []byte) string {
	var frames strings.Builder
	frames.WriteString(body)
	for index, item := range gjson.GetBytes(terminal, "response.output").Array() {
		if !item.IsObject() {
			continue
		}
		if itemType := item.Get("type").String(); (itemType == "function_call" || itemType == "custom_tool_call") && item.Get("status").String() != "completed" {
			// A failed snapshot is not evidence that a tool call completed.
			// Only real done events or explicit completed items are executable.
			continue
		}
		event, err := json.Marshal(gin.H{"type": "response.output_item.done", "output_index": index, "item": json.RawMessage(item.Raw)})
		if err == nil {
			frames.WriteString("\nevent: response.output_item.done\ndata: ")
			frames.Write(event)
			frames.WriteString("\n\n")
		}
	}
	return frames.String()
}

func openAIEncryptedErrorHasOutput(body []byte) bool {
	for _, path := range []string{"output", "response.output", "data.output", "data.response.output"} {
		if len(gjson.GetBytes(body, path).Array()) > 0 {
			return true
		}
	}
	return false
}

// Preserve only actual upstream counters on an HTTP rejection. Never estimate
// error-page usage or bind its response ID as a successful continuation.
func openAIEncryptedHTTPFailureResult(c *gin.Context, resp *http.Response, payload []byte, model, upstreamModel string, stream bool, started time.Time) *OpenAIForwardResult {
	usage, parsed := extractOpenAIUsageFromJSONBytes(payload)
	if !parsed || !openAIUsageHasTokens(&usage) {
		if errorUsage, ok := openAIUsageFromGJSON(gjson.GetBytes(payload, "error.usage")); ok {
			usage = errorUsage
		}
	}
	if !openAIUsageHasTokens(&usage) {
		return nil
	}
	result := &OpenAIForwardResult{
		RequestID: resp.Header.Get("x-request-id"), UpstreamHeaders: resp.Header,
		Usage: usage, Model: model, UpstreamModel: upstreamModel, Stream: stream,
		Duration: time.Since(started),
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
		if len(gjson.GetBytes(data, "response.output").Array()) > 0 ||
			(eventType != "error" && eventType != "response.failed" && openAIStreamDataStartsClientOutput(string(data), eventType)) {
			unsafe = true
		}
	})
	if unsafe {
		return nil
	}
	message := extractOpenAISSEErrorMessage(terminal)
	if retryBody, strategy, err := prepareOpenAIEncryptedContentRecovery(ctx, requestBody); err == nil && len(retryBody) > 0 {
		return &openAIStreamInvalidEncryptedContentError{message: message, retryBody: retryBody, strategy: strategy}
	}
	return nil
}
