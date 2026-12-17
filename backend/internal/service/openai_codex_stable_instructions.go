package service

import (
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
)

// Prefer official model names and local effort spellings. GPT62ModelID does
// not cover Quya's dated Sol/Astra aliases, including dated effort variants.
func codexStableInstructionModelID(model string) string {
	if id := openai.GPT63ModelID(model); id != "" {
		return id
	}
	if id := openai.GPT62ModelID(model); id != "" {
		return id
	}
	canonical := openai.CanonicalizeOpenAIModelAliasSpelling(model)
	for _, base := range []string{"gpt-6.2-sol", "gpt-6.2-astra"} {
		suffix, ok := strings.CutPrefix(canonical, base+"-")
		if !ok || len(suffix) < len(time.DateOnly) {
			continue
		}
		if _, err := time.Parse(time.DateOnly, suffix[:len(time.DateOnly)]); err == nil {
			return openai.GPT62ModelID(base + suffix[len(time.DateOnly):])
		}
	}
	return ""
}

func hasCodexInstructionContinuation(reqBody map[string]any) bool {
	if id, ok := reqBody["previous_response_id"].(string); ok && strings.TrimSpace(id) != "" {
		return true
	}
	conversation, present := reqBody["conversation"]
	if !present || conversation == nil {
		return false
	}
	if id, ok := conversation.(string); ok {
		return strings.TrimSpace(id) != ""
	}
	// An object names a persisted conversation. Invalid shapes should reach
	// upstream validation without an extra synthetic conversation item.
	return true
}

// prependCodexStableInstructions changes only input. Callers retain control of
// model gating, continuation policy, and any explicit top-level instructions.
func prependCodexStableInstructions(reqBody map[string]any, text string) bool {
	if reqBody == nil || strings.TrimSpace(text) == "" {
		return false
	}
	var input []any
	switch original := reqBody["input"].(type) {
	case []any:
		input = original
	case string:
		if strings.TrimSpace(original) != "" {
			input = []any{map[string]any{"type": "message", "role": "user", "content": original}}
		}
	default:
		// Preserve missing or malformed input for normal upstream validation.
		return false
	}
	if len(input) > 0 {
		if first, ok := input[0].(map[string]any); ok && first["role"] == "developer" {
			if existing, lossless := extractLosslessTextFromContent(first["content"]); lossless && existing == text {
				return false
			}
		}
	}
	prefix := map[string]any{
		"type": "message", "role": "developer",
		"content": []any{map[string]any{"type": "input_text", "text": text}},
	}
	reqBody["input"] = append([]any{prefix}, input...)
	return true
}
