package service

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"time"
)

func openAIHTTPWSUnsupported(status int) bool {
	switch status {
	case http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed,
		http.StatusUpgradeRequired, http.StatusNotImplemented:
		return true
	}
	return false
}

// The account pool is already isolated by account ID. Share a negative
// capability result across sessions only for the same route and credentials.
// No plaintext credential or proxy URL is retained.
func openAIHTTPWSCapabilityKey(url, proxy, host string, h http.Header) [sha256.Size]byte {
	raw, _ := json.Marshal([]any{url, proxy, host, headerValuesFold(h, "Authorization"),
		headerValuesFold(h, "ChatGPT-Account-ID"), headerValuesFold(h, "OpenAI-Beta"),
		headerValuesFold(h, "Api-Key"), headerValuesFold(h, "X-Api-Key")})
	return sha256.Sum256(raw)
}

func (ap *openAIWSAccountPool) skipUnsupported(key [sha256.Size]byte, ttl time.Duration, now time.Time) bool {
	ap.mu.Lock()
	defer ap.mu.Unlock()
	if ttl == 0 {
		ap.unsupported = nil
		return false
	}
	since, ok := ap.unsupported[key]
	if ok && now.Sub(since) < ttl {
		return true
	}
	delete(ap.unsupported, key)
	return false
}

func (ap *openAIWSAccountPool) rememberUnsupported(key [sha256.Size]byte, now time.Time) {
	ap.mu.Lock()
	defer ap.mu.Unlock()
	if ap.unsupported == nil {
		ap.unsupported = make(map[[sha256.Size]byte]time.Time)
	}
	// Bound state even for accounts rotating through many proxy routes.
	if _, exists := ap.unsupported[key]; !exists && len(ap.unsupported) >= 32 {
		var oldest [sha256.Size]byte
		var since time.Time
		for k, t := range ap.unsupported {
			if since.IsZero() || t.Before(since) {
				oldest, since = k, t
			}
		}
		delete(ap.unsupported, oldest)
	}
	ap.unsupported[key] = now
}
