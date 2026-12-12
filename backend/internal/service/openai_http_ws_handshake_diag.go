package service

import (
	"bytes"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

var (
	openAIHTTPWSRequestID = regexp.MustCompile(`^(req_)?([0-9a-fA-F]{32}|[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12})$`)
	openAIHTTPWSCFRay     = regexp.MustCompile(`^[0-9a-fA-F]{16}(-[A-Z]{3})?$`)
)

// openAIHTTPWSHandshakeFields returns diagnostic hints only. An edge header
// can also accompany an origin error. Never log response text or raw headers.
func openAIHTTPWSHandshakeFields(status int, headers http.Header, body []byte) []zap.Field {
	header := func(key string) string {
		values := headerValuesFold(headers, key)
		if len(values) != 1 || len(values[0]) > 256 || strings.ContainsAny(values[0], "\r\n") {
			return ""
		}
		return strings.Trim(values[0], " \t")
	}
	body = bytes.TrimSpace(body)
	format := "other"
	switch {
	case len(body) == 0:
		format = "empty"
	case (body[0] == '{' || body[0] == '[') && gjson.ValidBytes(body):
		format = "json"
	case body[0] == '<' || strings.HasPrefix(strings.ToLower(header("Content-Type")), "text/html"):
		format = "html"
	}

	fields := []zap.Field{
		zap.String("response_format", format),
		zap.String("handshake_hint", openAIHTTPWSHandshakeHint(status, format, header("CF-Mitigated"), body)),
	}
	if id := header("X-Request-ID"); openAIHTTPWSRequestID.MatchString(id) {
		fields = append(fields, zap.String("upstream_request_id", id))
	}
	if ray := header("CF-Ray"); openAIHTTPWSCFRay.MatchString(ray) {
		fields = append(fields, zap.String("cf_ray", ray))
	}
	for _, key := range []string{"server", "via"} {
		if value := header(key); value != "" {
			fields = append(fields, zap.String(key, openAIHTTPWSProxyClass(value)))
		}
	}
	if raw := header("Retry-After"); len(raw) > 0 && len(raw) <= 6 {
		if seconds, err := strconv.ParseUint(raw, 10, 32); err == nil && seconds <= 604800 {
			fields = append(fields, zap.Int("retry_after_seconds", int(seconds)))
		}
	}
	return fields
}

// Via commonly starts with a protocol version and may contain a private host.
func openAIHTTPWSProxyClass(value string) string {
	value = strings.ToLower(value)
	if proto, host, ok := strings.Cut(value, " "); ok {
		switch proto {
		case "1.0", "1.1", "2", "2.0", "3":
			value = host
		}
	}
	product, _, _ := strings.Cut(value, "/")
	switch product {
	case "cloudflare", "nginx", "openresty", "envoy", "varnish", "squid", "cloudfront", "google", "caddy", "haproxy":
		return product
	}
	return "other"
}

func openAIHTTPWSHandshakeHint(status int, format, mitigated string, body []byte) string {
	if strings.EqualFold(mitigated, "challenge") {
		return "cloudflare_challenge"
	}
	if isCloudflareBotBlockResponse(body) {
		return "cloudflare_1010"
	}
	if format == "html" {
		html := strings.ToLower(string(body))
		switch {
		case strings.Contains(html, "/cdn-cgi/challenge-platform/"), strings.Contains(html, "cf-chl-"), strings.Contains(html, "_cf_chl_opt"):
			return "cloudflare_challenge"
		case strings.Contains(html, "cf-error-details"), strings.Contains(html, "cloudflare ray id"):
			return "cloudflare_error_page"
		default:
			return "html_response"
		}
	}
	// A specific provider code is stronger evidence than "too many" in a message.
	if format == "json" {
		doc := gjson.ParseBytes(body)
		for _, path := range []string{"error.code", "response.error.code", "detail.code", "code", "error.type", "response.error.type", "detail.type", "type"} {
			switch strings.ToLower(doc.Get(path).String()) {
			case "unsupported_country_region_territory", "unsupported_country":
				return "unsupported_region"
			case "invalid_api_key", "invalid_token", "token_expired", "token_revoked", "authentication_error":
				return "authentication_error"
			case "permission_denied", "permission_error", "access_denied", "forbidden":
				return "access_denied"
			case "insufficient_quota", "usage_limit_reached", "quota_exceeded", "quota_exhausted":
				return "quota_exhausted"
			case "rate_limit_error", "rate_limit_exceeded":
				return "rate_limited"
			}
		}
	}
	if isOpenAIConcurrencyRejection(status, body) {
		return "too_many_requests"
	}
	if format == "json" {
		return "json_response"
	}
	switch status {
	case http.StatusUnauthorized:
		return "unauthorized"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusTooManyRequests:
		return "rate_limited"
	case 0:
		return "no_http_response"
	}
	return "http_error"
}
