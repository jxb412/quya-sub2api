package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// The inbound request ID may be supplied by a client. Keep gateway UUIDs
// joinable with access/usage logs and fingerprint any other untrusted text.
func openAIHTTPWSLogID(value any) string {
	id, _ := value.(string)
	id = strings.TrimSpace(id)
	if id == "" {
		return ""
	}
	if len(id) == 36 && uuid.Validate(id) == nil {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return fmt.Sprintf("sha256:%x", sum[:12])
}

func openAIHTTPWSLogger(ctx context.Context, accountID int64) *zap.Logger {
	return logger.With(zap.String("component", "service.openai_gateway"),
		zap.Int64("account_id", accountID),
		zap.String("request_id", openAIHTTPWSLogID(ctx.Value(ctxkey.RequestID))),
		zap.String("client_request_id", openAIHTTPWSLogID(ctx.Value(ctxkey.ClientRequestID))))
}

// Log only the classified handshake, never the dial error string, request
// URL, proxy, raw headers or payload. A failed dial never has a leased socket.
func logOpenAIHTTPWSDialFailure(ctx context.Context, req openAIWSAcquireRequest, dial *openAIWSDialError) {
	if req.StrictIdentity == "" {
		return
	}
	attempt := openAIHTTPWSAttemptFromContext(ctx)
	source, index := "prewarm", 0
	if attempt != nil {
		source, index = "request", attempt.connectionAttempt
	}
	fields := []zap.Field{
		zap.String("dial_source", source),
		zap.Int("connection_attempt", index),
		zap.Int("status", dial.StatusCode),
		zap.Bool("connection_reused", false),
		zap.Bool("proxy_configured", req.ProxyURL != ""),
	}
	if dial.StatusCode > 0 {
		fields = append(fields, openAIHTTPWSHandshakeFields(dial.StatusCode, dial.ResponseHeaders, dial.ResponseBody)...)
	} else {
		hint := "transport_error"
		var networkErr net.Error
		switch {
		case errors.Is(dial, context.Canceled):
			hint = "canceled"
		case errors.Is(dial, context.DeadlineExceeded), errors.As(dial, &networkErr) && networkErr.Timeout():
			hint = "timeout"
		}
		fields = append(fields, zap.String("handshake_hint", hint))
	}
	openAIHTTPWSLogger(ctx, req.Account.ID).Warn("[OpenAI ctx_pool] ws_connection_failed", fields...)
}
