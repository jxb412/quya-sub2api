package service

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

const (
	openAIAgentTextEnvelopePrefix   = "c2a-msg-v1:"
	openAIAgentTextEnvelopeMaxBytes = 1 << 20
	openAIAgentTextEnvelopeMaxParts = 64
	openAIAgentTextEnvelopeMaxTotal = 4 << 20
)

// 2026-12-06: confirmed text envelopes use this exact prefix followed
// by canonical standard-base64 UTF-8 text, despite their encrypted_content tag.
// This helper is ONLY for a bounded retry after an authoritative encrypted-
// content rejection, before output or billable usage. It is not a decryptor or
// a first-attempt sanitizer: unknown/opaque formats are preserved. The caller
// owns those retry conditions. Only message content and tool-output text parts
// are eligible; decoded text stays under its original role/call/agent identity.
// Sibling plaintext is not proof that an opaque fragment is redundant.
func normalizeOpenAIAgentTextEnvelopes(payload []byte) ([]byte, int, error) {
	if !json.Valid(payload) {
		return payload, 0, nil
	}
	root := gjson.Parse(openAIWSPayloadStringView(payload))
	input, ok := openAIAgentTextEnvelopeUniqueMember(root, "input")
	if !ok || (!input.IsArray() && !input.IsObject()) {
		return payload, 0, nil
	}
	type replacement struct {
		start, end int
		original   string
		body       []byte
	}
	var replacements []replacement
	seen := 0
	totalBytes := 0
	overLimit := false
	var patchErr error
	visitItem := func(item gjson.Result) bool {
		content, textType, supported := openAIEncryptedTextCarrier(item)
		if !supported {
			return true
		}
		content.ForEach(func(_, part gjson.Result) bool {
			envelope, partType, explicitText, recognized := openAIRecoverableTextEnvelopePart(part)
			if !recognized {
				return true
			}
			seen++
			encoded := strings.TrimPrefix(envelope, openAIAgentTextEnvelopePrefix)
			if seen > openAIAgentTextEnvelopeMaxParts || len(encoded) > base64.StdEncoding.EncodedLen(openAIAgentTextEnvelopeMaxBytes) {
				overLimit = true
				return false
			}
			text, err := base64.StdEncoding.Strict().DecodeString(encoded)
			if err != nil || base64.StdEncoding.EncodeToString(text) != encoded || !openAIAgentEnvelopePlaintext(text) {
				return true
			}
			if len(text) > openAIAgentTextEnvelopeMaxBytes {
				overLimit = true
				return false
			}
			// A co-located text field is used only after exact equality proves
			// it is the same representation. Never discard mismatched plaintext.
			if explicitText.Exists() && (explicitText.Type != gjson.String || explicitText.Str != string(text)) {
				return true
			}
			totalBytes += len(text)
			if totalBytes > openAIAgentTextEnvelopeMaxTotal {
				overLimit = true
				return false
			}
			replacementType := textType
			if partType != "encrypted_content" {
				// Existing legal text parts keep their type and exact text.
				replacementType = partType
			}
			restored := struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				Annotations *[]any `json:"annotations,omitempty"`
			}{Type: replacementType, Text: string(text)}
			if replacementType == "output_text" {
				empty := []any{}
				restored.Annotations = &empty
			}
			body, err := json.Marshal(restored)
			if err != nil {
				patchErr = errors.New("serialize agent text envelope replacement")
				return false
			}
			replacements = append(replacements, replacement{
				start: part.Index, end: part.Index + len(part.Raw), original: part.Raw, body: body,
			})
			return true
		})
		return !overLimit && patchErr == nil
	}
	if input.IsArray() {
		input.ForEach(func(_, item gjson.Result) bool { return visitItem(item) })
	} else {
		visitItem(input)
	}
	if patchErr != nil {
		return payload, 0, patchErr
	}
	if overLimit || len(replacements) == 0 {
		return payload, 0, nil
	}
	// gjson indexes point into the unchanged original request. Validate every
	// span before patching, then copy once. All bytes outside the recognized
	// parts (including outer author/recipient/id and unknown content) survive.
	last := 0
	newSize := len(payload)
	for _, change := range replacements {
		if change.start < last || change.end > len(payload) || change.start >= change.end ||
			!bytes.Equal(payload[change.start:change.end], []byte(change.original)) {
			return payload, 0, errors.New("invalid agent text envelope replacement span")
		}
		newSize += len(change.body) - (change.end - change.start)
		last = change.end
	}
	out := make([]byte, 0, newSize)
	last = 0
	for _, change := range replacements {
		out = append(out, payload[last:change.start]...)
		out = append(out, change.body...)
		last = change.end
	}
	out = append(out, payload[last:]...)
	return out, len(replacements), nil
}

func openAIAgentTextEnvelopeUniqueMember(object gjson.Result, name string) (gjson.Result, bool) {
	if !object.IsObject() {
		return gjson.Result{}, false
	}
	var found gjson.Result
	count := 0
	object.ForEach(func(key, value gjson.Result) bool {
		if key.Str == name {
			found = value
			count++
		}
		return count < 2
	})
	return found, count == 1
}

// Only these Responses item/field pairs carry text in the supported protocol.
// Unknown roles, missing call IDs, alternate fields and duplicate members stay
// unchanged rather than being recast as a user message.
func openAIEncryptedTextCarrier(item gjson.Result) (gjson.Result, string, bool) {
	if !openAIEncryptedTextUniqueObject(item) {
		return gjson.Result{}, "", false
	}
	itemType := item.Get("type")
	field, textType := "content", "input_text"
	switch itemType.Str {
	case "agent_message":
	case "message":
		role := item.Get("role")
		switch role.Str {
		case "user", "system", "developer":
		case "assistant":
			textType = "output_text"
		default:
			return gjson.Result{}, "", false
		}
	case "function_call_output", "custom_tool_call_output":
		callID := item.Get("call_id")
		if callID.Type != gjson.String || strings.TrimSpace(callID.Str) == "" {
			return gjson.Result{}, "", false
		}
		field = "output"
	default:
		return gjson.Result{}, "", false
	}
	content := item.Get(field)
	return content, textType, content.IsArray()
}

func openAIEncryptedTextUniqueObject(object gjson.Result) bool {
	if !object.IsObject() {
		return false
	}
	seen := make(map[string]bool)
	unique := true
	object.ForEach(func(key, _ gjson.Result) bool {
		if seen[key.Str] {
			unique = false
			return false
		}
		seen[key.Str] = true
		return true
	})
	return unique
}

func openAIRecoverableTextEnvelopePart(part gjson.Result) (string, string, gjson.Result, bool) {
	if !part.IsObject() {
		return "", "", gjson.Result{}, false
	}
	count := 0
	part.ForEach(func(_, _ gjson.Result) bool {
		count++
		return count <= 3
	})
	if count < 2 || count > 3 || !openAIEncryptedTextUniqueObject(part) {
		return "", "", gjson.Result{}, false
	}
	partType := part.Get("type")
	value := part.Get("encrypted_content")
	data := part.Get("data")
	if value.Exists() && data.Exists() {
		return "", "", gjson.Result{}, false
	}
	if !value.Exists() {
		value = data
	}
	text := part.Get("text")
	if partType.Type != gjson.String || value.Type != gjson.String || !strings.HasPrefix(value.Str, openAIAgentTextEnvelopePrefix) ||
		(count == 3 && (!text.Exists() || text.Type != gjson.String)) {
		return "", "", gjson.Result{}, false
	}
	switch partType.Str {
	case "encrypted_content":
	case "input_text", "output_text":
		if !text.Exists() || data.Exists() {
			return "", "", gjson.Result{}, false
		}
	default:
		return "", "", gjson.Result{}, false
	}
	return value.Str, partType.Str, text, true
}

func openAIAgentEnvelopePlaintext(text []byte) bool {
	if len(text) == 0 || !utf8.Valid(text) {
		return false
	}
	for _, r := range string(text) {
		if unicode.IsControl(r) && r != '\t' && r != '\r' && r != '\n' {
			return false
		}
	}
	return true
}
