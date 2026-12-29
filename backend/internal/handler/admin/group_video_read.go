package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *GroupHandler) videoReadGroupID(c *gin.Context) (int64, bool) {
	id, ok := h.advancedGroupID(c)
	if !ok {
		return 0, false
	}
	group, err := h.adminService.GetGroup(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return 0, false
	}
	if group == nil || group.Platform != service.PlatformOpenAI {
		response.BadRequest(c, "仅 OpenAI 分组支持视频识别设置")
		return 0, false
	}
	return id, true
}

func (h *GroupHandler) GetVideoRead(c *gin.Context) {
	id, ok := h.videoReadGroupID(c)
	if !ok {
		return
	}
	data, err := h.settings.GetGroupVideoRead(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, data)
}

func (h *GroupHandler) UpdateVideoRead(c *gin.Context) {
	id, ok := h.videoReadGroupID(c)
	if !ok {
		return
	}
	var input service.GroupVideoReadPolicy
	if !decodeGroupPolicy(c, &input) {
		response.BadRequest(c, "请提交完整的视频识别设置，独立倍率范围为 0–10000，最多 4 位小数")
		return
	}
	data, err := h.settings.UpdateGroupVideoRead(c.Request.Context(), id, input)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, data)
}
