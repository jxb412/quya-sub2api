package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

type openAIHTTPWSAttemptContextKey struct{}

// Classify the handshake once so fallback and capability caching agree, even
// when a proxy wraps a rate limit in a status such as 400.
type openAIHTTPWSHandshakeAction uint8

const (
	openAIHTTPWSRetryDial openAIHTTPWSHandshakeAction = iota
	openAIHTTPWSPropagateLimit
	openAIHTTPWSBypassUnsupported
)

// Gin survives the handler's account reloads but is scoped to this client request.
const openAIHTTPWSRetryAccountKey = "openai_http_ws_429_http_retry_account_id"

// One generation attempt, shared by nested protocol conversions and retries.
// sent stays latched even during the explicitly authorized single HTTP recovery.
// It prevents generic retries and account failover after a generation write.
type openAIHTTPWSAttempt struct {
	scope             string
	groupID           int64
	clientCtx         context.Context
	sent              atomic.Bool
	used              atomic.Bool
	fallback          atomic.Bool
	replay            *openAIHTTPWSReplay
	handshakeAction   openAIHTTPWSHandshakeAction
	connectionAttempt int
	connectionReused  bool
	responseID        atomic.Value
	terminalEvent     atomic.Value
}

func openAIHTTPWSAttemptFromContext(ctx context.Context) *openAIHTTPWSAttempt {
	if ctx == nil {
		return nil
	}
	attempt, _ := ctx.Value(openAIHTTPWSAttemptContextKey{}).(*openAIHTTPWSAttempt)
	return attempt
}

func explicitOpenAIHTTPWSCtxPool(account *Account) bool {
	if account == nil || !account.IsOpenAI() {
		return false
	}
	key := ""
	if account.IsOpenAIOAuthLike() {
		key = "openai_oauth_responses_websockets_v2_mode"
	} else if account.IsOpenAIApiKey() {
		key = "openai_apikey_responses_websockets_v2_mode"
	}
	mode, _ := account.Extra[key].(string)
	return strings.TrimSpace(strings.ToLower(mode)) == OpenAIWSIngressModeCtxPool
}

func (s *OpenAIGatewayService) withOpenAIHTTPWSPolicy(ctx context.Context, c *gin.Context, account *Account, body []byte, inbound, defaultModel string, forward func(context.Context) (*OpenAIForwardResult, error)) (*OpenAIForwardResult, error) {
	// 2026-11-28: enforce client routing before ctx_pool configuration, protocol
	// conversion or any upstream dispatch. A sync client must not consume a
	// streaming-only account merely because the transport later becomes WS/SSE.
	if inboundErr := openAIInboundProtocolFailover(c, account); inboundErr != nil {
		return nil, inboundErr
	}
	if limitErr := checkOpenAIInputLimit(c, account, body); limitErr != nil {
		rejectOpenAIInputLimit(c, limitErr, inbound, body)
		return nil, limitErr
	}
	// The video bridge owns its HTTP turns and their usage. Never replay the
	// complete session through ctx_pool after it has submitted a turn.
	if inbound == APIProtocolResponses && openaivideo.File(ctx) != nil {
		return forward(ctx)
	}
	// 2026-11-28: this explicit HTTP SSE setting takes precedence over ctx_pool
	// for synchronous API-key requests. Native client WS and streaming clients
	// keep their existing transport; the sync-account restriction above wins.
	eligible, bound := ctx.Value(openAISyncUpstreamStreamContextKey{}).(bool)
	if !bound {
		if c != nil {
			c.Set(openAISyncUpstreamStreamEligibilityKey, nil)
		}
		eligible = shouldForceOpenAISyncUpstreamStream(c, account, body)
		ctx = context.WithValue(ctx, openAISyncUpstreamStreamContextKey{}, eligible)
	}
	if c != nil {
		c.Set(openAISyncUpstreamStreamEligibilityKey, eligible)
	}
	if eligible {
		return forward(ctx)
	}
	if openAIHTTPWSAttemptFromContext(ctx) != nil || GetOpenAIClientTransport(c) != OpenAIClientTransportHTTP || !explicitOpenAIHTTPWSCtxPool(account) || isOpenAIResponsesCompactPath(c) {
		return forward(ctx)
	}
	// The HTTP 429 loop must not open another set of WS connections.
	if c != nil && account.ID > 0 && c.GetInt64(openAIHTTPWSRetryAccountKey) == account.ID && isOpenAIOAuthAccount(account) {
		return forward(ctx)
	}
	// Background jobs require the Responses HTTP submission and its job ID.
	// Never turn one into a foreground response.create by dropping background.
	if inbound == APIProtocolResponses && gjson.GetBytes(body, "background").Type == gjson.True &&
		s.resolveUpstreamProtocolFor(ctx, account, inbound, upstreamRoutingModel(account, body, defaultModel)) == APIProtocolResponses {
		return forward(ctx)
	}
	// Reject contradictory settings before any transport is invoked. A plugin
	// that owns HTTP transport cannot be silently bypassed by a native WS pool.
	reason := ""
	decision := s.getOpenAIWSProtocolResolver().Resolve(account)
	switch {
	case s.cfg == nil || !s.cfg.Gateway.OpenAIWS.ModeRouterV2Enabled:
		reason = "mode_router_v2_disabled"
	case decision.Transport != OpenAIUpstreamTransportResponsesWebsocketV2:
		reason = decision.Reason
	case s.pluginManager != nil && s.pluginManager.ShouldRouteOpenAIOAuth(account):
		reason = "http_transport_plugin_bound"
	case s.resolveUpstreamProtocolFor(ctx, account, inbound, upstreamRoutingModel(account, body, defaultModel)) != APIProtocolResponses:
		reason = "responses_protocol_required"
	}
	if reason != "" {
		message := "ctx_pool requires an enabled Responses WebSocket v2 upstream: " + reason
		if c != nil && !c.Writer.Written() {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "server_error", "code": "ctx_pool_configuration_error", "message": message}})
		}
		return nil, errors.New(message)
	}
	apiKeyID := getAPIKeyIDFromContext(c)
	groupID := getOpenAIGroupIDFromContext(c)
	var userID int64
	if raw, ok := c.Get("api_key"); ok {
		if key, ok := raw.(*APIKey); ok && key != nil {
			userID = key.UserID
		}
	}
	session, _ := resolveOpenAIWSExecutionScope(c, body, apiKeyID)
	if apiKeyID <= 0 {
		// Internal callers without an authenticated key never share connections.
		session = uuid.NewString()
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("http-ws:%d:%d:%d:%s", groupID, userID, apiKeyID, session)))
	attempt := &openAIHTTPWSAttempt{scope: hex.EncodeToString(digest[:]), groupID: groupID}
	if c != nil && c.Request != nil {
		attempt.clientCtx = c.Request.Context()
	}
	ctx = context.WithValue(ctx, openAIHTTPWSAttemptContextKey{}, attempt)
	started := time.Now()
	result, err := forward(ctx)
	if err != nil && attempt.replay.prepare(ctx, c, result) {
		wsElapsed := time.Since(started)
		beginUpstreamResponseModelObservation(c)
		result, err = forward(ctx)
		if result != nil {
			result.Duration += wsElapsed
			if result.FirstTokenMs != nil {
				ms := *result.FirstTokenMs + int(wsElapsed.Milliseconds())
				result.FirstTokenMs = &ms
			}
		}
	}
	if result != nil && attempt.sent.Load() && (attempt.replay == nil || !attempt.replay.used.Load()) {
		result.OpenAIWSMode = true
		if id, _ := attempt.responseID.Load().(string); id != "" {
			result.RequestID = id
			result.ResponseID = id
		}
		if terminal, _ := attempt.terminalEvent.Load().(string); terminal != "" {
			result.UpstreamTerminalEvent = terminal
		}
	}
	// A rejected WS payload never reached the upstream. Spend the handler's
	// normal retry budget rebuilding the full HTTP request. Retrying the same
	// WS body cannot fix the limit, and a bound continuation needs its socket.
	payloadRejected := errors.Is(err, errOpenAIHTTPWSPayload) && !attempt.sent.Load()
	if payloadRejected && c != nil && ctx.Err() == nil && isOpenAIOAuthAccount(account) &&
		eligibleForOpenAIConcurrencyPolicy(openAIRejectionPolicyAccount(ctx, account)) &&
		gjson.GetBytes(body, "previous_response_id").String() == "" {
		message := errOpenAIHTTPWSPayload.Error()
		err = s.newOpenAIAccountFailoverError(account, http.StatusBadGateway, nil, []byte(message), message,
			false, false, upstreamRoutingModel(account, body, defaultModel))
	}
	// A definitive failure frame is distinct from an ambiguous disconnect.
	// Only an undelivered, explicitly rejected turn may use the HTTP retry.
	if isOpenAIUnsentRetryFailure(err) && attempt.sent.Load() && c != nil &&
		!openAIStreamClientOutputStarted(c, false) && gjson.GetBytes(body, "previous_response_id").String() == "" {
		terminal, _ := attempt.terminalEvent.Load().(string)
		if terminal == "response.failed" || terminal == "error" {
			c.Set(openAIHTTPWSRetryAccountKey, account.ID)
			return result, err
		}
	}
	if err != nil && (attempt.fallback.Load() || payloadRejected) && c != nil && isOpenAIOAuthAccount(account) {
		var limit *UpstreamFailoverError
		if errors.As(err, &limit) && limit.IsOpenAIOAuth429Retry() && limit.RetryableOnSameAccount {
			c.Set(openAIHTTPWSRetryAccountKey, account.ID)
		}
	}
	if err != nil && attempt.used.Load() && !attempt.fallback.Load() {
		var failover *UpstreamFailoverError
		if errors.As(err, &failover) {
			// Quota and protected handshake errors retain their original failover policy.
			if isOpenAIOAuthAccount(account) && failover.StatusCode == http.StatusTooManyRequests && !attempt.sent.Load() {
				return result, err
			}
			// 2026-12-02: API Key fallback handshake rejection has not sent a
			// generation either. Let the handler spend its next dispatch slot.
			if openAIOAuth429APIKeyFallbackFromContext(ctx) && !attempt.sent.Load() &&
				(failover.StatusCode == http.StatusTooManyRequests || failover.StatusCode >= 500) {
				return result, err
			}
			// Keep the upstream status/error envelope for normal handler mapping,
			// but prevent replay after dispatch or an adapter validation failure.
			stopped := *failover
			stopped.NextAccountAction = NextAccountStop
			stopped.RetryableOnSameAccount = false
			stopped.SafeToFailoverAfterWrite = false
			err = &stopped
		}
	}
	return result, err
}

func (s *OpenAIGatewayService) Forward(ctx context.Context, c *gin.Context, account *Account, body []byte) (*OpenAIForwardResult, error) {
	account, err := s.bindQuyaConversationProxy(ctx, c, account, body)
	if err != nil {
		return nil, err
	}
	if explicitOpenAIImageRejectionScope(account, body, "") {
		ctx = withOpenAIImageRejectionPolicy(ctx)
		// Buffered SSE has only the Gin context. Limit this hint to this forward
		// so a retry after a model remap makes its own decision.
		if c != nil {
			previous, _ := c.Get(openAIImageRejectionGinKey)
			c.Set(openAIImageRejectionGinKey, true)
			defer c.Set(openAIImageRejectionGinKey, previous)
		}
	}
	result, err := s.withOpenAIHTTPWSPolicy(ctx, c, account, body, APIProtocolResponses, "", func(ctx context.Context) (*OpenAIForwardResult, error) {
		return s.forwardOpenAIPrepared(ctx, c, account, body)
	})
	if err == nil && result != nil {
		s.recordQuyaProxyResponse(ctx, c, account, result.ResponseID)
	}
	return result, err
}

// A binding write after the terminal response cannot justify replaying generation.
func (s *OpenAIGatewayService) recordQuyaProxyResponse(ctx context.Context, c *gin.Context, account *Account, responseID string) {
	if account == nil || account.conversationProxy == nil || account.conversationProxy.scope != QuyaProxyPoolScopeConversation || responseID == "" {
		return
	}
	if err := s.rememberQuyaProxyResponse(ctx, c, account, responseID); err != nil {
		logger.LegacyPrintf("service.openai_gateway", "could not save conversation proxy binding for response account=%d", account.ID)
	}
}

// Decide from the client's original turn, before a transport adds image tools.
// A passive Codex tool catalog or an input image is still an ordinary text turn.
func explicitOpenAIImageRejectionScope(account *Account, body []byte, model string) bool {
	return account != nil && account.Platform == PlatformOpenAI && IsExplicitImageGenerationIntent(openAIResponsesEndpoint, model, body)
}

const openAIImageRejectionGinKey = "openai_image_rejection_policy"

func openAIStreamPolicyAccount(c *gin.Context, account *Account) *Account {
	if c != nil && c.GetBool(openAIImageRejectionGinKey) {
		return accountForOpenAIImageRejectionPolicy(account)
	}
	return account
}

func (s *OpenAIGatewayService) forwardAsChatCompletions(ctx context.Context, c *gin.Context, account *Account, body []byte, promptCacheKey, defaultMappedModel string, tenantIsolated bool) (*OpenAIForwardResult, error) {
	account, err := s.bindQuyaConversationProxy(ctx, c, account, body)
	if err != nil {
		return nil, err
	}
	return s.withOpenAIHTTPWSPolicy(ctx, c, account, body, APIProtocolChatCompletions, defaultMappedModel, func(ctx context.Context) (*OpenAIForwardResult, error) {
		return s.forwardAsChatCompletionsPrepared(ctx, c, account, body, promptCacheKey, defaultMappedModel, tenantIsolated)
	})
}

func (s *OpenAIGatewayService) ForwardAsAnthropic(ctx context.Context, c *gin.Context, account *Account, body []byte, promptCacheKey, defaultMappedModel string) (*OpenAIForwardResult, error) {
	account, err := s.bindQuyaConversationProxy(ctx, c, account, body)
	if err != nil {
		return nil, err
	}
	return s.withOpenAIHTTPWSPolicy(ctx, c, account, body, APIProtocolAnthropic, defaultMappedModel, func(ctx context.Context) (*OpenAIForwardResult, error) {
		return s.forwardAsAnthropicPrepared(ctx, c, account, body, promptCacheKey, defaultMappedModel)
	})
}

// Each acquire uses the account budget. Ordinary HTTP fallback is pre-dispatch.
// A sent request needs a separately authorized, single-use replay.
func (s *OpenAIGatewayService) connectOpenAIHTTPWSPool(req *http.Request, proxyURL string, account *Account, attempt *openAIHTTPWSAttempt) (*http.Response, bool, error) {
	if attempt.sent.Load() {
		if replay := attempt.replay; replay != nil && replay.pending.CompareAndSwap(true, false) {
			response, err := s.replayOpenAIHTTPWS(req, proxyURL, account, replay)
			return response, true, err
		}
		return nil, true, errors.New("ctx_pool generation already dispatched; refusing to replay")
	}
	if attempt.clientCtx != nil && attempt.clientCtx.Err() != nil {
		return nil, true, attempt.clientCtx.Err()
	}
	if attempt.fallback.Load() {
		return nil, false, nil
	}
	maxConnectionAttempts := 1 + account.OpenAIWSConnectRetryCount()
	apiKeyFallback := openAIOAuth429APIKeyFallbackFromContext(req.Context())
	if apiKeyFallback {
		maxConnectionAttempts = 1
	}
	reason := "ws_connection_exhausted"
	attempts := 0
	for i := 0; i < maxConnectionAttempts; i++ {
		attempt.connectionAttempt = i + 1
		resp, err := s.doOpenAIHTTPWSPool(req, proxyURL, account)
		attempts++
		// Keep 429/5xx rejection within the handler's two-account budget.
		// Only a connection failure before dispatch may use the HTTP transport.
		if apiKeyFallback && resp != nil && resp.StatusCode >= 400 && !attempt.sent.Load() {
			return resp, true, err
		}
		if resp != nil && attempt.handshakeAction == openAIHTTPWSPropagateLimit && !attempt.sent.Load() {
			// A quota, model or metered rejection is not a transient dial failure.
			return resp, true, err
		}
		if attempt.sent.Load() {
			openAIHTTPWSLogger(req.Context(), account.ID).Info("[OpenAI ctx_pool] upstream=websocket",
				zap.Int("connection_attempt", i+1), zap.Bool("connection_reused", attempt.connectionReused),
				zap.Bool("write_ok", err == nil))
			return resp, true, err
		}
		var connectErr *openAIHTTPWSConnectError
		if err != nil && !errors.As(err, &connectErr) {
			return resp, true, err
		}
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		if req.Context().Err() != nil {
			return nil, true, req.Context().Err()
		}
		if attempt.clientCtx != nil && attempt.clientCtx.Err() != nil {
			return nil, true, attempt.clientCtx.Err()
		}
		switch {
		case errors.Is(err, errOpenAIHTTPWSForbiddenThreshold):
			reason = "ws_403_threshold"
		case errors.Is(err, errOpenAIHTTPWSForbiddenPause):
			reason = "ws_403_backoff"
			attempts--
		case errors.Is(err, errOpenAIWSDialRate):
			reason = "ws_dial_rate_limited"
			attempts--
		case errors.Is(err, errOpenAIWSDialConcurrent):
			reason = "ws_dial_concurrency_limited"
			attempts--
		case errors.Is(err, errOpenAIWSUnsupportedCached):
			reason = "ws_unsupported_cached"
			attempts--
		case errors.Is(err, errOpenAIWSConnQueueFull):
			reason = "ws_pool_busy"
		case resp != nil && attempt.handshakeAction == openAIHTTPWSBypassUnsupported:
			reason = "ws_unsupported"
		default:
			continue
		}
		break
	}
	attempt.fallback.Store(true)
	openAIHTTPWSLogger(req.Context(), account.ID).Warn("[OpenAI ctx_pool] upstream=http fallback="+reason,
		zap.String("fallback", reason), zap.Int("attempts", attempts),
		zap.Int64("timeout_ms", account.OpenAIWSConnectTimeout().Milliseconds()))
	return nil, false, nil
}
