package service

import (
	"context"
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

// Some compatible providers attach usage even to an HTTP error envelope.
// Conservatively avoid replay when any reported usage counter is positive.
func openAIEncryptedErrorHasReportedUsage(payload []byte) bool {
	var positive func(gjson.Result) bool
	positive = func(v gjson.Result) bool {
		if v.Type == gjson.Number {
			return v.Float() > 0
		}
		if !v.IsObject() && !v.IsArray() {
			return false
		}
		found := false
		v.ForEach(func(_, child gjson.Result) bool {
			found = positive(child)
			return !found
		})
		return found
	}
	for _, path := range []string{"usage", "response.usage", "error.usage", "data.usage", "data.response.usage"} {
		if positive(gjson.GetBytes(payload, path)) {
			return true
		}
	}
	return false
}

func openAIEncryptedRecoveryTransportAllowed(ctx context.Context) bool {
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	// Preserve Quya's WS dispatch boundary even when its response is consumed
	// through the HTTP bridge: another response.create must not be replayed.
	if attempt := openAIHTTPWSAttemptFromContext(ctx); attempt != nil && attempt.sent.Load() {
		return false
	}
	return true
}

// 2026-12-06: after an authoritative encrypted-content rejection, recover known
// plaintext envelopes and remove only supported unusable encrypted history in
// one bounded retry. The planner preserves tool identities and refuses an empty
// tool result. The caller owns the shared retry budget and output/usage guards.
func prepareOpenAIEncryptedContentRecovery(ctx context.Context, body []byte, message ...string) ([]byte, string, error) {
	plan, err := planOpenAIEncryptedHistoryRecovery(body, message...)
	if err == nil && len(plan.Body) > 0 {
		logger.FromContext(ctx).With(
			zap.String("component", "service.openai_gateway"),
			zap.String("strategy", plan.Strategy),
			zap.Any("changes", plan.Stats),
		).Info("openai.encrypted_content_recovery_prepared")
	}
	return plan.Body, plan.Strategy, err
}

// Shared by recovery and invalid-lineage recording: an unattributed failure
// containing Agent/tool ciphertext must not poison unrelated reasoning.
func openAIEncryptedRecoveryIsReasoningOnly(body []byte) bool {
	// 2026-12-06 review: logging deliberately samples only 64 entries/4096
	// nodes. Business classification must scan the complete bounded input, or
	// long pure reasoning histories lose official lineage/continuation recovery.
	// Reuse the planner's validation bounds without recursively invoking it.
	if len(body) > 32<<20 || !json.Valid(body) {
		return false
	}
	root := gjson.Parse(openAIWSPayloadStringView(body))
	nodes := 0
	if !root.IsObject() || !openAIEncryptedRecoveryUniqueTree(root, 0, &nodes) {
		return false
	}
	input := root.Get("input")
	if !input.IsArray() && !input.IsObject() {
		return false
	}
	found := false
	checkItem := func(item gjson.Result) bool {
		if !openAIEncryptedRecoveryHasCipher(item) {
			return true
		}
		if !item.IsObject() || !openAIEncryptedLineageItemType(item.Get("type").Str) {
			return false
		}
		cipher := item.Get("encrypted_content")
		if cipher.Type != gjson.String || cipher.Str == "" {
			return false
		}
		onlyTopLevel := true
		item.ForEach(func(key, value gjson.Result) bool {
			if key.Str != "encrypted_content" && (key.Str == "encrypted_function_args" || openAIEncryptedRecoveryHasCipher(value)) {
				onlyTopLevel = false
			}
			return onlyTopLevel
		})
		found = found || onlyTopLevel
		return onlyTopLevel
	}
	if input.IsObject() {
		return checkItem(input) && found
	}
	onlyReasoning := true
	input.ForEach(func(_, item gjson.Result) bool {
		onlyReasoning = checkItem(item)
		return onlyReasoning
	})
	return onlyReasoning && found
}
