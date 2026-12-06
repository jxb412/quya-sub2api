package service

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// 2026-12-06: synchronous WS callers have not received the output events yet.
// Keep a bounded copy so a later encrypted-history error cannot discard an
// already completed image/tool result or received text while billing its usage.
// The existing nonstream assembler decides which real events are deliverable;
// this buffer never invents output_item.done or completes partial tool calls.
type openAIWSEncryptedSyncOutput struct {
	frames    strings.Builder
	limit     int64
	truncated bool
}

func (b *openAIWSEncryptedSyncOutput) add(eventType string, message []byte) {
	if b == nil || b.truncated {
		return
	}
	switch eventType {
	case "response.created", "response.output_item.added", "response.output_item.done",
		"response.output_text.delta", "response.output_text.done", "response.refusal.delta", "response.refusal.done",
		"response.content_part.added", "response.content_part.done":
	default:
		return
	}
	if bytes.ContainsAny(message, "\r\n") {
		var compact bytes.Buffer
		if json.Compact(&compact, message) != nil {
			return
		}
		message = compact.Bytes()
	}
	const prefix, suffix = "data: ", "\n\n"
	if b.limit <= 0 || int64(len(message)+len(prefix)+len(suffix)) > b.limit-int64(b.frames.Len()) {
		b.truncated = true
		return
	}
	_, _ = b.frames.WriteString(prefix)
	_, _ = b.frames.Write(message)
	_, _ = b.frames.WriteString(suffix)
}

func (b *openAIWSEncryptedSyncOutput) recover(terminal []byte, model string, usage *OpenAIUsage) ([]byte, bool) {
	if b == nil || b.frames.Len() == 0 {
		return nil, false
	}
	response, _, ok := recoverOpenAINonStreamingOutput(b.frames.String(), model)
	if !ok {
		return nil, false
	}
	// Keep failed-response metadata and merge by real identity: some relays
	// send only the last item (or reasoning) in the final output snapshot.
	// A bare error uses the assembler's incomplete JSON.
	if snapshot := gjson.GetBytes(terminal, "response"); snapshot.IsObject() {
		merged := mergeOpenAIWSEncryptedSyncOutput(gjson.GetBytes(response, "output").Array(), snapshot.Get("output").Array())
		patched, err := sjson.SetBytes([]byte(snapshot.Raw), "output", merged)
		if err != nil {
			return nil, false
		}
		response = patched
	}
	message := extractOpenAISSEErrorMessage(terminal)
	if message == "" {
		message = "Encrypted content could not be verified"
	}
	response, err := sjson.SetBytes(response, "error", map[string]any{"type": "invalid_request_error", "code": "invalid_encrypted_content", "message": message})
	if err != nil {
		return nil, false
	}
	// Preserve the full provider usage object, including fields unknown to the
	// local billing struct. Only fill it from observed counters when absent.
	var rawUsage gjson.Result
	for _, path := range []string{"response.usage", "usage", "error.usage"} {
		if candidate := gjson.GetBytes(terminal, path); candidate.IsObject() {
			rawUsage = candidate
			break
		}
	}
	if rawUsage.Exists() {
		response, err = sjson.SetRawBytes(response, "usage", []byte(rawUsage.Raw))
	} else if usage != nil && openAIUsageHasTokens(usage) {
		response, err = sjson.SetBytes(response, "usage", map[string]any{
			"input_tokens": usage.InputTokens, "output_tokens": usage.OutputTokens,
			"total_tokens":          usage.InputTokens + usage.OutputTokens,
			"input_tokens_details":  map[string]any{"cached_tokens": usage.CacheReadInputTokens, "image_tokens": usage.ImageInputTokens},
			"output_tokens_details": map[string]any{"image_tokens": usage.ImageOutputTokens},
		})
	}
	return response, err == nil
}

func mergeOpenAIWSEncryptedSyncOutput(received, terminal []gjson.Result) []json.RawMessage {
	merged := make([]json.RawMessage, len(received))
	byID := make(map[string]int, len(received))
	type toolIdentity struct{ kind, callID string }
	byCall := make(map[toolIdentity]int)
	byRaw := make(map[string]int, len(received))
	register := func(item gjson.Result, index int) {
		if id := item.Get("id").String(); id != "" {
			byID[id] = index
		}
		if callID := item.Get("call_id").String(); callID != "" {
			byCall[toolIdentity{item.Get("type").String(), callID}] = index
		}
		byRaw[item.Raw] = index
	}
	for i := range received {
		merged[i] = json.RawMessage(received[i].Raw)
		register(received[i], i)
	}
	for _, snapshot := range terminal {
		match, found := byID[snapshot.Get("id").String()]
		if !found {
			match, found = byCall[toolIdentity{snapshot.Get("type").String(), snapshot.Get("call_id").String()}]
		}
		if !found {
			match, found = byRaw[snapshot.Raw]
		}
		if !found {
			register(snapshot, len(merged))
			merged = append(merged, json.RawMessage(snapshot.Raw))
			continue
		}
		// Received tools have a real output_item.done event behind them. A
		// failed snapshot must never override that evidence, even if its
		// arguments parse. Only explicitly completed text which extends an
		// incomplete received message may supplement that message.
		if openAIWSEncryptedSnapshotExtendsMessage(gjson.ParseBytes(merged[match]), snapshot) {
			merged[match] = json.RawMessage(snapshot.Raw)
			register(snapshot, match)
		}
	}
	return merged
}

func openAIWSEncryptedSnapshotExtendsMessage(earlier, snapshot gjson.Result) bool {
	if earlier.Get("type").String() != "message" || earlier.Get("status").String() != "incomplete" ||
		snapshot.Get("type").String() != "message" || snapshot.Get("status").String() != "completed" {
		return false
	}
	previous, complete := earlier.Get("content").Array(), snapshot.Get("content").Array()
	if len(previous) == 0 || len(complete) < len(previous) {
		return false
	}
	for i, part := range previous {
		kind := part.Get("type").String()
		if complete[i].Get("type").String() != kind {
			return false
		}
		field := "text"
		if kind == "refusal" {
			field = "refusal"
		} else if kind != "output_text" {
			return false
		}
		if !strings.HasPrefix(complete[i].Get(field).String(), part.Get(field).String()) {
			return false
		}
	}
	return true
}
