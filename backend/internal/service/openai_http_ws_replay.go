package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync/atomic"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// This optional recovery is separate from ordinary pre-dispatch fallback.
// The WS server may have received the frame even when no reply arrived.
type openAIHTTPWSReplay struct {
	original     *http.Request
	clientCtx    context.Context
	accountID    int64
	proxyURL     string
	disconnected atomic.Bool
	used         atomic.Bool
	pending      atomic.Bool
}

func openAIHTTPWSReplayable(body []byte) bool {
	doc := gjson.ParseBytes(body)
	// An omitted store flag can mean persistent storage. Ambiguous JSON keys
	// can also be interpreted differently by the WS and HTTP decoders.
	if doc.Get("store").Type != gjson.False || hasDuplicateJSONObjectKeys(doc) || hasDuplicateJSONObjectKeys(doc.Get("metadata")) {
		return false
	}
	for _, key := range []string{"previous_response_id", "conversation", "metadata.previous_response_id", "metadata.conversation", "stream_id"} {
		if doc.Get(key).Type != gjson.Null {
			return false
		}
	}
	if value := doc.Get("background"); value.Type != gjson.Null && value.Type != gjson.False {
		return false
	}
	return openAIHTTPWSReplayableTools(doc.Get("tools"))
}

func openAIHTTPWSReplayableTools(tools gjson.Result) bool {
	if tools.Type == gjson.Null {
		return true
	}
	if !tools.IsArray() {
		return false
	}
	for _, tool := range tools.Array() {
		if !tool.IsObject() || hasDuplicateJSONObjectKeys(tool) {
			return false
		}
		switch tool.Get("type").String() {
		case "function", "custom", "web_search", "web_search_preview", "file_search":
		case "namespace":
			if !openAIHTTPWSReplayableTools(tool.Get("tools")) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// Only setup metadata may precede a recoverable disconnect. Stop at the
// first other event, even if the downstream parser has not flushed it yet.
func openAIHTTPWSSetupEvent(kind string, event, response gjson.Result) bool {
	if kind != "response.created" && kind != "response.in_progress" {
		return false
	}
	if event.Get("usage").Type != gjson.Null || response.Get("usage").Type != gjson.Null {
		return false
	}
	output := response.Get("output")
	return output.Type == gjson.Null || (output.IsArray() && len(output.Array()) == 0)
}

func (r *openAIHTTPWSReplay) transportFailure(ctx context.Context, err error) {
	if r == nil || ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return
	}
	switch coderws.CloseStatus(err) {
	case coderws.StatusNormalClosure, coderws.StatusGoingAway, coderws.StatusNoStatusRcvd, coderws.StatusAbnormalClosure, coderws.StatusInternalError:
	case -1:
		if !isOpenAIWSClientDisconnectError(err) && !isOpenAIUpstreamConnectionResetError(err) && !errors.Is(err, io.ErrClosedPipe) {
			return
		}
	default:
		return
	}
	r.disconnected.Store(true)
}

func (r *openAIHTTPWSReplay) prepare(ctx context.Context, c *gin.Context, result *OpenAIForwardResult) bool {
	if r == nil || !r.disconnected.Load() || ctx.Err() != nil || c == nil || c.Writer == nil ||
		c.Request == nil || c.Request.Context().Err() != nil || IsResponseCommitted(c) || openAIStreamClientOutputStarted(c, false) {
		return false
	}
	if result != nil && (result.FirstTokenMs != nil || result.ClientDisconnect || result.UpstreamTerminalEvent != "" ||
		result.ImageCount > 0 || result.VideoCount > 0 || result.WebSearchCalls > 0 || result.SearchCount > 0 || result.AudioUsage != nil ||
		openAIStreamResetHasBillableResult(&openaiStreamingResult{usage: &result.Usage})) {
		return false
	}
	if !r.used.CompareAndSwap(false, true) {
		return false
	}
	r.clientCtx = c.Request.Context()
	r.pending.Store(true)
	return true
}

// Reuse the exact HTTP request built for the original WS turn. Only its
// context is replaced since the previous stream's context has been closed.
func (s *OpenAIGatewayService) replayOpenAIHTTPWS(next *http.Request, proxyURL string, account *Account, r *openAIHTTPWSReplay) (*http.Response, error) {
	if next.Body != nil {
		_ = next.Body.Close()
	}
	if account.ID != r.accountID || proxyURL != r.proxyURL || !account.OpenAIWSHTTPReplayEnabled() ||
		next.URL.String() != r.original.URL.String() || next.Method != r.original.Method {
		return nil, errors.New("ctx_pool HTTP recovery target changed")
	}
	if err := next.Context().Err(); err != nil {
		return nil, err
	}
	req := r.original.Clone(next.Context())
	body, err := req.GetBody()
	if err != nil {
		return nil, err
	}
	req.Body = body
	if account.IsOpenAIApiKey() {
		return doOpenAIAPIKeyHTTP(req, account, s.settingService, func(wire *http.Request) (*http.Response, error) {
			if err := r.clientCtx.Err(); err != nil {
				_ = wire.Body.Close()
				return nil, err
			}
			return s.httpUpstream.Do(wire, proxyURL, account.ID, account.Concurrency)
		})
	}
	if err := applyCodexRequestCompression(req, account); err != nil {
		_ = body.Close()
		return nil, err
	}
	if err := r.clientCtx.Err(); err != nil {
		_ = req.Body.Close()
		return nil, err
	}
	openAIHTTPWSLogger(req.Context(), account.ID).Info("[OpenAI ctx_pool] upstream=http recovery=ws_disconnect_before_output")
	return s.httpUpstream.Do(req, proxyURL, account.ID, account.Concurrency)
}
