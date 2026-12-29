package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

const (
	videoNodeDisabledMessage  = "Video analysis is not enabled on this server"
	videoGroupDisabledMessage = "Video analysis is not enabled for this group"
	videoHTTPRequiredMessage  = "video_read requires a non-streaming HTTP POST to /v1/responses for this group"
)

type videoReadRejection struct {
	status  int
	code    string
	message string
}

// Check hard denials before looking for account opt-ins. A disabled bridge
// alone can otherwise fall through to native Responses forwarding.
func videoReadAccess(c *gin.Context, gateway *service.OpenAIGatewayService, key *service.APIKey) (service.GroupVideoReadPolicy, *videoReadRejection) {
	ctx := c.Request.Context()
	p := gateway.VideoReadPolicy(ctx)
	denied := func(message string) (service.GroupVideoReadPolicy, *videoReadRejection) {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		return service.GroupVideoReadPolicy{}, &videoReadRejection{http.StatusBadRequest, "invalid_request_error", message}
	}
	if !p.AllowsLocalNode() {
		return denied(videoNodeDisabledMessage)
	}
	if p.Configured && !p.Enabled {
		return denied("Video analysis is disabled")
	}
	group, err := gateway.VideoReadGroupPolicy(ctx, key)
	if err != nil {
		return group, &videoReadRejection{http.StatusServiceUnavailable, "server_error", "Video analysis is temporarily unavailable"}
	}
	if !group.Enabled {
		return denied(videoGroupDisabledMessage)
	}
	return group, nil
}

// WS turns share a connection but must evaluate the current group independently.
// They do not stage files, so they cannot use the verified HTTP billing path.
func (h *OpenAIGatewayHandler) wsVideoRejection(c *gin.Context, key *service.APIKey, payload []byte) string {
	if !openaivideo.HasVideoInputReference(payload) {
		return ""
	}
	group, rejection := videoReadAccess(c, h.gatewayService, key)
	if rejection != nil {
		return rejection.message
	}
	if group.RateMultiplier != nil {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		return videoHTTPRequiredMessage
	}
	return ""
}

func videoCallerOwner(subject middleware2.AuthSubject, apiKey *service.APIKey) (openaivideo.OwnerHash, bool) {
	if apiKey == nil || apiKey.ID <= 0 || subject.UserID <= 0 {
		return openaivideo.OwnerHash{}, false
	}
	secret := strings.TrimSpace(apiKey.Key)
	if secret == "" {
		secret = "id:" + strconv.FormatInt(apiKey.ID, 10)
	}
	return openaivideo.DeriveOwnerHash(subject.UserID, apiKey.ID, secret)
}

// IsVideoReadBridgeEnabledForAPIKey reports whether temporary MP4 staging and
// server-side video_read bridging are enabled for apiKey's group.
func (h *OpenAIGatewayHandler) IsVideoReadBridgeEnabledForAPIKey(ctx context.Context, apiKey *service.APIKey) bool {
	return h != nil && h.gatewayService != nil && h.gatewayService.IsCodexVideoReadBridgeEnabledForAPIKey(ctx, apiKey)
}

// UploadVideoFile handles POST /v1/files for temporary in-memory MP4 staging.
func (h *OpenAIGatewayHandler) UploadVideoFile(c *gin.Context) {
	apiKey, hasAPIKey := middleware2.GetAPIKeyFromContext(c)
	subject, hasSubject := middleware2.GetAuthSubjectFromContext(c)
	if !hasAPIKey || !hasSubject {
		openaivideo.RejectUnread(c)
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	enabled := false
	message := "Files API is not enabled"
	if h != nil && h.gatewayService != nil {
		group, rejection := videoReadAccess(c, h.gatewayService, apiKey)
		if rejection == nil {
			ctx := service.WithVideoReadGroupPolicy(c.Request.Context(), apiKey, group)
			enabled = h.gatewayService.IsCodexVideoReadBridgeEnabledForAPIKey(ctx, apiKey)
		} else if rejection.status == http.StatusServiceUnavailable {
			openaivideo.RejectUnread(c)
			h.errorResponse(c, rejection.status, rejection.code, rejection.message)
			return
		} else {
			message = rejection.message
		}
	}
	if !enabled {
		openaivideo.RejectUnread(c)
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{
			"error": gin.H{
				"type":    "not_found_error",
				"message": message,
			},
		})
		return
	}
	owner, ok := videoCallerOwner(subject, apiKey)
	h.gatewayService.VideoStore().Upload(c, owner, ok)
}

// DeleteVideoFile handles DELETE /v1/files/:file_id for staged MP4 cleanup.
func (h *OpenAIGatewayHandler) DeleteVideoFile(c *gin.Context) {
	apiKey, hasAPIKey := middleware2.GetAPIKeyFromContext(c)
	subject, hasSubject := middleware2.GetAuthSubjectFromContext(c)
	if !hasAPIKey || !hasSubject {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	if h == nil || h.gatewayService == nil {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{
			"error": gin.H{
				"type":    "not_found_error",
				"message": "Files API is not enabled",
			},
		})
		return
	}
	owner, ok := videoCallerOwner(subject, apiKey)
	store := h.gatewayService.VideoStore()
	hasStaged := store != nil && store.HasFile(owner, ok, c.Param("file_id"))
	if !hasStaged && !h.gatewayService.IsCodexVideoReadBridgeEnabledForAPIKey(c.Request.Context(), apiKey) {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{
			"error": gin.H{
				"type":    "not_found_error",
				"message": "Files API is not enabled",
			},
		})
		return
	}
	store.Delete(c, owner, ok)
}

func (h *OpenAIGatewayHandler) prepareResponsesVideoRead(
	c *gin.Context,
	reqLog *zap.Logger,
	apiKey *service.APIKey,
	subject middleware2.AuthSubject,
	body []byte,
	reqModel string,
	legacyCompact bool,
	nativeV2 bool,
	requestPlatform string,
) (videoRead bool, release func(), handled bool) {
	if h == nil || h.gatewayService == nil || !openaivideo.MayContainVideoReference(body) {
		return false, nil, false
	}
	fileID, matched, refErr := openaivideo.Reference(body)
	if !matched && !openaivideo.HasVideoInputReference(body) {
		return false, nil, false
	}
	group, rejection := videoReadAccess(c, h.gatewayService, apiKey)
	if rejection != nil {
		h.errorResponse(c, rejection.status, rejection.code, rejection.message)
		return true, nil, true
	}
	ctx := service.WithVideoReadGroupPolicy(c.Request.Context(), apiKey, group)
	if !matched || !h.gatewayService.IsCodexVideoReadBridgeEnabledForAPIKey(ctx, apiKey) {
		if group.RateMultiplier != nil {
			service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
			h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "video_read requires an enabled server video bridge and a staged video file for this group")
			return true, nil, true
		}
		return false, nil, false
	}
	if legacyCompact || nativeV2 {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "video_read is not supported on compaction requests")
		return true, nil, true
	}
	if !isBareOpenAIResponsesPath(c) {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "video_read is only supported on the root /v1/responses endpoint")
		return true, nil, true
	}
	if refErr != nil {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", refErr.Error())
		return true, nil, true
	}
	owner, ownerOK := videoCallerOwner(subject, apiKey)
	store := h.gatewayService.VideoStore()
	videoBytes, videoFilename, releaseFileLease, found := store.AcquireWithFilename(owner, ownerOK, fileID)
	if !found {
		h.errorResponse(c, http.StatusNotFound, "invalid_request_error", "Video file not found")
		return true, nil, true
	}
	if requestPlatform != service.PlatformOpenAI {
		if releaseFileLease != nil {
			releaseFileLease()
		}
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "video_read requires an OpenAI OAuth or video_read-enabled API key model")
		return true, nil, true
	}
	releaseAll := sync.OnceFunc(func() {
		if releaseFileLease != nil {
			releaseFileLease()
		}
	})
	ctx = service.WithVideoReadGroupRate(ctx, group.RateMultiplier)
	ctx = openaivideo.WithFileWithName(ctx, fileID, videoFilename, videoBytes)
	ctx = openaivideo.WithClientModel(ctx, clientRequestedModel(c, reqModel))
	if h.securityAuditCoordinator != nil || h.contentModerationService != nil {
		ctx = openaivideo.WithFrameModerator(ctx, h.buildVideoFrameModerator(c, reqLog, apiKey, subject, reqModel))
	}
	c.Request = c.Request.WithContext(ctx)
	return true, releaseAll, false
}

func (h *OpenAIGatewayHandler) rejectVideoReadLimit(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrVideoReadUserRPM), errors.Is(err, service.ErrVideoReadUserBusy), errors.Is(err, service.ErrVideoReadAccountBusy):
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalPolicyDenied)
		h.errorResponse(c, http.StatusTooManyRequests, "rate_limit_error", err.Error())
	default:
		h.errorResponse(c, http.StatusServiceUnavailable, "server_error", "Video analysis is temporarily unavailable")
	}
}

// A remote Responses provider returns only the final video result. It cannot
// be used when the gateway must inspect frames between inference turns.
func (h *OpenAIGatewayHandler) videoRequiresLocalFrames(c *gin.Context, apiKey *service.APIKey, subject middleware2.AuthSubject, model string) bool {
	if h.securityAuditCoordinator.PromptAuditEnabled() {
		return true
	}
	input := buildContentModerationInput(c, apiKey, subject, service.ContentModerationProtocolOpenAIResponses, model, nil)
	return h.contentModerationService.RequiresVideoFrameAudit(c.Request.Context(), input)
}

func (h *OpenAIGatewayHandler) buildVideoFrameModerator(
	c *gin.Context,
	reqLog *zap.Logger,
	apiKey *service.APIKey,
	subject middleware2.AuthSubject,
	reqModel string,
) openaivideo.FrameModeratorFunc {
	return func(ctx context.Context, frames []string) error {
		if len(frames) == 0 {
			return nil
		}
		for _, frame := range frames {
			if err := ctx.Err(); err != nil {
				return err
			}
			frame = strings.TrimSpace(frame)
			if frame == "" {
				continue
			}
			frameBody, err := json.Marshal(map[string]any{
				"input": []map[string]any{{
					"role": "user",
					"content": []map[string]string{{
						"type":      "input_image",
						"image_url": frame,
					}},
				}},
			})
			if err != nil {
				return err
			}
			decision := h.checkSecurityAuditStage(
				c,
				reqLog,
				apiKey,
				subject,
				service.ContentModerationProtocolOpenAIResponses,
				reqModel,
				frameBody,
				"subsequent_turn",
			)
			if decision != nil && !decision.AllowNextStage {
				if err := ctx.Err(); err != nil {
					return err
				}
				h.openAISecurityAuditError(c, decision)
				service.MarkResponseCommitted(c)
				return openaivideo.NewModerationError(securityAuditStatus(decision), securityAuditMessage(decision))
			}
		}
		return nil
	}
}
