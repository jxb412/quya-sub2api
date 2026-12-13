package service

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"
)

// openAIConcurrencyPolicyStatus is for dispatch and account state. Keep the
// original upstream HTTP status/body in Ops. Never inspect the request.
func openAIConcurrencyPolicyStatus(account *Account, status int, body []byte) int {
	if status != http.StatusTooManyRequests && eligibleForOpenAIConcurrencyPolicy(account) && isOpenAIConcurrencyRejection(status, body) {
		return http.StatusTooManyRequests
	}
	return status
}

func eligibleForOpenAIConcurrencyPolicy(a *Account) bool {
	return a != nil && a.imagePolicySource == nil && a.Platform == PlatformOpenAI && (a.IsOpenAIOAuthLike() || a.Type == AccountTypeAPIKey)
}

// Image generation retains its existing HTTP, streaming, and account policies.
// Never mark the scheduler's account: a chat using the same ID may be in flight.
func accountForOpenAIImageRejectionPolicy(a *Account) *Account {
	if a == nil || a.imagePolicySource != nil {
		return a
	}
	scoped := *a
	scoped.imagePolicySource = a
	return &scoped
}

// Account state, including the live scheduling snapshot, belongs to the source.
func accountForOpenAIState(a *Account) *Account {
	if a != nil && a.imagePolicySource != nil {
		return a.imagePolicySource
	}
	return a
}

type openAIImageRejectionContextKey struct{}

func withOpenAIImageRejectionPolicy(ctx context.Context) context.Context {
	return context.WithValue(ctx, openAIImageRejectionContextKey{}, true)
}

func openAIRejectionPolicyAccount(ctx context.Context, a *Account) *Account {
	if ctx != nil && ctx.Value(openAIImageRejectionContextKey{}) == true {
		return accountForOpenAIImageRejectionPolicy(a)
	}
	return a
}

// An upstream can say both "overloaded" and "too many". Only one retry budget owns a rejection.
func openAIPolicyUsesCapacityShed(account *Account, effectiveStatus int, msg string, body []byte) bool {
	if effectiveStatus == http.StatusTooManyRequests && eligibleForOpenAIConcurrencyPolicy(account) && isOpenAIConcurrencyRejection(effectiveStatus, body) {
		return false
	}
	return isOpenAIRequestScopedCapacityShed(msg, body)
}

// Providers sometimes mark concurrency rejections as authentication_error and
// even embed a different status inside the message. Neither status nor the
// generic authentication type alone is a signal; the provider must say "too many".
func isOpenAIConcurrencyRejection(status int, body []byte) bool {
	return openAIRejectionMessageContains(status, body, "too many")
}

// Only the two designated 5xx messages share the account's ordinary 429
// budget. Keep the original status for Ops and explicit model cooldown rules.
func openAIOAuthRetryRejection(account *Account, status int, body []byte) bool {
	if !isOpenAIOAuthAccount(account) || !eligibleForOpenAIConcurrencyPolicy(account) {
		return false
	}
	switch status {
	case http.StatusBadGateway:
		return openAIRejectionMessageContains(status, body, "websocket payload exceeds")
	case http.StatusServiceUnavailable:
		return openAIRejectionMessageContains(status, body, "our servers are currently overloaded")
	default:
		return false
	}
}

func isOpenAIUnsentRetryFailure(err error) bool {
	var failure *UpstreamFailoverError
	return errors.As(err, &failure) && failure.ShouldRetryNextAccount() && failure.openAIUnsentRetryFailure
}

func openAIRejectionMessageContains(status int, body []byte, keyword string) bool {
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return false
	}
	match := func(s string) bool { return strings.Contains(strings.ToLower(s), keyword) }
	switch body[0] {
	case '{':
		obj := gjson.ParseBytes(body)
		// A successful stream may contain the same words in model output.
		if status > 0 && status < 400 {
			switch obj.Get("type").String() {
			case "error", "response.error", "response.failed":
			default:
				return false
			}
		}
		matched := false
		explicitCredential := func(code string) bool {
			switch c := strings.ToLower(strings.TrimSpace(code)); c {
			case "token_revoked", "token_invalidated", "invalid_token", "access_token_invalid", "token_expired", "invalid_grant",
				"invalid_api_key", "api_key_disabled", "invalid_credentials", "credential_invalid", "invalid_encrypted_content", "context_length_exceeded", "cyber_policy":
				return true
			default:
				return isOpenAIUpstreamAccessStateCode(c)
			}
		}
		for _, path := range []string{"error.message", "response.error.message", "detail.message", "message", "detail", "error"} {
			v := obj.Get(path)
			if v.Type != gjson.String {
				continue
			}
			msg := strings.TrimSpace(v.Str)
			if strings.HasPrefix(msg, "{") && gjson.Valid(msg) {
				// Errors may themselves contain a JSON-encoded provider error.
				// Match its message, not e.g. a copy of the original request.
				inner := gjson.Parse(msg)
				if explicitCredential(inner.Get("error.code").String()) || explicitCredential(inner.Get("error.type").String()) {
					return false
				}
				v = inner.Get("error.message")
				if v.Type != gjson.String {
					continue
				}
				msg = v.Str
			}
			if match(msg) {
				matched = true
				break
			}
		}
		if !matched || !gjson.ValidBytes(body) {
			return false
		}
		for _, path := range []string{"error.code", "response.error.code", "detail.code", "code", "error.type", "response.error.type", "detail.type", "type"} {
			if explicitCredential(obj.Get(path).String()) {
				return false
			}
		}
		return true
	case '[', '<', '"':
		return false
	default:
		// A plain-text HTTP error is itself the message. Do not scan an SSE
		// transcript, HTML page, malformed JSON envelope, or echoed request.
		return status >= 400 && !bytes.ContainsAny(body, "\r\n{}[]<>") && match(string(body))
	}
}
