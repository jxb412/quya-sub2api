package service

import (
	"context"
	"errors"
	"math"
	"time"
)

var (
	errOpenAIWSDialRate       = errors.New("openai ws account dial rate limited")
	errOpenAIWSDialConcurrent = errors.New("openai ws account handshake concurrency limited")
)

// Each process has one bucket per account, shared across handshake identities,
// proxies and dial sources. ap.mu protects both the bucket and ap.creating.
type openAIWSDialBudget struct {
	tokens   float64
	refilled time.Time
}

// Check without debiting. The caller can still reuse a socket or run out of
// pool capacity. Only a new dial admitted under the same lock spends a token.
func (ap *openAIWSAccountPool) checkDialLocked(req openAIWSAcquireRequest, now time.Time) (time.Duration, error) {
	if ap.httpWSDialPausedLocked(req, now) {
		return 0, errOpenAIHTTPWSForbiddenPause
	}
	if ap.creating >= req.Account.OpenAIWSDialConcurrent() {
		return 0, errOpenAIWSDialConcurrent
	}
	rate := req.Account.OpenAIWSDialRate()
	burst := float64(req.Account.OpenAIWSDialBurst())
	b := &ap.dialBudget
	if b.refilled.IsZero() {
		b.tokens = burst
	} else {
		b.tokens = min(burst, b.tokens+math.Max(0, now.Sub(b.refilled).Seconds())*rate)
	}
	b.refilled = now
	if b.tokens < 1 {
		return time.Duration(math.Ceil((1 - b.tokens) * float64(time.Second) / rate)), errOpenAIWSDialRate
	}
	return 0, nil
}

func (ap *openAIWSAccountPool) beginDialLocked() {
	ap.dialBudget.tokens--
	ap.creating++
}

// A native WS caller has no HTTP fallback. Wake on reuse, dial completion
// or the next token, bounded by the original acquire context.
func waitOpenAIWSDialBudget(ctx context.Context, changed <-chan struct{}, delay time.Duration) error {
	var refill <-chan time.Time
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		refill = timer.C
	}
	select {
	case <-ctx.Done():
	case <-changed:
	case <-refill:
	}
	return ctx.Err()
}
