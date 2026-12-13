package service

import (
	"crypto/sha256"
	"errors"
	"net/http"
	"time"
)

const httpWSForbiddenRoutes = 32

var (
	errOpenAIHTTPWSForbiddenPause     = errors.New("ctx_pool new dial paused after repeated HTTP 403")
	errOpenAIHTTPWSForbiddenThreshold = errors.New("ctx_pool reached HTTP 403 threshold")
)

type openAIHTTPWSForbiddenPolicy struct {
	threshold     int
	window, pause time.Duration
}

func (req openAIWSAcquireRequest) forbiddenPolicy() openAIHTTPWSForbiddenPolicy {
	if req.httpWSRoute == ([sha256.Size]byte{}) || !req.Account.OpenAIWS403BackoffEnabled() {
		return openAIHTTPWSForbiddenPolicy{}
	}
	return openAIHTTPWSForbiddenPolicy{
		threshold: req.Account.OpenAIWS403Threshold(),
		window:    req.Account.OpenAIWS403Window(),
		pause:     req.Account.OpenAIWS403Backoff(),
	}
}

// Only new handshakes participate. All state is protected by the pool's
// account mutex. The recent timestamps are bounded by the configured count.
type openAIHTTPWSForbidden struct {
	policy    openAIHTTPWSForbiddenPolicy
	recent    []time.Time
	until     time.Time
	lastPause time.Duration
}

func (ap *openAIWSAccountPool) httpWSDialPausedLocked(req openAIWSAcquireRequest, now time.Time) bool {
	state, ok := ap.forbidden[req.httpWSRoute]
	if !ok {
		return false
	}
	if state.policy != req.forbiddenPolicy() {
		delete(ap.forbidden, req.httpWSRoute)
		return false
	}
	return now.Before(state.until)
}

// Return true only when an actual ordinary 403 must end this request's
// dial loop. A 403 wrapping a concurrency rejection retains the 429 budget.
func (ap *openAIWSAccountPool) recordHTTPWSDialLocked(req openAIWSAcquireRequest, err error, now time.Time) bool {
	key := req.httpWSRoute
	if key == ([sha256.Size]byte{}) {
		return false
	}
	policy := req.forbiddenPolicy()
	if policy.threshold == 0 || err == nil {
		delete(ap.forbidden, key)
		return false
	}
	state := ap.forbidden[key]
	if state.policy != policy {
		state = openAIHTTPWSForbidden{policy: policy}
	}
	var dial *openAIWSDialError
	ordinary := errors.As(err, &dial) && dial.StatusCode == http.StatusForbidden &&
		openAIConcurrencyPolicyStatus(req.Account, dial.StatusCode, dial.ResponseBody) != http.StatusTooManyRequests
	if now.Before(state.until) {
		return ordinary // in-flight errors neither extend nor lift a pause
	}
	if !ordinary {
		delete(ap.forbidden, key)
		return false
	}
	for len(state.recent) > 0 && now.Sub(state.recent[0]) > policy.window {
		state.recent = state.recent[1:]
	}
	state.recent = append(state.recent, now)
	reached := len(state.recent) >= policy.threshold
	if reached {
		state.recent = nil
		// Escalate only if a full new burst arrives within one window
		// after the previous pause ends. Sparse failures start over.
		if state.lastPause > 0 && now.Sub(state.until) <= policy.window {
			state.lastPause = min(2*state.lastPause, 8*policy.pause, 10*time.Minute)
		} else {
			state.lastPause = policy.pause
		}
		state.until = now.Add(state.lastPause)
	}
	if ap.forbidden == nil {
		ap.forbidden = make(map[[sha256.Size]byte]openAIHTTPWSForbidden)
	}
	if _, exists := ap.forbidden[key]; !exists && len(ap.forbidden) >= httpWSForbiddenRoutes {
		for k, v := range ap.forbidden {
			if now.Sub(v.until) > v.policy.window && (len(v.recent) == 0 || now.Sub(v.recent[len(v.recent)-1]) > v.policy.window) {
				delete(ap.forbidden, k)
			}
		}
		if len(ap.forbidden) >= httpWSForbiddenRoutes {
			return reached
		}
	}
	ap.forbidden[key] = state
	return reached
}
