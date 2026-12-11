package service

import (
	"context"
	"errors"
	"net/http"
	"slices"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
)

// A bound proxy exists only on a request-local Account copy. The saved proxy
// stays available for background work such as OAuth token refresh.
type quyaConversationProxy struct {
	url, scope, identity string
}

type quyaProxyBoundContextKey struct{}

func WithQuyaProxyPoolBound(ctx context.Context) context.Context {
	return context.WithValue(ctx, quyaProxyBoundContextKey{}, true)
}

func QuyaProxyPoolBound(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	bound, _ := ctx.Value(quyaProxyBoundContextKey{}).(bool)
	return bound
}

func quyaConversationProxyUnavailable() *UpstreamFailoverError {
	return &UpstreamFailoverError{
		StatusCode: http.StatusServiceUnavailable, ClientStatusCode: http.StatusServiceUnavailable,
		Stage: GatewayFailureStageRequestCompatibility, Scope: GatewayFailureScopeRequest,
		Reason: "conversation_proxy_unavailable", ClientMessage: "Conversation proxy unavailable",
		NextAccountAction: NextAccountStop, RequestScopedTransient: true,
	}
}

func (s *OpenAIGatewayService) bindQuyaConversationProxy(ctx context.Context, c *gin.Context, account *Account, body []byte) (*Account, error) {
	if account == nil || account.conversationProxy != nil {
		return account, nil
	}
	pool, err := ReadQuyaProxyPool(account)
	if err != nil {
		return nil, quyaConversationProxyUnavailable()
	}
	if pool == nil {
		return account, nil
	}
	identity, _, err := s.quyaProxyIdentityForTurn(ctx, c, account.ID, body, pool.Scope)
	if err != nil {
		return nil, quyaConversationProxyUnavailable()
	}
	return s.bindQuyaProxyIdentity(ctx, account, pool, identity)
}

// A Responses continuation can omit all identifiers from the opening turn.
// Require a known authenticated parent when one is named. The bool separates
// known identities from unlabelled frames that can inherit a live connection.
func (s *OpenAIGatewayService) quyaProxyIdentityForTurn(ctx context.Context, c *gin.Context, accountID int64, body []byte, scope string) (string, bool, error) {
	identity, explicit, err := quyaProxyRequestIdentity(c, body, scope)
	if err != nil || explicit || scope != QuyaProxyPoolScopeConversation {
		return identity, explicit, err
	}
	parent := openAIRequestPayloadView(body).Get("previous_response_id")
	if parent.Str == "" {
		return identity, false, nil
	}
	if !openAIResponseIDPattern.MatchString(parent.Str) {
		return "", false, quyaConversationProxyUnavailable()
	}
	store, ok := s.cache.(QuyaProxyResponseStore)
	if !ok {
		return "", false, quyaConversationProxyUnavailable()
	}
	readCtx, cancel := withOpenAIWSStateStoreRedisTimeout(ctx)
	defer cancel()
	stored, err := store.GetQuyaProxyResponseIdentity(readCtx, accountID, getAPIKeyIDFromContext(c), parent.Str)
	if err != nil {
		return "", false, err
	}
	if stored == "" {
		return "", false, quyaConversationProxyUnavailable()
	}
	return stored, true, nil
}

func (s *OpenAIGatewayService) rememberQuyaProxyResponse(ctx context.Context, c *gin.Context, account *Account, responseID string) error {
	if account == nil || account.conversationProxy == nil || account.conversationProxy.scope != QuyaProxyPoolScopeConversation || !openAIResponseIDPattern.MatchString(responseID) {
		return nil
	}
	store, ok := s.cache.(QuyaProxyResponseStore)
	if !ok {
		return quyaConversationProxyUnavailable()
	}
	// The caller can close an SSE stream as soon as the terminal event arrives.
	// Finishing the short write must not depend on that connection staying open.
	if ctx != nil {
		ctx = context.WithoutCancel(ctx)
	}
	writeCtx, cancel := withOpenAIWSStateStoreRedisTimeout(ctx)
	defer cancel()
	return store.SetQuyaProxyResponseIdentity(writeCtx, account.ID, getAPIKeyIDFromContext(c), responseID, account.conversationProxy.identity)
}

func (s *OpenAIGatewayService) bindQuyaProxyIdentity(ctx context.Context, account *Account, pool *QuyaProxyPoolConfig, identity string) (*Account, error) {
	binder, ok := s.cache.(QuyaProxyPoolBinder)
	if !ok {
		return nil, quyaConversationProxyUnavailable()
	}
	selected, err := binder.BindQuyaProxy(ctx, account.ID, pool.Scope, pool.Selection, identity, pool.URLs)
	if err != nil || !slices.Contains(pool.URLs, selected) {
		return nil, quyaConversationProxyUnavailable()
	}
	bound := *account
	bound.conversationProxy = &quyaConversationProxy{url: selected, scope: pool.Scope, identity: identity}
	return &bound, nil
}

// A live WebSocket can inherit its opening identity on delta-only turns.
// A client switching to another explicit identity needs a new connection.
func (s *OpenAIGatewayService) checkQuyaWebSocketIdentity(ctx context.Context, account *Account, c *gin.Context, body []byte) error {
	binding := account.conversationProxy
	if binding == nil {
		return nil
	}
	next, known, err := s.quyaProxyIdentityForTurn(ctx, c, account.ID, body, binding.scope)
	if err != nil {
		return errors.New("conversation proxy identity unavailable")
	}
	if !known || next == binding.identity {
		return nil
	}
	return NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "open a new websocket for a different proxy binding identity", nil)
}

func stripQuyaProxyIdentityHeaders(headers http.Header) {
	deleteOpenAIHeaderEqualFold(headers, "X-Quya-Device-ID")
	deleteOpenAIHeaderEqualFold(headers, "X-Quya-Conversation-ID")
}
