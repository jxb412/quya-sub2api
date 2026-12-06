package service

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

// 2026-12-04: identify changes to opaque tool history without persisting prompts,
// ciphertext, credentials, or raw call IDs. These snapshots bracket the native
// forwarding conversion, not any transformations performed earlier by handlers.
// Run only for a confirmed rejection; successful requests incur no hashing cost.
func logOpenAIEncryptedRequestFailure(ctx context.Context, account *Account, beforeConversion, upstreamBody []byte, upstreamRequestID string, transportStatus int, transport string) {
	accountID := int64(0)
	if account != nil {
		accountID = account.ID
	}
	logger.FromContext(ctx).With(
		zap.String("component", "service.openai_gateway"),
		zap.Int64("account_id", accountID),
		zap.String("upstream_request_id", upstreamRequestID),
		zap.Int("upstream_transport_status", transportStatus),
		zap.String("transport", transport),
		zap.Any("before_account_conversion", summarizeOpenAIEncryptedRequest(beforeConversion)),
		zap.Any("upstream_attempt", summarizeOpenAIEncryptedRequest(upstreamBody)),
	).Warn("openai.encrypted_content_rejected")
}
