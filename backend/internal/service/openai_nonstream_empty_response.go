package service

import (
	"strings"

	"github.com/tidwall/gjson"
)

// A JSON body has no SSE event name to establish success. Only a completed
// Responses document can be empty; other compatible payloads, pending jobs,
// explicit errors and malformed input retain their existing handling.
func (d *openAIEmptyDetector) checkCompletedJSON(body []byte, usage *OpenAIUsage) error {
	if d == nil || gjson.GetBytes(d.requestBody, "background").Bool() {
		return nil
	}
	doc := gjson.ParseBytes(body)
	if nested := doc.Get("response"); nested.IsObject() {
		doc = nested
	}
	if obj := doc.Get("object"); obj.Exists() && obj.Str != "response" {
		return nil
	}
	switch doc.Get("status").Str {
	case "completed", "done":
		return d.check("json", body, usage, false)
	default:
		return nil
	}
}

// Run after output reconstruction, before estimating any missing usage.
// An unframed or damaged response must not be mistaken for metadata-only EOF.
func (d *openAIEmptyDetector) checkBufferedResponse(terminal string, response []byte, body string, usage *OpenAIUsage) error {
	if d == nil {
		return nil
	}
	switch terminal {
	case "response.completed", "response.done":
		if openAIResponsesOutputHasVisibleProduct(gjson.GetBytes(response, "output")) {
			return d.check(terminal, response, usage, false)
		}
	case "":
		terminal = "eof"
		for line := range strings.SplitSeq(body, "\n") {
			if isOpenAICompatDoneSentinelLine(strings.TrimSuffix(line, "\r")) {
				terminal = "[DONE]"
				break
			}
		}
	default:
		return nil
	}
	// An earlier frame can establish that an operation already ran, even
	// when the terminal response omits it. Never replay a partial tool call.
	eligible := true
	forEachOpenAISSEFrame(body, func(event string, data []byte) {
		if !eligible {
			return
		}
		if !gjson.ValidBytes(data) || openAIResponsesCompletedHasError(data) {
			eligible = false
			return
		}
		if response == nil && ((!openAIStreamEventIsMetadata(event) && event != "metadata") || openAIEncryptedErrorHasOutput(data)) {
			eligible = false
			return
		}
		if event != "response.completed" && event != "response.done" {
			d.observe(data, event)
		}
	})
	if !eligible {
		return nil
	}
	return d.check(terminal, response, usage, false)
}
