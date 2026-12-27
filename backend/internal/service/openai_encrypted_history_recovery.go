package service

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/tidwall/gjson"
)

// Counts only: never include prompts, ciphertext, item IDs or tool arguments in
// diagnostics. Degraded means encrypted history was discarded, not decrypted.
type openAIEncryptedHistoryRecoveryStats struct {
	RestoredTextParts      int `json:"restored_text_parts"`
	ReasoningFields        int `json:"reasoning_fields"`
	RemovedCompactionItems int `json:"removed_compaction_items"`
	RemovedAgentParts      int `json:"removed_agent_parts"`
	RemovedAgentItems      int `json:"removed_agent_items"`
	RemovedAssistantParts  int `json:"removed_assistant_parts"`
	RemovedToolParts       int `json:"removed_tool_parts"`
}

type openAIEncryptedHistoryRecoveryPlan struct {
	Body     []byte
	Strategy string
	Stats    openAIEncryptedHistoryRecoveryStats
}

// 2026-12-06: generic recovery for upstream-rejected Responses histories. This
// must be called only after an authoritative encrypted-content rejection and
// before any output or positive usage, never as a first-attempt sanitizer.
// Known text envelopes are restored first; the same retry then removes opaque
// Agent parts and partial tool output. Actual plaintext and call relationships
// survive. Unsupported/ambiguous carriers and all-encrypted tool results abort
// the entire plan; no synthetic result is invented to make a retry possible.
func planOpenAIEncryptedHistoryRecovery(body []byte, message ...string) (openAIEncryptedHistoryRecoveryPlan, error) {
	var none openAIEncryptedHistoryRecoveryPlan
	if len(body) > 32<<20 || !json.Valid(body) {
		return none, nil
	}
	root := gjson.Parse(openAIWSPayloadStringView(body))
	nodes := 0
	if !root.IsObject() || !openAIEncryptedRecoveryUniqueTree(root, 0, &nodes) {
		return none, nil
	}
	input := root.Get("input")
	if !input.IsArray() && !input.IsObject() {
		return none, nil
	}
	// A named rejection only permits touching the corresponding ciphertext.
	// Do not even normalize unrelated Agent envelopes in this case.
	var target map[string]struct{}
	if len(message) > 0 && len(extractOpenAIInvalidEncryptedItemIDs(message[0])) > 0 {
		if digests, targeted := collectOpenAIEncryptedContentDigestsForErrorRaw(body, message[0]); targeted {
			target = openAIEncryptedDigestSet(digests)
		}
	}
	normalized, restored := body, 0
	if len(target) == 0 {
		var err error
		normalized, restored, err = normalizeOpenAIAgentTextEnvelopes(body)
		if err != nil {
			return none, err
		}
	}
	root = gjson.Parse(openAIWSPayloadStringView(normalized))
	input = root.Get("input")
	plan := openAIEncryptedHistoryRecoveryPlan{}
	plan.Stats.RestoredTextParts = restored
	items := []gjson.Result{input}
	if input.IsArray() {
		items = input.Array()
	}
	kept := make([]string, 0, len(items))
	changed := restored > 0
	for _, item := range items {
		if len(target) > 0 {
			cipher := item.Get("encrypted_content")
			_, matched := target[openAIEncryptedContentDigest(cipher.Str)]
			if cipher.Type != gjson.String || !openAIEncryptedLineageItemType(item.Get("type").Str) || !matched {
				kept = append(kept, item.Raw)
				continue
			}
		}
		next, keep, itemChanged, safe, itemErr := openAIRecoverEncryptedHistoryItem(item, &plan.Stats)
		if itemErr != nil {
			return none, itemErr
		}
		if !safe {
			return none, nil
		}
		changed = changed || itemChanged
		if keep {
			kept = append(kept, next)
		}
	}
	// Do not replay a request whose entire input disappeared during cleanup.
	if !changed || len(kept) == 0 {
		return none, nil
	}
	nextInput := kept[0]
	if input.IsArray() {
		nextInput = "[" + strings.Join(kept, ",") + "]"
	}
	plan.Body = openAIEncryptedRecoveryReplaceRaw(normalized, input, nextInput)
	if plan.Body == nil {
		return none, nil
	}
	s := plan.Stats
	switch {
	case s.RemovedAgentParts+s.RemovedAgentItems+s.RemovedAssistantParts+s.RemovedToolParts > 0:
		plan.Strategy = "encrypted_history_degraded"
	case s.ReasoningFields+s.RemovedCompactionItems > 0 && openAIEncryptedRecoveryIsReasoningOnly(body):
		plan.Strategy = "reasoning"
	case s.ReasoningFields+s.RemovedCompactionItems > 0:
		// Mixed attribution must never mark all reasoning lineage invalid or
		// invoke reasoning-only transport side effects.
		plan.Strategy = "encrypted_history_degraded"
	default:
		plan.Strategy = "agent_text_envelope"
	}
	return plan, nil
}

func openAIRecoverEncryptedHistoryItem(item gjson.Result, stats *openAIEncryptedHistoryRecoveryStats) (next string, keep, changed, safe bool, err error) {
	if !openAIEncryptedRecoveryHasCipher(item) {
		return item.Raw, true, false, true, nil
	}
	if !item.IsObject() {
		return "", false, false, false, nil
	}
	itemType := strings.TrimSpace(item.Get("type").Str)
	if itemType == "reasoning" || itemType == "compaction" || itemType == "compaction_summary" {
		cipher := item.Get("encrypted_content")
		if cipher.Type != gjson.String || strings.TrimSpace(cipher.Str) == "" {
			return "", false, false, false, nil
		}
		otherCipher := false
		item.ForEach(func(key, value gjson.Result) bool {
			if key.Str != "encrypted_content" && (key.Str == "encrypted_function_args" || openAIEncryptedRecoveryHasCipher(value)) {
				otherCipher = true
			}
			return !otherCipher
		})
		if otherCipher {
			return "", false, false, false, nil
		}
		if itemType != "reasoning" && !openAIEncryptedRecoveryDroppableContainer(item, "encrypted_content") {
			// Official compaction cleanup removes the entire item. Refuse an
			// extension carrying visible text/unknown metadata rather than
			// silently discarding plaintext together with its ciphertext.
			return "", false, false, false, nil
		}
		var decoded map[string]any
		if err = decodeOpenAIJSONUseNumber([]byte(item.Raw), &decoded); err != nil {
			return "", false, false, false, err
		}
		nextItem, itemChanged, itemKeep := sanitizeEncryptedReasoningInputItem(decoded)
		if !itemChanged {
			return "", false, false, false, nil
		}
		if itemType == "reasoning" {
			stats.ReasoningFields++
		} else {
			stats.RemovedCompactionItems++
		}
		if !itemKeep {
			return "", false, true, true, nil
		}
		encoded, encodeErr := marshalOpenAIUpstreamJSON(nextItem)
		return string(encoded), true, true, encodeErr == nil, encodeErr
	}

	field := "content"
	switch itemType {
	case "agent_message":
	case "message":
		if item.Get("role").Str != "assistant" {
			return "", false, false, false, nil
		}
	case "function_call_output", "custom_tool_call_output":
		field = "output"
		callID := item.Get("call_id")
		if callID.Type != gjson.String || strings.TrimSpace(callID.Str) == "" {
			return "", false, false, false, nil
		}
	default:
		return "", false, false, false, nil
	}
	content := item.Get(field)
	if !content.IsArray() {
		return "", false, false, false, nil
	}
	parts := make([]string, 0)
	removed, usable, safeParts := 0, false, true
	content.ForEach(func(_, part gjson.Result) bool {
		if openAIEncryptedRecoveryHasCipher(part) {
			if !openAIEncryptedRecoveryOpaquePart(part) {
				safeParts = false
				return false
			}
			removed++
			return true
		}
		parts = append(parts, part.Raw)
		usable = usable || openAIEncryptedRecoveryUsablePart(part)
		return true
	})
	if !safeParts || removed == 0 || (itemType != "agent_message" && !usable) {
		return "", false, false, false, nil
	}
	// Reparse locally so the replacement span is relative to this item's Raw.
	localContent := gjson.Parse(item.Raw).Get(field)
	encoded := openAIEncryptedRecoveryReplaceRaw([]byte(item.Raw), localContent, "["+strings.Join(parts, ",")+"]")
	if encoded == nil || openAIEncryptedRecoveryHasCipher(gjson.ParseBytes(encoded)) {
		return "", false, false, false, nil
	}
	switch itemType {
	case "agent_message":
		stats.RemovedAgentParts += removed
		if len(parts) == 0 {
			if !openAIEncryptedRecoveryDroppableContainer(item, "content") {
				return "", false, false, false, nil
			}
			stats.RemovedAgentItems++
			return "", false, true, true, nil
		}
	case "message":
		stats.RemovedAssistantParts += removed
	default:
		stats.RemovedToolParts += removed
	}
	return string(encoded), true, true, true, nil
}

// Apply the same no-plaintext-loss rule to decoded account-bound history
// and a later turn matching a previously rejected ciphertext digest.
func openAIEncryptedHistoryDroppableItem(item map[string]any) bool {
	raw, err := marshalOpenAIUpstreamJSON(item)
	return err == nil && openAIEncryptedRecoveryDroppableContainer(gjson.ParseBytes(raw), "encrypted_content")
}

// Whole-item removal is safe only for a known shell of identity fields and
// the encrypted carrier. Unknown outer payloads may contain genuine plaintext.
func openAIEncryptedRecoveryDroppableContainer(item gjson.Result, carrier string) bool {
	allowed := true
	item.ForEach(func(key, value gjson.Result) bool {
		if key.Str == carrier {
			return true
		}
		switch key.Str {
		case "type", "id", "status", "recipient":
			allowed = value.Type == gjson.String
		case "author":
			allowed = carrier == "content" && openAIEncryptedRecoveryIdentityOnlyAuthor(value)
		case "summary", "content":
			allowed = carrier == "encrypted_content" && ((value.IsArray() && len(value.Array()) == 0) || value.Type == gjson.Null)
		default:
			allowed = false
		}
		return allowed
	})
	return allowed
}

// 2026-12-06: author objects may carry vendor extensions with original content.
// Only the supported identity shape is disposable with an otherwise empty
// Agent message. If text remains, the enclosing item and author stay untouched.
func openAIEncryptedRecoveryIdentityOnlyAuthor(author gjson.Result) bool {
	if author.Type == gjson.String {
		return true
	}
	if !author.IsObject() {
		return false
	}
	identityOnly := true
	author.ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "role", "name":
			identityOnly = value.Type == gjson.String
		default:
			identityOnly = false
		}
		return identityOnly
	})
	return identityOnly
}

// A droppable opaque part has no plaintext or unknown metadata to discard.
// Valid text envelopes left over due to normalization limits must not silently
// become a lossy fallback. A mere prefix does not identify a valid text format.
func openAIEncryptedRecoveryOpaquePart(part gjson.Result) bool {
	if !part.IsObject() || part.Get("type").Str != "encrypted_content" {
		return false
	}
	count := 0
	valid := true
	part.ForEach(func(key, _ gjson.Result) bool {
		count++
		valid = key.Str == "type" || key.Str == "encrypted_content" || key.Str == "data"
		return valid
	})
	if !valid || count != 2 {
		return false
	}
	cipher := part.Get("encrypted_content")
	if !cipher.Exists() {
		cipher = part.Get("data")
	}
	if cipher.Type != gjson.String || strings.TrimSpace(cipher.Str) == "" {
		return false
	}
	if strings.HasPrefix(cipher.Str, openAIAgentTextEnvelopePrefix) {
		encoded := strings.TrimPrefix(cipher.Str, openAIAgentTextEnvelopePrefix)
		if len(encoded) > base64.StdEncoding.EncodedLen(openAIAgentTextEnvelopeMaxBytes) {
			return false
		}
		text, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err == nil && base64.StdEncoding.EncodeToString(text) == encoded && openAIAgentEnvelopePlaintext(text) {
			return false
		}
	}
	return true
}

func openAIEncryptedRecoveryUsablePart(part gjson.Result) bool {
	if !part.IsObject() {
		return false
	}
	nonblank := func(field string) bool {
		value := part.Get(field)
		return value.Type == gjson.String && strings.TrimSpace(value.Str) != ""
	}
	switch part.Get("type").Str {
	case "input_text", "output_text", "text":
		return nonblank("text")
	case "input_image":
		return nonblank("image_url") || nonblank("file_id")
	case "input_file":
		return nonblank("file_id") || nonblank("file_data") || nonblank("file_url")
	default:
		return false
	}
}

func openAIEncryptedRecoveryHasCipher(value gjson.Result) bool {
	if !value.IsObject() && !value.IsArray() {
		return false
	}
	if value.IsObject() && value.Get("type").Str == "encrypted_content" {
		return true
	}
	found := false
	value.ForEach(func(key, child gjson.Result) bool {
		found = (key.Type == gjson.String && (key.Str == "encrypted_content" || key.Str == "encrypted_function_args")) || openAIEncryptedRecoveryHasCipher(child)
		return !found
	})
	return found
}

func openAIEncryptedRecoveryUniqueTree(value gjson.Result, depth int, nodes *int) bool {
	*nodes++
	if depth > 64 || *nodes > 262144 {
		return false
	}
	if !value.IsObject() && !value.IsArray() {
		return true
	}
	seen := make(map[string]struct{})
	valid := true
	value.ForEach(func(key, child gjson.Result) bool {
		if value.IsObject() {
			if _, duplicate := seen[key.Str]; duplicate {
				valid = false
				return false
			}
			seen[key.Str] = struct{}{}
		}
		valid = openAIEncryptedRecoveryUniqueTree(child, depth+1, nodes)
		return valid
	})
	return valid
}

func openAIEncryptedRecoveryReplaceRaw(body []byte, value gjson.Result, replacement string) []byte {
	start, end := value.Index, value.Index+len(value.Raw)
	if start < 0 || end > len(body) || start >= end || !bytes.Equal(body[start:end], []byte(value.Raw)) {
		return nil
	}
	out := make([]byte, 0, len(body)+len(replacement)-len(value.Raw))
	out = append(out, body[:start]...)
	out = append(out, replacement...)
	out = append(out, body[end:]...)
	return out
}
