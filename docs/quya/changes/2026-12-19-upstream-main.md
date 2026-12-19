# 2026-12-19：合并官方主线与视频中继

- Quya `0.4.44-quya.1`，基于 `4428743f221abe60c014598e712485411794508e`。
- 官方从 v0.2.30 `bbdd6de93857a7c3c1a678488f9a963ba4406896` 至 [main / fd2cd2e02](https://github.com/Wei-Shaw/sub2api/compare/bbdd6de93857a7c3c1a678488f9a963ba4406896...fd2cd2e02eb9d99059b4f32a175a044f060eb21f)，共 18 个合并 PR。不是新的官方发布标签。

## 合并范围

- #9529 OpenAI API Key 显式视频中继；#9562 OpenAI 安全事件与 Claude Safeguard。
- #9561 渠道模型过滤；#9541 Responses 会话缓存；#9537 失败时还原粘性绑定；#9553 修复账号缓存竞争；#9555 WS 大请求、#9558 网关 JSON 改写性能。
- #9522 Anthropic SSE 错误切换、#9336 对话中途系统消息；#9554、#9547 图片任务终态与过期时间；#9557 配额撤销状态；#9556 设置过期覆盖、#9513 管理描述清空；#9543 SearchAPI、#9539 DeepSeek 温度、#9523 Grok 推理摘要。

## 组合保留

按[台账](../REGISTER.md)核对 Q01–Q29。保留 Quya 安装说明、独立版本和发行流程。保留订阅与计费、分组策略、模型及价格、插件与对话代理、HTTP 转 WS、各类 429 和重放限制、首输出暂存与 SSE 心跳顺序、独立写入超时、最大输入与 Luna 限频。包含前版 Q29：API Key 压缩开关和明确拒绝 Zstd 时的一次原文重试。

- Q01/Q10/Q28：[入口](../../../backend/internal/handler/openai_gateway_handler.go)、[策略](../../../backend/internal/service/codex_video_read_bridge.go)、[直连](../../../backend/internal/service/codex_video_read_apikey_relay.go)、[429 兜底](../../../backend/internal/service/openai_video_api_fallback.go)。总开关关闭时只给白名单会员例外。API Key 直连须在账号编辑或[批量编辑](../../../frontend/src/components/account/BulkEditAccountModal.vue)明确开启；不自动修改已有账号。单独启用直连不开放 OAuth 429 兜底。后者继续限制同组 HTTPS、开关和账号否决。两条路径均执行客户端限制和实际账号的帧审核条件。只对 OAuth 计 OAuth 视频并发，会员限流仍共享。
- 视频中继依赖上游同时支持文件上传和 Responses 的服务端 video_read。明确拒绝创建可按策略改选；丢失上传回执或成功上传后不跨账号重放。识别结果须有已完成的 video_read_call；失败时仍保留实际用量。见[路由回归](../../../backend/internal/server/routes/gateway_video_read_test.go)与[中继回归](../../../backend/internal/service/codex_video_read_apikey_relay_test.go)。
- Q02：[模型清单](../../../backend/internal/service/openai_codex_models_service.go)同时执行渠道过滤和分组零新增策略。[组合用例](../../../backend/internal/service/openai_zero_prompt_aux_test.go)验证新增模型、被过滤模型及上游自有提示。
- Q11：[OpenAI 事件](../../../backend/internal/service/content_moderation_openai_safety.go)匹配用户、组、模型和账号范围；[Claude 事件](../../../backend/internal/handler/gateway_claude_safeguard.go)带上所选账号；异步本地审核在执行前再次核对账号规则。保留本地审核排除与上游事后留证的区别。
- Q28/Q29：[网关设置](../../../frontend/src/views/admin/SettingsView.vue)保留各自编辑状态，未编辑策略不被新开关覆盖；不批量启用设置。

## 数据与回退

本次没有新增数据库迁移、Ent 变更或依赖锁定文件变化。沿用 settings、账号 extra 和现有 Redis 计数。回退按节点恢复升级前保留的应用镜像与配置，不回滚数据卷。测试中的模拟供应商不能代表实际渠道已开通文件和视频接口。

## 发布前检查

前端 vue-tsc、ESLint、Vite 构建及 Vitest（404 个测试文件、3,540 项）通过。后端使用 Go 1.27.5、unit 标签，专项覆盖视频、WS、零新增、压缩、上游风控和账号范围。Windows 本地备份测试依赖 sh，加入 Git 自带的 sh 后整个 repository 测试包通过。变更 Go 文件已检查 gofmt，Git 差异检查通过。正式发布结果按实际验收单独补录。
