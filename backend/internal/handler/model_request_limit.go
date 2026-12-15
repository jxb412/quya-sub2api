package handler

import (
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// Run after parsing and access checks but before waiting for a slot can
// commit a streaming response. Retries and fallback accounts share this call.
func rejectModelRequestLimit(c *gin.Context, billing *service.BillingCacheService, userID int64, protocol string, models ...string) bool {
	err := billing.CheckModelRequestLimit(c.Request.Context(), userID, models...)
	if err == nil {
		return false
	}
	kind := "rate_limit_error"
	if err.StatusCode() == http.StatusTooManyRequests {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalPolicyDenied)
	} else {
		kind = "server_error"
	}
	c.Header("Retry-After", strconv.Itoa(err.RetryAfter))
	payload := gin.H{"error": gin.H{"type": kind, "message": err.Error(), "code": err.Code()}}
	switch protocol {
	case service.APIProtocolAnthropic:
		payload["type"] = "error"
	case "gemini":
		status := "RESOURCE_EXHAUSTED"
		if err.StatusCode() != http.StatusTooManyRequests {
			status = "UNAVAILABLE"
		}
		payload["error"] = gin.H{"code": err.StatusCode(), "message": err.Error(), "status": status}
	}
	service.MarkResponseCommitted(c)
	c.AbortWithStatusJSON(err.StatusCode(), payload)
	return true
}
