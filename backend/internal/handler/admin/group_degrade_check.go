package admin

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func ProvideGroupHandler(admin service.AdminService, dashboard *service.DashboardService, capacity *service.GroupCapacityService, cfg *config.Config, degrade *service.GroupDegradeService) *GroupHandler {
	h := NewGroupHandlerWithConfig(admin, dashboard, capacity, cfg)
	h.degrade = degrade
	return h
}

func (h *GroupHandler) degradeID(c *gin.Context) (int64, bool) {
	if adminaccess.RestrictedFromContext(c.Request.Context()) != nil {
		response.Error(c, 403, "需要完整管理员权限")
		return 0, false
	}
	if h.rejectUnsupportedSimpleModeOperation(c, "advanced") {
		return 0, false
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "分组 ID 无效")
		return 0, false
	}
	c.Header("Cache-Control", "no-store")
	return id, true
}

func decodeDegradeInput(c *gin.Context, v any) bool {
	return decodeDegradeBounded(c, v, 4096)
}

func decodeDegradeBounded(c *gin.Context, v any, limit int64) bool {
	// A policy may include 50 target IDs and up to three model overrides.
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, limit))
	dec.DisallowUnknownFields()
	return dec.Decode(v) == nil && dec.Decode(&struct{}{}) == io.EOF
}
func (h *GroupHandler) GetDegradeCheck(c *gin.Context) {
	id, ok := h.degradeID(c)
	if !ok {
		return
	}
	data, err := h.degrade.Get(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, data)
}
func (h *GroupHandler) UpdateDegradeCheck(c *gin.Context) {
	id, ok := h.degradeID(c)
	if !ok {
		return
	}
	var input struct {
		EnableSyncOnReassign bool                                   `json:"enable_sync_on_reassign"`
		RecheckMinutes       int                                    `json:"recheck_minutes"`
		Mode                 string                                 `json:"mode"`
		Checks               []string                               `json:"checks"`
		CheckProfiles        map[string]service.GroupDegradeProfile `json:"check_profiles"`
		AnswerQuestion       string                                 `json:"answer_question"`
		AnswerRetryOnce      bool                                   `json:"answer_retry_once"`
		KnowledgeDateRetries int                                    `json:"knowledge_date_retries"`
		AccountConcurrency   int                                    `json:"account_concurrency"`
		ParallelChecks       bool                                   `json:"parallel_checks"`
		ConfirmRounds        int                                    `json:"confirm_rounds"`
		Enabled              *bool                                  `json:"enabled"`
		Interval             *int                                   `json:"interval_minutes"`
		VerifyAnswer         *bool                                  `json:"verify_answer"`
		AutoPause            *bool                                  `json:"auto_pause"`
		ReassignGroupIDs     []int64                                `json:"reassign_group_ids"`
		Revision             *int64                                 `json:"revision"`
	}
	if !decodeDegradeInput(c, &input) || input.Enabled == nil || input.Interval == nil || input.VerifyAnswer == nil || input.AutoPause == nil || input.Revision == nil {
		response.BadRequest(c, "请提交完整的分组检测策略")
		return
	}
	data, err := h.degrade.Update(c.Request.Context(), id, service.GroupDegradePolicy{
		EnableSyncOnReassign: input.EnableSyncOnReassign,
		RecheckMinutes:       input.RecheckMinutes,
		ReassignGroupIDs:     input.ReassignGroupIDs,
		Checks:               input.Checks,
		CheckProfiles:        input.CheckProfiles,
		AnswerQuestion:       input.AnswerQuestion,
		AnswerRetryOnce:      input.AnswerRetryOnce,
		KnowledgeDateRetries: input.KnowledgeDateRetries,
		AccountConcurrency:   input.AccountConcurrency,
		ParallelChecks:       input.ParallelChecks,
		Mode:                 input.Mode, ConfirmRounds: input.ConfirmRounds, Enabled: *input.Enabled, VerifyAnswer: *input.VerifyAnswer, IntervalMinutes: *input.Interval, AutoPause: *input.AutoPause, Revision: *input.Revision,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, data)
}
func (h *GroupHandler) RunDegradeCheck(c *gin.Context) {
	id, ok := h.degradeID(c)
	if !ok {
		return
	}
	var input struct {
		IncludePaused bool   `json:"include_paused"`
		Revision      *int64 `json:"revision"`
	}
	if !decodeDegradeInput(c, &input) || input.Revision == nil || *input.Revision <= 0 {
		response.BadRequest(c, "请保存检测设置后再执行")
		return
	}
	data, err := h.degrade.Run(c.Request.Context(), id, *input.Revision, input.IncludePaused)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, data)
}
