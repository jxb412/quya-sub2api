package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// QuyaProxyPoolBinder assigns an upstream account's proxy atomically across
// gateway instances. An enabled pool must not fall back to a direct connection.
type QuyaProxyPoolBinder interface {
	BindQuyaProxy(ctx context.Context, accountID int64, scope, selection, identity string, urls []string) (string, error)
}

// QuyaProxyResponseStore maps a completed public response ID to the opaque
// proxy binding of its authenticated caller and selected upstream account.
type QuyaProxyResponseStore interface {
	GetQuyaProxyResponseIdentity(ctx context.Context, accountID, apiKeyID int64, responseID string) (string, error)
	SetQuyaProxyResponseIdentity(ctx context.Context, accountID, apiKeyID int64, responseID, identity string) error
}

// QuyaProxyPoolIdentity reads the authenticated inbound request before any
// provider-specific header or body rewriting. Native client identifiers and
// their explicit Quya equivalents share the same namespace.
func QuyaProxyPoolIdentity(c *gin.Context, body []byte, scope string) (string, error) {
	identity, _, err := quyaProxyRequestIdentity(c, body, scope)
	return identity, err
}

func quyaProxyRequestIdentity(c *gin.Context, body []byte, scope string) (string, bool, error) {
	keyID := getAPIKeyIDFromContext(c)
	if keyID <= 0 || c.Request == nil {
		return "", false, errors.New("proxy pool requires an authenticated request")
	}
	var id string
	switch scope {
	case QuyaProxyPoolScopeDevice:
		id = quyaProxyHeaderID(c, "X-Quya-Device-ID", "X-Codex-Installation-ID", "X-Device-ID", "Installation-ID", "Installation_ID")
	case QuyaProxyPoolScopeConversation:
		id = quyaProxyHeaderID(c, "X-Quya-Conversation-ID", "X-Conversation-ID", "Conversation-ID", "Conversation_ID", "Thread-ID", "Thread_ID")
		if id == "" {
			id = ExtractClientSessionID(c)
		}
	default:
		return "", false, errors.New("invalid proxy pool binding scope")
	}
	if id == "" && len(body) > 0 {
		id = quyaProxyBodyID(body, scope)
	}
	// Clients without a stable ID share one binding per authenticated API key
	// and scope. A request ID, previous_response_id, source IP or user agent
	// cannot identify a device/conversation reliably across turns.
	hash := sha256.Sum256([]byte("quya:proxy-identity:v1\x00" + strconv.FormatInt(keyID, 10) + "\x00" + scope + "\x00" + id))
	return hex.EncodeToString(hash[:]), id != "", nil
}

func quyaProxyHeaderID(c *gin.Context, names ...string) string {
	for _, name := range names {
		if id := sanitizeSessionID(c.GetHeader(name)); id != "" {
			return id
		}
	}
	return ""
}

func quyaProxyJSONID(value gjson.Result) string {
	if value.Type != gjson.String {
		return ""
	}
	return sanitizeSessionID(value.Str)
}

func quyaProxyBodyID(body []byte, scope string) string {
	// Scan the root once for these fields rather than scanning large messages,
	// image and tool payloads once per candidate.
	var metadata, clientMetadata, conversation, deviceID, threadID, sessionID, conversationID, cacheKey gjson.Result
	openAIRequestPayloadView(body).ForEach(func(k, v gjson.Result) bool {
		switch k.Str {
		case "metadata":
			metadata = v
		case "client_metadata":
			clientMetadata = v
		case "conversation":
			conversation = v
		case "device_id":
			deviceID = v
		case "thread_id":
			threadID = v
		case "session_id":
			sessionID = v
		case "conversation_id":
			conversationID = v
		case "prompt_cache_key":
			cacheKey = v
		}
		return true
	})
	var candidates []gjson.Result
	if scope == QuyaProxyPoolScopeDevice {
		candidates = []gjson.Result{deviceID, clientMetadata.Get("x-codex-installation-id"), clientMetadata.Get("installation_id"), clientMetadata.Get("device_id"), metadata.Get("device_id"), metadata.Get("installation_id")}
	} else {
		candidates = []gjson.Result{conversation, conversation.Get("id"), conversationID, threadID, sessionID, clientMetadata.Get("thread_id"), clientMetadata.Get("session_id"), metadata.Get("conversation_id"), metadata.Get("thread_id"), metadata.Get("session_id")}
	}
	for _, v := range candidates {
		if id := quyaProxyJSONID(v); id != "" {
			return id
		}
	}
	if user := metadata.Get("user_id"); user.Type == gjson.String && len(user.Str) <= 4096 {
		if parsed := ParseMetadataUserID(user.Str); parsed != nil {
			id := parsed.SessionID
			if scope == QuyaProxyPoolScopeDevice {
				id = parsed.DeviceID
			}
			if id = sanitizeSessionID(id); id != "" {
				return id
			}
		}
	}
	if scope == QuyaProxyPoolScopeConversation {
		return quyaProxyJSONID(cacheKey)
	}
	return ""
}
