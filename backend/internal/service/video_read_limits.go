package service

import (
	"context"
	"errors"
)

var (
	ErrVideoReadUserRPM           = errors.New("video analysis rate limit exceeded")
	ErrVideoReadUserBusy          = errors.New("member video analysis concurrency limit reached")
	ErrVideoReadAccountBusy       = errors.New("account video analysis concurrency limit reached")
	ErrVideoReadLimitsUnavailable = errors.New("video analysis limits unavailable")
)

// VideoReadLimitStore extends the shared gateway cache without changing the
// requirements for gateways that do not handle video requests.
type VideoReadLimitStore interface {
	AcquireVideoReadUser(ctx context.Context, userID int64, concurrency, rpm int) (func(), error)
	AcquireVideoReadAccount(ctx context.Context, accountID int64, concurrency int) (func(), error)
}

func (s *OpenAIGatewayService) videoReadLimitStore() VideoReadLimitStore {
	if s == nil {
		return nil
	}
	store, _ := s.cache.(VideoReadLimitStore)
	return store
}

// AcquireVideoReadUser runs once per client analysis, outside account selection
// and retries. Returning a slot does not refund a minute-window admission.
func (s *OpenAIGatewayService) AcquireVideoReadUser(ctx context.Context, userID int64, p VideoReadPolicy) (func(), error) {
	store := s.videoReadLimitStore()
	concurrency, rpm := p.UserLimits(userID)
	if store == nil || userID <= 0 || concurrency < 1 || rpm < 1 {
		return nil, ErrVideoReadLimitsUnavailable
	}
	return store.AcquireVideoReadUser(ctx, userID, concurrency, rpm)
}

// AcquireVideoReadAccount holds a slot through upload, frame extraction and
// inference, including retries on the same OAuth account.
func (s *OpenAIGatewayService) AcquireVideoReadAccount(ctx context.Context, accountID int64, p VideoReadPolicy) (func(), error) {
	store := s.videoReadLimitStore()
	if store == nil || accountID <= 0 || p.OAuthConcurrency < 1 {
		return nil, ErrVideoReadLimitsUnavailable
	}
	return store.AcquireVideoReadAccount(ctx, accountID, p.OAuthConcurrency)
}
