# 0.4.64 · Q28 分组视频识别与独立倍率

OpenAI 分组可单独限制视频分析成本。分组管理 → 视频识别；仅完整管理员、非精简模式。旧组和新组没有记录时不附加限制，默认跟随分组费率（含会员专属倍率）。开启不覆盖网关、节点、账号、审核或限流。关闭同时禁止上传、分析和 WS 新的视频引用，白名单也不例外；文件所有者仍能删除已上传文件。

- `backend/internal/service/group_video_read.go`、`handler/admin/group_video_read.go`、`repository/{setting_repo,group_repo}.go`：GET/PUT `/api/v1/admin/groups/:id/video-read`，复用 settings 的 `quya_group_video_read:<id>`，无 DDL。检查版本及存活分组，冲突返回 409；复制和级联删除与分组同事务。损坏或读取失败拒绝识别。旧版本不认识该键，所有节点升级后再启用分组规则。
- `frontend/src/components/admin/group/GroupVideoReadModal.vue` 和 `views/admin/GroupsView.vue`：null 表示动态跟随，0 免费，独立倍率替代会员和分组基础倍率，范围 0–10000，最多四位小数。保留高峰系数。普通请求和视频生成费率不变。
- `backend/internal/handler/openai_video_files.go`、`openai_gateway_handler.go`、`service/codex_video_read_bridge.go`：上传和识别分别授权，识别复用本次快照。独立倍率要求通过文件校验的 HTTP 非流式 Responses，WS 和无法完成校验的原生直转不按普通倍率放行。
- `backend/internal/service/{openai_gateway_usage,billing_inflight_reservation}.go`：利润判断、预留、异步扣费使用同一基础倍率。OAuth 多轮照原规则汇总，API Key 中继及兜底沿用实际上报用量。

本地通过：真实隔离 PostgreSQL 设置读写与冲突、Go 后台/处理器/服务/路由单测（含网关模拟、倍率、订阅与余额、巡检回归）、前端组件交互、类型检查和 ESLint。未使用真实客户或上游计费请求。发布凭据按应用提交和镜像记录。

## 交付

- 已推送应用提交 `250257f4b6fb128f7d5b3ac3c810a6e3c523cbf9`。版本 `0.4.64-quya.1-ctxpool.250257f4b6fb`。本地 Vite 构建、浏览器模拟保存回显、[CI](https://github.com/jxb412/quya-sub2api/actions/runs/52475717534)（含重跑的 macOS 项）、[扫描](https://github.com/jxb412/quya-sub2api/actions/runs/52475717547)与[镜像](https://github.com/jxb412/quya-sub2api/actions/runs/52475756031)通过。
- `ghcr.io/jxb412/sub2api:ctx-pool-250257f4b6fb128f7d5b3ac3c810a6e3c523cbf9`，Linux amd64 固定摘要 `sha256:94833d908fa6fb2aba3f5e4daffd500e78923d45e9eddea2cfb6a7cb6a0fa351`。
- 测试服从 0.4.63 升级，健康、无重启，316 条迁移记录、原策略与配套容器保持一致。隔离验收通过分组权限、跨组隔离、复制删除、版本冲突、非法输入、倍率写入与恢复；没有调用真实视频上游。结算金额由本地模拟用量核验。Q32 四档并发、恢复检测、GPT 用量、Luna、Zstd、TEAM 与余额提醒回归通过，临时资源已清理。
- 三台正式节点均已核对回滚条件并预拉上述摘要。预拉前后运行 0.4.62，配置、主备迁移记录及策略未变，未切换正式服务。

## 正式部署

三台正式服从 0.4.62 直接逐台升级至上述 0.4.64 固定摘要，包含 0.4.63 的巡检并发功能。各节点、两个公网入口均核验版本与健康，容器重启计数为 0。保留旧镜像与配置备份，主备各 324 条迁移记录未变。单节点切换时本机健康探测中断约 14–22 秒，不代表全站不可用时间。

全部节点通过验收后再批量启用现有 OpenAI 分组的视频识别，独立倍率写入当时分组基础倍率的两倍，按固定值保存，不会随之后的分组调价联动。主备逐组回读一致，普通费率、分组状态和网关节点范围保持原值。未发起真实计费请求。
