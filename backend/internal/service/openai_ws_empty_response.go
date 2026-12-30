package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// A response.create that reached the upstream is not safe to replay, even
// when the upstream transport for this client WebSocket is an HTTP bridge.
func (s *OpenAIGatewayService) newOpenAIWSClientEmptyDetector(ctx context.Context, c *gin.Context, account *Account, payload []byte, originalModel, mappedModel string) *openAIEmptyDetector {
	if !openAIWSPayloadBoolFromRaw(payload, "generate", true) {
		return nil // Intentionally empty prewarm.
	}
	d := s.newOpenAIEmptyDetector(ctx, c, account, nil, originalModel, mappedModel, payload)
	if d != nil {
		d.wsClient = true
		d.requestBody = nil // The body is only needed for admission, never replay.
	}
	return d
}

// Run before usage estimation. Cancellation and actual upstream errors retain
// their own handling, and must not become synthetic empty-response failures.
func (d *openAIEmptyDetector) checkWSFrame(event string, data []byte, usage *OpenAIUsage) *openAIEmptyResponseError {
	if d == nil || d.product {
		return nil
	}
	switch event {
	case "response.completed", "response.done", "eof", "[DONE]":
		if usage == nil {
			usage = &OpenAIUsage{}
			parseOpenAIWSResponseUsageFromCompletedEvent(data, usage)
		}
		empty, _ := d.check(event, data, usage, true).(*openAIEmptyResponseError)
		return empty
	default:
		d.observe(data, event)
		return nil
	}
}

func openAIWSEmptyFailedEvent(source []byte, id, model string, createdAt int64) []byte {
	if id == "" {
		id = gjson.GetBytes(source, "response_id").String()
	}
	if strings.TrimSpace(id) == "" {
		// The passthrough relay only settles response terminals with an ID.
		id = "resp_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	}
	if createdAt <= 0 {
		createdAt = gjson.GetBytes(source, "response.created_at").Int()
	}
	frame := buildOpenAIWSHTTPBridgeFailedEvent(id, model, createdAt, openAIEmptyErrorBody(), openAIEmptyResponseMessage)
	// Passthrough accounting observes the rewritten frame. Preserve actual
	// upstream usage verbatim, including token details, but never invent usage.
	for _, path := range []string{"sequence_number", "response.usage", "response.service_tier", "response.tool_usage.image_gen", "usage", "service_tier", "tool_usage.image_gen"} {
		if v := gjson.GetBytes(source, path); v.Exists() {
			if updated, err := sjson.SetRawBytes(frame, path, []byte(v.Raw)); err == nil {
				frame = updated
			}
		}
	}
	return frame
}

func writeOpenAIWSEmptyFailure(c *gin.Context, result *OpenAIForwardResult, empty *openAIEmptyResponseError, source []byte, createdAt int64, pending [][]byte, write func([]byte) error) (*OpenAIForwardResult, error) {
	result.UpstreamTerminalEvent = "response.failed"
	markOpenAIEmptyResponse(result, empty)
	failure := openAIWSEmptyFailedEvent(source, result.RequestID, result.Model, createdAt)
	for _, message := range append(pending, failure) {
		if err := write(message); err != nil {
			return result, wrapOpenAIWSIngressTurnError("write_client", fmt.Errorf("write websocket empty response failure: %w", err), true)
		}
	}
	markOpenAIWSClientVisibleFailure(c, "response.failed", failure)
	return result, empty
}

func openAIWSEmptyTerminalDelivered(err error) bool {
	_, ok := err.(*openAIEmptyResponseError)
	return ok
}
