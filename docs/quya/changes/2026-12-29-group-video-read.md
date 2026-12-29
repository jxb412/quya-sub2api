# 0.4.64 · Q28 分组视频识别与独立倍率

OpenAI 分组可单独限制视频分析成本。分组管理 → 视频识别；仅完整管理员、非精简模式。旧组和新组没有记录时不附加限制，默认跟随分组费率（含会员专属倍率）。开启不覆盖网关、节点、账号、审核或限流。关闭同时禁止上传、分析和 WS 新的视频引用，白名单也不例外；文件所有者仍能删除已上传文件。

- `backend/internal/service/group_video_read.go`、`handler/admin/group_video_read.go`、`repository/{setting_repo,group_repo}.go`：GET/PUT `/api/v1/admin/groups/:id/video-read`，复用 settings 的 `quya_group_video_read:<id>`，无 DDL。检查版本及存活分组，冲突返回 409；复制和级联删除与分组同事务。损坏或读取失败拒绝识别。旧版本不认识该键，所有节点升级后再启用分组规则。
- `frontend/src/components/admin/group/GroupVideoReadModal.vue` 和 `views/admin/GroupsView.vue`：null 表示动态跟随，0 免费，独立倍率替代会员和分组基础倍率，范围 0–10000，最多四位小数。保留高峰系数。普通请求和视频生成费率不变。
- `backend/internal/handler/openai_video_files.go`、`openai_gateway_handler.go`、`service/codex_video_read_bridge.go`：上传和识别分别授权，识别复用本次快照。独立倍率要求通过文件校验的 HTTP 非流式 Responses，WS 和无法完成校验的原生直转不按普通倍率放行。
- `backend/internal/service/{openai_gateway_usage,billing_inflight_reservation}.go`：利润判断、预留、异步扣费使用同一基础倍率。OAuth 多轮照原规则汇总，API Key 中继及兜底沿用实际上报用量。

本地通过：真实隔离 PostgreSQL 设置读写与冲突、Go 后台/处理器/服务/路由单测（含网关模拟、倍率、订阅与余额、巡检回归）、前端组件交互、类型检查和 ESLint。未使用真实客户或上游计费请求。发布凭据按应用提交和镜像记录。
