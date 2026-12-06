package service

import (
	"context"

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
func prepareOpenAIEncryptedContentRecovery(ctx context.Context, body []byte) ([]byte, string, error) {
	plan, err := planOpenAIEncryptedHistoryRecovery(body)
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
	summary := summarizeOpenAIEncryptedRequest(body)
	if !summary.CountComplete || summary.Truncated || summary.CiphertextCount == 0 {
		return false
	}
	for _, item := range summary.Entries {
		if !openAIEncryptedLineageItemType(item.ItemType) || !openAIEncryptedRecoveryTopLevelCipherPath(item.Path) {
			return false
		}
	}
	return true
}

func openAIEncryptedRecoveryTopLevelCipherPath(path string) bool {
	if path == "input.encrypted_content" {
		return true
	}
	const prefix, suffix = "input[", "].encrypted_content"
	if len(path) <= len(prefix)+len(suffix) || path[:len(prefix)] != prefix || path[len(path)-len(suffix):] != suffix {
		return false
	}
	for _, ch := range path[len(prefix) : len(path)-len(suffix)] {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}
