package service

import (
	"crypto/sha256"
	"errors"
	"net/http"
	"time"
)

const (
	httpWSForbiddenWindow = 5 * time.Second
	httpWSForbiddenPause  = 3 * time.Second
	httpWSForbiddenRoutes = 32
)

var errOpenAIHTTPWSForbiddenPause = errors.New("ctx_pool new dial paused after repeated HTTP 403")

// This is a temporary rejection of new handshakes, not evidence that the
// endpoint lacks WebSocket support. Callers hold the account pool mutex.
type openAIHTTPWSForbidden struct {
	first time.Time
	until time.Time
}

func (ap *openAIWSAccountPool) httpWSDialPausedLocked(key [sha256.Size]byte, now time.Time) bool {
	return now.Before(ap.forbidden[key].until)
}

func (ap *openAIWSAccountPool) recordHTTPWSDialLocked(req openAIWSAcquireRequest, err error, now time.Time) {
	key := req.httpWSRoute
	if key == ([sha256.Size]byte{}) {
		return
	}

	// Reusing an existing connection doesn't prove admission has recovered.
	// Only fresh dial results reach this method. Keep wrapped concurrency
	// rejections on the ordinary 429 policy.
	state := ap.forbidden[key]
	if err != nil && now.Before(state.until) {
		return // in-flight errors neither extend nor lift the pause
	}
	var dial *openAIWSDialError
	if !errors.As(err, &dial) || dial.StatusCode != http.StatusForbidden ||
		openAIConcurrencyPolicyStatus(req.Account, dial.StatusCode, dial.ResponseBody) == http.StatusTooManyRequests {
		delete(ap.forbidden, key)
		return
	}
	if state.first.IsZero() || now.Sub(state.first) > httpWSForbiddenWindow {
		state = openAIHTTPWSForbidden{first: now}
	} else {
		state = openAIHTTPWSForbidden{until: now.Add(httpWSForbiddenPause)}
	}
	if ap.forbidden == nil {
		ap.forbidden = make(map[[sha256.Size]byte]openAIHTTPWSForbidden)
	}
	if _, ok := ap.forbidden[key]; !ok && len(ap.forbidden) >= httpWSForbiddenRoutes {
		// Never evict a live pause just because unrelated routes rotate.
		for k, record := range ap.forbidden {
			if !now.Before(record.until) && now.Sub(record.first) > httpWSForbiddenWindow {
				delete(ap.forbidden, k)
			}
		}
		if len(ap.forbidden) >= httpWSForbiddenRoutes {
			return
		}
	}
	ap.forbidden[key] = state
}
