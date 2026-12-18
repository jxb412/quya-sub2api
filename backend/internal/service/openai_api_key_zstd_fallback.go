package service

import (
	"log/slog"
	"net/http"
)

// send is the final HTTP transport. Retrying here preserves account, proxy,
// TLS and request transformations without re-entering routing or WS.
func doOpenAIAPIKeyHTTP(req *http.Request, account *Account, send func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	if !apiKeyRequestCompression(req, account) || req.GetBody == nil || UpstreamRequestCompressionDisabled(req.Context()) {
		return send(req)
	}
	// Clone the metadata, not the payload. GetBody recreates the final,
	// uncompressed JSON even after the first transport closes its request.
	plainCtx := WithUpstreamRequestCompressionDisabled(req.Context())
	plain := req.Clone(plainCtx)
	if err := applyCodexRequestCompression(req, account); err != nil {
		return nil, err
	}
	if req.Header.Get("Content-Encoding") != codexRequestContentEncoding {
		return send(req)
	}
	resp, err := send(req)
	if err != nil || resp == nil || plainCtx.Err() != nil ||
		(resp.StatusCode != http.StatusUnsupportedMediaType && resp.StatusCode != http.StatusBadRequest) ||
		(resp.Request != nil && (resp.Request.Method != plain.Method || resp.Request.URL == nil ||
			resp.Request.URL.String() != plain.URL.String())) || !isOpenAIZstdRejection(resp) {
		return resp, err
	}
	body, err := plain.GetBody()
	if err != nil {
		return resp, nil
	}
	if resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err := plainCtx.Err(); err != nil {
		_ = body.Close()
		return nil, err
	}
	plain.Body = body
	slog.InfoContext(plainCtx, "openai.api_key.zstd_fallback", "account_id", account.ID,
		"upstream_status", resp.StatusCode)
	return send(plain)
}
