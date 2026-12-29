package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *GroupHandler) GetDegradeRecovery(c *gin.Context) {
	id, ok := h.advancedGroupID(c)
	if !ok {
		return
	}
	state, err := h.degrade.GetRecovery(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, state)
}

func (h *GroupHandler) UpdateDegradeRecovery(c *gin.Context) {
	id, ok := h.advancedGroupID(c)
	if !ok {
		return
	}
	var input struct {
		service.GroupDegradeRecoveryPolicy
		Revision *int64 `json:"revision"`
	}
	if !decodeGroupPolicy(c, &input) || input.Revision == nil {
		response.BadRequest(c, "请提交完整的恢复检测设置")
		return
	}
	p := input.GroupDegradeRecoveryPolicy
	p.Revision = *input.Revision
	state, err := h.degrade.UpdateRecovery(c.Request.Context(), id, p)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, state)
}

func (h *GroupHandler) RunDegradeRecovery(c *gin.Context) {
	id, ok := h.advancedGroupID(c)
	if !ok {
		return
	}
	var input service.GroupDegradeRecoveryRequest
	// Legacy candidates include the memberships shown at confirmation.
	if !decodeGroupPolicyBounded(c, &input, 512<<10) || input.Revision <= 0 {
		response.BadRequest(c, "请先保存恢复检测设置，再选择要恢复的账号")
		return
	}
	state, err := h.degrade.RunRecovery(c.Request.Context(), id, input)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, state)
}
