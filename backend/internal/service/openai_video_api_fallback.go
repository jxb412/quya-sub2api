package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// A compatible gateway owns its own file namespace. Only accept a single
// opaque file handle for both the structured reference and the DELETE path.
var videoAPIFileID = regexp.MustCompile(`^file-[A-Za-z0-9_-]{1,128}$`)

type videoAPIChannel struct {
	service                            *OpenAIGatewayService
	account                            *Account
	key, proxy, filesURL, responsesURL string
}

func (s *OpenAIGatewayService) videoAPIChannel(ctx context.Context, account *Account) (*videoAPIChannel, error) {
	if account == nil || account.Platform != PlatformOpenAI || !account.IsOpenAIApiKey() ||
		account.IsShadow() || !openAIOAuth429APIKeyFallbackFromContext(ctx) ||
		!openAIOAuth429APIKeyFallbackAllowsAccount(ctx, account) || s.httpUpstream == nil {
		return nil, openaivideo.ErrUnsupported
	}
	// No provider default: the administrator must have configured this origin.
	base, err := s.validateUpstreamBaseURL(account.GetCredential("base_url"))
	if err != nil {
		return nil, openaivideo.ErrUnsupported
	}
	target, err := url.Parse(buildOpenAIResponsesURL(base))
	if err != nil || target.Scheme != "https" || target.User != nil || target.RawQuery != "" || target.ForceQuery {
		return nil, openaivideo.ErrUnsupported
	}
	token, _, err := s.GetAccessToken(ctx, account)
	if err != nil || token == "" {
		return nil, openaivideo.ErrUnsupported
	}
	channel := &videoAPIChannel{service: s, account: account, key: token, responsesURL: target.String()}
	target.Path = strings.TrimSuffix(target.Path, "/responses") + "/files"
	channel.filesURL = target.String()
	if account.ProxyID != nil {
		if account.Proxy == nil || account.Proxy.ID != *account.ProxyID || account.Proxy.URL() == "" {
			return nil, openaivideo.ErrUnsupported
		}
		channel.proxy = account.Proxy.URL()
	}
	return channel, nil
}

func (ch *videoAPIChannel) send(req *http.Request) (*http.Response, error) {
	// Never forward client cookies, OAuth headers or idempotency keys. The
	// direct video transport disables redirects and bypasses WS replays.
	req.Header.Set("Authorization", "Bearer "+ch.key)
	req.Header.Set("Accept", "application/json")
	resp, err := ch.service.doOpenAIVideoDirectHTTP(req, ch.proxy, ch.account, false)
	if err != nil {
		return nil, openaivideo.NewPostUploadStatusError(http.StatusBadGateway)
	}
	return resp, nil
}

func (ch *videoAPIChannel) upload(ctx context.Context, video []byte) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, openaivideo.DefaultUploadTimeout)
	defer cancel()
	// Keep the staged MP4 in its existing lease. A multipart envelope needs
	// only a small header and trailer, even for a 32 MiB upload.
	var envelope bytes.Buffer
	mw := multipart.NewWriter(&envelope)
	if err := mw.WriteField("purpose", "user_data"); err != nil {
		return "", err
	}
	if _, err := mw.CreateFormFile("file", "video.mp4"); err != nil {
		return "", err
	}
	offset := envelope.Len()
	if err := mw.Close(); err != nil {
		return "", err
	}
	body := io.MultiReader(bytes.NewReader(envelope.Bytes()[:offset]), bytes.NewReader(video), bytes.NewReader(envelope.Bytes()[offset:]))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ch.filesURL, body)
	if err != nil {
		return "", openaivideo.ErrUnsupported
	}
	req.ContentLength = int64(envelope.Len() + len(video))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := ch.send(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", openaivideo.NewPostUploadStatusError(resp.StatusCode)
	}
	const maxMetadataBytes = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxMetadataBytes+1))
	if err != nil || len(raw) > maxMetadataBytes || !gjson.ValidBytes(raw) {
		return "", openaivideo.NewPostUploadStatusError(http.StatusBadGateway)
	}
	doc := gjson.ParseBytes(raw)
	id := doc.Get("id")
	if id.Type != gjson.String || !videoAPIFileID.MatchString(id.Str) || doc.Get("error").IsObject() || hasDuplicateJSONObjectKeys(doc) {
		return "", openaivideo.NewPostUploadStatusError(http.StatusBadGateway)
	}
	return id.Str, nil
}

func (ch *videoAPIChannel) remove(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, ch.filesURL+"/"+id, nil)
	if err != nil {
		return
	}
	if resp, err := ch.send(req); err == nil {
		_ = resp.Body.Close()
	}
}

// Text-only upstreams can return a perfectly valid answer even if they
// ignored the video. Require evidence the hosted tool actually ran.
func videoAPIAnalysisCompleted(payload []byte) bool {
	if !openAIVideoTurnPayloadIsUsable(payload) {
		return false
	}
	read, answer := false, false
	for _, item := range gjson.GetBytes(payload, "output").Array() {
		switch item.Get("type").String() {
		case "video_read_call":
			read = read || item.Get("status").String() == "completed"
		case "message":
			answer = answer || openAIResponsesMessageItemHasVisibleText(item)
		}
	}
	return read && (answer || gjson.GetBytes(payload, "status").String() == "incomplete")
}

func videoAPIFilePath(body []byte) string {
	// The next gateway can use a decoder with different duplicate-key
	// semantics. Reject ambiguous tool and file references before upload.
	root := gjson.ParseBytes(body)
	if hasDuplicateJSONObjectKeys(root) || hasDuplicateJSONObjectKeys(root.Get("tools.0")) {
		return ""
	}
	var path string
	for i, msg := range root.Get("input").Array() {
		if hasDuplicateJSONObjectKeys(msg) {
			return ""
		}
		for j, part := range msg.Get("content").Array() {
			if hasDuplicateJSONObjectKeys(part) {
				return ""
			}
			if part.Get("type").String() == "input_video_reference" {
				path = fmt.Sprintf("input.%d.content.%d.file_id", i, j)
			}
		}
	}
	return path
}

func (s *OpenAIGatewayService) prepareVideoAPIRequest(ctx context.Context, account *Account, model string, body []byte) ([]byte, error) {
	updated, err := sjson.SetBytes(body, "model", model)
	if err != nil {
		return nil, err
	}
	updated, err = normalizeGPT63ResponsesRequest(updated, model)
	if err != nil {
		return nil, err
	}
	updated, err = filterOpenAIResponsesNoneReasoningEffortForAccount(account, updated)
	if err != nil {
		return nil, err
	}
	updated, _, err = normalizeOpenAIResponsesReasoningMode(updated, model)
	if err != nil {
		return nil, err
	}
	updated, err = s.applyOpenAIFastPolicyToBody(ctx, account, model, updated)
	if err != nil {
		return nil, err
	}
	if capped, changed, err := enforceOpenAIGPT63PersistentCeilingFromContext(ctx, account, model, updated); err != nil {
		return nil, err
	} else if changed {
		updated = capped
	}
	return updated, nil
}

// ForwardVideoReadAPIKey runs only after a pre-upload OAuth 429. Starting
// the multipart POST commits the attempt to one channel, even when no reply
// arrives. No error below may restart the video on another account.
func (s *OpenAIGatewayService) ForwardVideoReadAPIKey(ctx context.Context, c *gin.Context, account *Account, body []byte) (*OpenAIForwardResult, error) {
	if p := s.VideoReadPolicy(ctx); p.Configured && (!p.Enabled || !p.APIKeyFallback) {
		return nil, s.writeOpenAIVideoLocalError(c, http.StatusUnprocessableEntity, "invalid_request_error", "Video API fallback is unavailable", openaivideo.ErrUnsupported)
	}
	started := time.Now()
	localID, matched, refErr := openaivideo.Reference(body)
	video := openaivideo.File(ctx)
	if refErr != nil || !matched || localID != openaivideo.FileID(ctx) || len(video) == 0 || int64(len(video)) > openaivideo.DefaultMaxFileBytes {
		return nil, s.writeOpenAIVideoLocalError(c, http.StatusBadRequest, "invalid_request_error", "Invalid video reference", openaivideo.ErrUnsupported)
	}
	ch, err := s.videoAPIChannel(ctx, account)
	if err != nil {
		return nil, s.writeOpenAIVideoLocalError(c, http.StatusUnprocessableEntity, "invalid_request_error", "Video API fallback is unavailable", err)
	}
	if restriction := s.detectCodexClientRestriction(c, account, body); restriction.Enabled && !restriction.Matched {
		MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalPolicyDenied)
		return nil, s.writeOpenAIVideoLocalError(c, http.StatusForbidden, "forbidden_error", CodexClientRestrictionMessage(restriction), openaivideo.ErrUnsupported)
	}
	model := strings.TrimSpace(gjson.GetBytes(body, "model").String())
	billing, upstream := resolveOpenAIForwardMappedModels(account, model, false)
	if model == "" || isCodexSparkModel(upstream) {
		return nil, s.writeOpenAIVideoLocalError(c, http.StatusBadRequest, "invalid_request_error", "Model does not support video_read", openaivideo.ErrUnsupported)
	}
	lease := openaivideo.WorkingLeaseFromContext(ctx)
	if lease != nil {
		if err := lease.SetTransformBytes(int64(len(body))*3 + 64<<10); err != nil {
			return nil, s.writeOpenAIVideoPostUploadFailure(c, err)
		}
		defer func() {
			_ = lease.SetTransformBytes(0)
			_ = lease.SetInferResponseBytes(0)
		}()
	}
	prepared, err := s.prepareVideoAPIRequest(ctx, account, upstream, body)
	if err != nil {
		var blocked *OpenAIFastBlockedError
		switch {
		case errors.As(err, &blocked):
			writeOpenAIFastPolicyBlockedResponse(c, blocked)
		case IsReasoningEffortPolicyDenied(err):
			writeOpenAIReasoningEffortPolicyDeniedResponse(c, err)
		default:
			return nil, s.writeOpenAIVideoLocalError(c, http.StatusBadRequest, "invalid_request_error", "Invalid video request", err)
		}
		MarkResponseCommitted(c)
		return nil, err
	}
	path := videoAPIFilePath(prepared)
	if path == "" || gjson.GetBytes(prepared, path).String() != localID {
		return nil, s.writeOpenAIVideoLocalError(c, http.StatusBadRequest, "invalid_request_error", "Invalid video reference", openaivideo.ErrUnsupported)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	beginUpstreamResponseModelObservation(c)
	SetOpsUpstreamModel(c, upstream)
	SetActualOpenAIUpstreamEndpoint(c, "/v1/files")
	id, err := ch.upload(ctx, video)
	if err != nil {
		return nil, s.writeOpenAIVideoPostUploadFailure(c, err)
	}
	defer ch.remove(ctx, id)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	prepared, err = sjson.SetBytes(prepared, path, id)
	if err != nil {
		return nil, s.writeOpenAIVideoPostUploadFailure(c, err)
	}
	// Continue reading usage after a client disconnect, with a bounded drain.
	attempt, cancel := context.WithTimeout(pkghttputil.DetachUpstreamContext(ctx, resolveOpenAIVideoDrainTimeout(s.cfg)), openaivideo.DefaultIdleReadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(attempt, http.MethodPost, ch.responsesURL, bytes.NewReader(prepared))
	if err != nil {
		return nil, s.writeOpenAIVideoPostUploadFailure(c, openaivideo.ErrUnsupported)
	}
	req.Header.Set("Content-Type", "application/json")
	SetActualOpenAIUpstreamEndpoint(c, openAIResponsesUpstreamEndpoint)
	resp, err := ch.send(req)
	if err != nil {
		return nil, s.writeOpenAIVideoPostUploadFailure(c, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, readErr := readOpenAIVideoTurnResponseBody(resp.Body, isEventStreamResponse(resp.Header), resolveOpenAIVideoTurnResponseReadLimit(s.cfg), lease)
	var payload []byte
	var usage OpenAIUsage
	switch {
	case readErr != nil:
		usage, _, _ = s.extractPartialOpenAIVideoTurnUsage(c, raw, true)
		err = readErr
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		usage, _, _ = s.extractPartialOpenAIVideoTurnUsage(c, raw, true)
		_ = s.handleFailoverSideEffects(attempt, resp, account, raw, upstream)
		err = openaivideo.NewPostUploadStatusError(resp.StatusCode)
	default:
		payload, usage, _, _, err = s.extractOpenAIVideoTurnResponseJSON(c, resp, account, raw, upstream, nil, true)
		if err == nil && !videoAPIAnalysisCompleted(payload) {
			err = openaivideo.NewPostUploadStatusError(http.StatusBadGateway)
		}
	}
	view := newOpenAIRequestView(prepared)
	result := &OpenAIForwardResult{
		RequestID:                     resp.Header.Get("x-request-id"),
		ResponseID:                    extractOpenAIResponseIDFromJSONBytes(payload),
		ResponseHeaders:               resp.Header,
		UpstreamHeaders:               resp.Header,
		Model:                         model,
		BillingModel:                  billing,
		UpstreamModel:                 upstream,
		UpstreamResponseModel:         observedUpstreamResponseModel(c),
		UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
		UpstreamResponseServiceTier:   observedUpstreamResponseServiceTier(c),
		ServiceTier:                   normalizeOpenAIServiceTier(view.ServiceTier),
		ReasoningEffort:               extractOpenAIReasoningEffortFromView(view, upstream, billing, model),
		Usage:                         usage,
		Duration:                      time.Since(started),
		ClientDisconnect:              ctx.Err() != nil,
	}
	stampOpenAIResponsesUpstreamEndpoint(c, result)
	if (err != nil || ctx.Err() != nil) && !openAIUsageHasBillableTokens(usage) {
		result = nil
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if err != nil {
		return result, s.writeOpenAIVideoPostUploadFailure(c, err)
	}
	payload, err = sjson.SetBytes(payload, "model", resolveOpenAIVideoClientModel(ctx, model))
	if err != nil {
		return result, s.writeOpenAIVideoPostUploadFailure(c, err)
	}
	responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
	c.Writer.Header().Set("Content-Type", "application/json")
	c.Data(http.StatusOK, "application/json", payload)
	return result, nil
}
