package handler

import (
	"context"
	"errors"
	"net/http"
	"time"

	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

var errOpenAIOAuthRetryAuditBlocked = errors.New("openai oauth retry rejected by security audit")

// 2026-12-02: an opt-in OAuth 429 fallback stays request-local. Once armed,
// only the scheduler's eligible API-key accounts may follow; each gets one
// attempt and the whole API-key phase gets at most two attempts. Never let an
// API-key pool's own retry setting reopen this budget or return to OAuth.
type openAIOAuth429AccountPolicyState struct {
	apiKeyOnly     bool
	apiKeyPhase    bool
	apiKeyAttempts int
	attemptedIDs   map[int64]struct{}
	lastFailure    *service.UpstreamFailoverError
}

func (s *openAIOAuth429AccountPolicyState) selectionContext(ctx context.Context) context.Context {
	if s != nil && s.apiKeyOnly {
		s.apiKeyPhase = true
	}
	return service.WithOpenAIOAuth429APIKeyFallback(ctx, s != nil && s.apiKeyOnly)
}

func (s *openAIOAuth429AccountPolicyState) observe(account *service.Account, failure *service.UpstreamFailoverError) {
	if s == nil || failure == nil {
		return
	}
	s.lastFailure = failure
	if failure.StatusCode == http.StatusTooManyRequests && account.OpenAIOAuth429APIKeyFallbackEnabled() {
		s.apiKeyOnly = true
	}
}

func (s *openAIOAuth429AccountPolicyState) beginAttempt(account *service.Account) *service.UpstreamFailoverError {
	if s == nil || !s.apiKeyPhase {
		return nil
	}
	_, repeated := s.attemptedIDs[account.ID]
	if !account.IsOpenAIApiKey() || repeated || s.apiKeyAttempts >= 2 {
		failure := s.boundFailure(s.lastFailure)
		failure.NextAccountAction = service.NextAccountStop
		failure.Stage = service.GatewayFailureStageRequestCompatibility
		failure.Scope = service.GatewayFailureScopeRequest
		return failure
	}
	if s.attemptedIDs == nil {
		s.attemptedIDs = make(map[int64]struct{})
	}
	s.attemptedIDs[account.ID] = struct{}{}
	s.apiKeyAttempts++
	return nil
}

func (s *openAIOAuth429AccountPolicyState) isAPIKeyAttempt(account *service.Account) bool {
	return s != nil && s.apiKeyPhase && account != nil && account.IsOpenAIApiKey()
}

func (s *openAIOAuth429AccountPolicyState) boundFailure(failure *service.UpstreamFailoverError) *service.UpstreamFailoverError {
	if failure == nil {
		failure = &service.UpstreamFailoverError{StatusCode: http.StatusTooManyRequests}
	}
	bounded := *failure
	bounded.RetryableOnSameAccount = false
	if s.apiKeyAttempts >= 2 {
		bounded.NextAccountAction = service.NextAccountStop
	}
	return &bounded
}

type openAIOAuth429RetryOptions struct {
	ctx                     context.Context
	groupID                 *int64
	platform                string
	model                   string
	requireCompact          bool
	capability              service.OpenAIEndpointCapability
	requiredImageCapability service.OpenAIImagesCapability
	completedSwitches       int
	failoverState           *service.OpenAIOAuth429FailoverState
	accountPolicy           *openAIOAuth429AccountPolicyState
	canReplay               func(*service.UpstreamFailoverError) bool
	audit                   func(*service.Account) (bool, error)
	log                     *zap.Logger
}

// forwardWithOpenAIOAuth429Retries runs inside the caller's account-slot scope.
// 2026-12-02: ordinary OpenAI OAuth 429 uses the account's bounded retry count
// (default three), 500 ms apart,
// on the same account. A quota signal, changed admission, partial result,
// semantic client output or cancellation never enters this replay path.
func (h *OpenAIGatewayHandler) forwardWithOpenAIOAuth429Retries(
	c *gin.Context, account **service.Account, opts openAIOAuth429RetryOptions,
	forward func(*service.Account) (*service.OpenAIForwardResult, error),
) (*service.OpenAIForwardResult, error) {
	for retries := 0; ; {
		if failure := opts.accountPolicy.beginAttempt(*account); failure != nil {
			return nil, failure
		}
		result, err := forward(*account)
		var failoverErr *service.UpstreamFailoverError
		if !errors.As(err, &failoverErr) {
			return result, err
		}
		h.gatewayService.ObserveOpenAIOAuth429Failover(*account, failoverErr.StatusCode, opts.completedSwitches, opts.failoverState)
		opts.accountPolicy.observe(*account, failoverErr)
		if opts.accountPolicy.isAPIKeyAttempt(*account) {
			return result, opts.accountPolicy.boundFailure(failoverErr)
		}
		if retries > 0 && !failoverErr.IsOpenAIOAuth429Retry() {
			// A later 5xx must not fall back into the generic pool loop and
			// restart this account's already-entered OAuth retry policy.
			bounded := *failoverErr
			bounded.RetryableOnSameAccount = false
			return result, &bounded
		}
		if openAIForwardResultPreventsReplay(result) || !failoverErr.IsOpenAIOAuth429Retry() ||
			!failoverErr.ShouldRetryNextAccount() || !failoverErr.RetryableOnSameAccount ||
			!openAIRequestAllowsFailoverReplay(c) || !opts.canReplay(failoverErr) {
			return result, err
		}
		if retries >= (*account).OpenAIOAuth429RetryLimit() {
			h.gatewayService.RecordOpenAIOAuth429RetriesExhausted(*account, failoverErr)
			return result, err
		}
		if !waitOpenAIOAuth429Retry(opts.ctx) || !openAIRequestAllowsFailoverReplay(c) {
			return result, err
		}
		latest := h.gatewayService.RecheckOpenAIOAuth429RetryAccount(opts.ctx, *account, opts.groupID,
			opts.platform, opts.model, opts.requireCompact, opts.capability, service.OpenAIUpstreamTransportAny, opts.requiredImageCapability)
		if latest == nil {
			return result, err
		}
		// A live admin change can reduce/disable retries during the delay.
		if retries >= latest.OpenAIOAuth429RetryLimit() {
			return result, err
		}
		if opts.audit != nil {
			allowed, auditErr := opts.audit(latest)
			if auditErr != nil {
				return nil, auditErr
			}
			if !allowed {
				return result, err
			}
		}
		if !openAIRequestAllowsFailoverReplay(c) || !opts.canReplay(failoverErr) {
			return result, err
		}
		*account = latest
		setOpsSelectedAccount(c, latest.ID, latest.Platform)
		retries++
		if opts.log != nil {
			opts.log.Warn("openai.oauth429_same_account_retry", zap.Int64("account_id", latest.ID),
				zap.Int("retry_count", retries), zap.Int("retry_limit", latest.OpenAIOAuth429RetryLimit()), zap.Duration("retry_delay", sameAccountRetryDelay))
		}
	}
}

func waitOpenAIOAuth429Retry(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	timer := time.NewTimer(sameAccountRetryDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}

func (h *OpenAIGatewayHandler) openAIOAuthRetryAudit(c *gin.Context, log *zap.Logger, apiKey *service.APIKey,
	subject middleware2.AuthSubject, protocol, model string, body []byte,
) func(*service.Account) (bool, error) {
	return func(account *service.Account) (bool, error) {
		bindContentModerationAccountScope(c, account)
		decision := h.checkSecurityAudit(c, log, apiKey, subject, protocol, model, body)
		if securityAuditAccountPlanPending(decision) {
			return false, nil
		}
		if decision == nil || decision.AllowNextStage {
			decision = checkSelectedAccountModeration(c, account.ID)
		}
		if decision != nil && !decision.AllowNextStage {
			if protocol == service.ContentModerationProtocolAnthropicMessages {
				h.anthropicSecurityAuditError(c, decision)
			} else {
				h.openAISecurityAuditError(c, decision)
			}
			return false, errOpenAIOAuthRetryAuditBlocked
		}
		return true, nil
	}
}

// ForwardAsAnthropic can return routing/timing metadata for a pre-content
// failure. That empty result must retain the existing keepalive-only failover
// behavior; measured usage or media must never be discarded by replay.
func openAIForwardResultPreventsReplay(result *service.OpenAIForwardResult) bool {
	if result == nil {
		return false
	}
	u := result.Usage
	return result.ClientDisconnect || result.ImageCount > 0 || result.VideoCount > 0 ||
		result.WebSearchCalls > 0 || result.SearchCount > 0 || result.AudioUsage != nil ||
		u.InputTokens > 0 || u.OutputTokens > 0 || u.CacheReadInputTokens > 0 ||
		u.CacheCreationInputTokens > 0 || u.CacheCreation5mTokens > 0 || u.CacheCreation1hTokens > 0 ||
		u.CacheCreation30mInputTokens > 0 || u.CacheCreation12hInputTokens > 0 ||
		u.ImageInputTokens > 0 || u.ImageOutputTokens > 0 || u.ImageCacheReadTokens > 0
}
