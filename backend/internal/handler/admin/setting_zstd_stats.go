package admin

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

func (h *SettingHandler) GetAPIKeyZstdStats(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	stats, err := h.settingService.APIKeyZstdStats(c.Request.Context())
	if err != nil {
		response.Error(c, http.StatusServiceUnavailable, "Zstd statistics temporarily unavailable")
		return
	}
	response.Success(c, stats)
}
