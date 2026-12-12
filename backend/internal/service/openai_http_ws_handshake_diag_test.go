package service

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"
)

func openAIHTTPWSHandshakeLogMap(status int, headers http.Header, body string) map[string]any {
	encoder := zapcore.NewMapObjectEncoder()
	for _, field := range openAIHTTPWSHandshakeFields(status, headers, []byte(body)) {
		field.AddTo(encoder)
	}
	return encoder.Fields
}

func TestOpenAIHTTPWSHandshakeFields(t *testing.T) {
	for _, tc := range []struct {
		name               string
		status             int
		headers            http.Header
		body, format, hint string
	}{
		{"no response", 0, nil, "", "empty", "no_http_response"},
		{"ordinary 403", 403, nil, "Forbidden", "other", "forbidden"},
		{"ordinary 429", 429, nil, "", "empty", "rate_limited"},
		{"wrapped limit", 503, nil, `{"error":{"message":"Too many pending tasks"}}`, "json", "too_many_requests"},
		{"specific code wins", 429, nil, `{"error":{"code":"usage_limit_reached","message":"Too many requests"}}`, "json", "quota_exhausted"},
		{"challenge header", 403, http.Header{"cf-mitigated": {"Challenge"}}, "", "empty", "cloudflare_challenge"},
		{"challenge script", 403, nil, "<html><script>window._cf_chl_opt={}</script>", "html", "cloudflare_challenge"},
		{"edge 1010", 403, nil, "<html>Error code: 1010</html>", "html", "cloudflare_1010"},
		{"edge 1010 JSON", 403, nil, `{"error":{"code":1010,"cloudflare_error":true}}`, "json", "cloudflare_1010"},
		{"unrelated 1010", 403, nil, `{"code":1010}`, "json", "json_response"},
		{"edge page", 502, nil, "<div id='cf-error-details'>Bad gateway", "html", "cloudflare_error_page"},
		{"ordinary HTML page", 403, http.Header{"Content-Type": {"text/html; charset=UTF-8"}}, "Access denied", "html", "html_response"},
		{"truncated JSON", 502, nil, `{"error":{"message":"too many"`, "other", "http_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, map[string]any{"response_format": tc.format, "handshake_hint": tc.hint},
				openAIHTTPWSHandshakeLogMap(tc.status, tc.headers, tc.body))
		})
	}
}

func TestOpenAIHTTPWSHandshakeFieldsOriginErrorBehindProxy(t *testing.T) {
	got := openAIHTTPWSHandshakeLogMap(403, http.Header{
		"seRver":       {"Cloudflare"},
		"via":          {"1.1 envoy/1.29 (private.example)"},
		"x-request-id": {"req_0123456789abcdef0123456789abcdef"},
		"CF-Ray":       {"0123456789abcdef-NRT"},
		"Retry-After":  {" 45 "},
		"Set-Cookie":   {"session=example"},
	}, `{"error":{"code":"unsupported_country_region_territory","message":"https://private.example/token"}}`)
	require.Equal(t, map[string]any{
		"response_format": "json", "handshake_hint": "unsupported_region",
		"server": "cloudflare", "via": "envoy",
		"upstream_request_id": "req_0123456789abcdef0123456789abcdef",
		"cf_ray":              "0123456789abcdef-NRT", "retry_after_seconds": int64(45),
	}, got)
}

func TestOpenAIHTTPWSHandshakeFieldsDiscardUntrustedValues(t *testing.T) {
	got := openAIHTTPWSHandshakeLogMap(403, http.Header{
		"Server":        {"nginx/1.2\r\nX-Secret: example"},
		"Via":           {"1.1 192.0.2.1:1234"},
		"X-Request-ID":  {"req_0123456789abcdef0123456789abcdef"},
		"x-request-id":  {"req_0123456789abcdef0123456789abcdef"},
		"CF-Ray":        {"0123456789abcdef-NRT\n"},
		"Retry-After":   {"604801"},
		"Authorization": {"Bearer example"},
		"Location":      {"https://private.example/token"},
	}, `{"error":{"code":"sk-example","message":"Authorization: Bearer example\nhttps://private.example"}}`)
	require.Equal(t, map[string]any{
		"response_format": "json", "handshake_hint": "json_response", "via": "other",
	}, got)

	got = openAIHTTPWSHandshakeLogMap(401, http.Header{
		"Server":       {"nginx/" + strings.Repeat("x", 256)},
		"Via":          {"1.1 envoy", "1.1 varnish"},
		"X-Request-ID": {"req_invalid"},
		"CF-Ray":       {"0123456789abcdef-TOKEN"},
		"Retry-After":  {"-1"},
	}, "")
	require.Equal(t, map[string]any{"response_format": "empty", "handshake_hint": "unauthorized"}, got)
}
