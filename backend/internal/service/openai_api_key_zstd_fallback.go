package service

import (
	"log/slog"
	"net/http"
)

// send is the final HTTP transport. Retrying here preserves account, proxy,
// TLS and request transformations without re-entering routing or WS.
func doOpenAIAPIKeyHTTP(req *http.Request, account *Account, settings *SettingService, send func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	if !apiKeyZstdCandidate(req, account) {
		return send(req)
	}
	plain, delta, err := compressAPIKeyRequest(req, settings)
	settings.recordZstd(account.ID, delta)
	if err != nil {
		return nil, err
	}
	if plain == nil {
		return send(req)
	}
	plainCtx := plain.Context()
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
	settings.recordZstd(account.ID, ZstdCounters{Fallbacks: 1})
	return send(plain)
}
