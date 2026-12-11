package service

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type quyaParentTestCache struct {
	livePoolTestCache
	parent, identity string
	readErr          error
}

func (c *quyaParentTestCache) SetQuyaProxyResponseIdentity(ctx context.Context, _, _ int64, id, identity string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.parent, c.identity = id, identity
	return nil
}

func (c *quyaParentTestCache) GetQuyaProxyResponseIdentity(_ context.Context, _, _ int64, id string) (string, error) {
	if id != c.parent {
		return "", c.readErr
	}
	return c.identity, c.readErr
}

func TestQuyaProxyPoolPreviousResponseInheritsOpeningTurn(t *testing.T) {
	cache := &quyaParentTestCache{}
	svc := &OpenAIGatewayService{cache: cache}
	account := quyaPoolTestAccount(map[string]any{"enabled": true, "scope": "conversation", "urls": []string{"https://proxy-a:443"}})
	account.ID = 42
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	c.Set("api_key", &APIKey{ID: 7})
	ctx := t.Context()
	parent := []byte(`{"previous_response_id":"resp_first"}`)
	for _, thread := range []string{"explicit-thread", ""} {
		c.Request.Header.Set("X-Quya-Conversation-ID", thread)
		initial, err := svc.bindQuyaConversationProxy(ctx, c, account, nil)
		require.NoError(t, err)
		closed, cancel := context.WithCancel(ctx)
		cancel()
		require.NoError(t, svc.rememberQuyaProxyResponse(closed, c, initial, "resp_first"))
		c.Request.Header.Del("X-Quya-Conversation-ID")
		next, err := svc.bindQuyaConversationProxy(ctx, c, account, parent)
		require.NoError(t, err)
		require.Equal(t, initial.conversationProxy.identity, next.conversationProxy.identity)
		require.NoError(t, svc.checkQuyaWebSocketIdentity(ctx, initial, c, []byte(`{"type":"response.create","response":{"previous_response_id":"resp_first"}}`)))
		require.NoError(t, svc.checkQuyaWebSocketIdentity(ctx, initial, c, []byte(`{"type":"response.create"}`)))
		_, err = svc.bindQuyaConversationProxy(ctx, c, account, []byte(`{"previous_response_id":"resp_unknown"}`))
		require.Error(t, err)
		require.Error(t, svc.checkQuyaWebSocketIdentity(ctx, initial, c, []byte(`{"previous_response_id":"resp_expired"}`)))
	}
	cache.readErr = errors.New("Redis offline")
	_, err := svc.bindQuyaConversationProxy(ctx, c, account, parent)
	require.Error(t, err)
	// A supplied stable identity has priority; Redis lookup of a parent is
	// needed only for unlabelled continuation. Binding still goes via Redis.
	c.Request.Header.Set("X-Quya-Conversation-ID", "new-explicit")
	explicit, err := svc.bindQuyaConversationProxy(ctx, c, account, parent)
	require.NoError(t, err)
	cache.readErr = nil
	c.Request.Header.Del("X-Quya-Conversation-ID")
	require.Error(t, svc.checkQuyaWebSocketIdentity(ctx, explicit, c, parent))
}

func TestQuyaProxyPoolIdentity(t *testing.T) {
	identity := func(scope string, keyID int64, headers map[string]string, body string) string {
		t.Helper()
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
		c.Set("api_key", &APIKey{ID: keyID})
		for name, value := range headers {
			c.Request.Header.Set(name, value)
		}
		got, err := QuyaProxyPoolIdentity(c, []byte(body), scope)
		require.NoError(t, err)
		return got
	}
	device := identity("device", 7, map[string]string{"X-Quya-Device-ID": "installation"}, "")
	conversation := identity("conversation", 7, map[string]string{"X-Quya-Conversation-ID": "thread"}, "")
	// Claude, Codex, native Responses objects and nested WS frames must read
	// inbound IDs consistently even if the overlapping fields disagree.
	for _, tc := range []struct {
		scope, body, want string
	}{
		{"device", `{"client_metadata":{"x-codex-installation-id":"installation","thread_id":"other"}}`, device},
		{"device", `{"metadata":{"user_id":"{\"device_id\":\"installation\",\"session_id\":\"thread\"}"}}`, device},
		{"conversation", `{"metadata":{"user_id":"{\"device_id\":\"installation\",\"session_id\":\"thread\"}"}}`, conversation},
		{"conversation", `{"type":"response.create","response":{"conversation":{"id":"thread"},"prompt_cache_key":"other"}}`, conversation},
		{"conversation", `{"conversation":"thread"}`, conversation},
		{"conversation", `{"client_metadata":{"thread_id":"thread"}}`, conversation},
		{"conversation", `{"prompt_cache_key":"thread"}`, conversation},
	} {
		require.Equal(t, tc.want, identity(tc.scope, 7, nil, tc.body))
	}
	require.Equal(t, device, identity("device", 7, map[string]string{"X-Codex-Installation-ID": "installation", "Session_ID": "other-thread"}, ""))
	require.Equal(t, conversation, identity("conversation", 7, map[string]string{"X-Claude-Code-Session-ID": "thread"}, ""))
	require.Equal(t, conversation, identity("conversation", 7, map[string]string{"X-Quya-Conversation-ID": "thread", "Session_ID": "other"}, `{"conversation":"other"}`))
	require.NotEqual(t, device, identity("device", 8, map[string]string{"X-Quya-Device-ID": "installation"}, ""))
	require.NotEqual(t, device, identity("device", 7, map[string]string{"X-Quya-Device-ID": "other"}, ""))
	require.NotEqual(t, conversation, identity("conversation", 7, map[string]string{"X-Quya-Conversation-ID": "other"}, ""))
	for _, scope := range []string{"device", "conversation"} {
		fallback := identity(scope, 7, nil, "")
		require.Equal(t, fallback, identity(scope, 7, map[string]string{"X-Client-Request-ID": "per-turn"}, `{"previous_response_id":"resp_another","input":"private"}`))
		require.NotEqual(t, fallback, identity(scope, 8, nil, ""))
	}
	_, err := QuyaProxyPoolIdentity(nil, nil, "device")
	require.Error(t, err)
}
