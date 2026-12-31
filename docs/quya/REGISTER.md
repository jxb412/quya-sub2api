# 当前自有修改台账

核对日期为 2027-01-01。Quya `0.4.68-quya.1` 以 `c5aa739d6` 合入[官方 v0.2.34](changes/2027-01-01-upstream-v0.2.34.md)（`73c6954c4`）。复审要点：原生 WS 以入站连接保持会话登记，Chat 拒答完成帧属于可见内容，渠道限制须有具备请求能力的候选作证。编号用于后续合并记录，不因文件重命名而改变。源码和回归文件路径均相对仓库根目录。这里列出验证入口，实际发布与验收情况见[历史记录](HISTORY.md)。官方身份、图像及插件框架等文件也可能是组合验证依赖，净差异另按文末清单核对。

## 入口、传输与请求内容

| 编号／状态 | 当前必须保留的行为 | 代码与回归入口 | 合并时的判定 |
| --- | --- | --- | --- |
| Q01 账号入口限制／保留 | `openai_responses_only` 与 `codex_cli_only` 独立生效，包含 API Key 账号；普通候选、粘性命中、续聊及最终转发都检查 | `backend/internal/service/openai_inbound_routing.go`；`backend/internal/service/openai_account_scheduler.go`；`backend/internal/repository/scheduler_cache.go`；`backend/internal/service/openai_inbound_routing_test.go` | 不只保留 UI；快照投影、批量显式 false 与最终复检不能漏 |
| Q02 分组零新增提示词／保留 | `groups.openai_zero_prompt_injection` 缺省 false；保留客户提示词，停止网关新增模板、工具说明及补造文本；策略随请求固定 | `backend/internal/service/openai_prompt_policy.go`；`backend/internal/service/openai_codex_models_prompt_policy.go`；`backend/internal/pkg/apicompat/zero_prompt_injection_test.go`；`backend/internal/handler/admin/group_handler_zero_prompt_injection_test.go` | 与官方模型目录/隐藏模式、OAuth 结构转换、重试及 WS 续聊一起验证；不是逐字节透传，也不能消除供应商内部注入 |
| Q03 禁用同步账号／保留 | `accounts.extra.openai_disable_sync` 缺省 false；按客户原始 stream 判断，后续改上游 SSE/WS 不改变账号资格 | `backend/internal/service/openai_disable_sync_test.go`；`backend/internal/handler/openai_disable_sync_test.go`；`backend/internal/service/openai_http_ws_policy.go` | 保留所有入口及快照；没有候选也不能绕过限制 |
| Q04 API 同步改上游 SSE／保留 | `openai_sync_upstream_stream` 缺省 false，仅 API Key；上游 stream=true，客户仍收完整 JSON；同步禁用优先，此开关对适用请求优先于 ctx_pool | `backend/internal/service/openai_sync_upstream_stream.go`；`backend/internal/service/openai_sync_upstream_chat.go`；`backend/internal/service/openai_sync_upstream_stream_test.go`；`backend/internal/service/openai_sync_upstream_chat_test.go`；`frontend/src/components/account/CreateAccountModal.vue`；`frontend/src/components/account/EditAccountModal.vue`；`frontend/src/components/account/BulkEditAccountModal.vue` | compact、后台、原生 WS 按原分支；不把客户同步日志改成流式，不增加第二套账本 |
| Q05 非流式正文恢复／保留 | clean EOF 缺终态但有正文时返回 incomplete JSON；优先实际 usage，缺用量按本地可观察内容估算；客户不加估算提示 | `backend/internal/service/openai_nonstream_recovery.go`；`backend/internal/service/openai_nonstream_recovery_output.go`；`backend/internal/service/openai_nonstream_usage_estimate.go`；`backend/internal/service/openai_nonstream_recovered_billing_test.go`；`backend/internal/service/openai_nonstream_missing_terminal_test.go` | 不把超时/reset 当 clean EOF，不伪造 completed 或完整工具参数；余额/订阅只结算一次 |
| Q06 加密历史恢复／保留、待真实上游验收 | 续聊保留有效父响应或重建完整历史，无法保证时明确报错。只有明确加密拒绝才在同渠道最多恢复一次。HTTP400、明确结构码502、SSE和同步共享预算。恢复已知文字封装，控制清理未知历史；已输出/已计量/ctx_pool已派发不重放 | `backend/internal/service/openai_encrypted_history_recovery.go`；`backend/internal/service/openai_encrypted_content_recovery.go`；`backend/internal/service/openai_nonstream_encrypted_recovery.go`；`backend/internal/service/openai_encrypted_http_review_test.go`；`backend/internal/service/openai_encrypted_ws_review_test.go` | 见[今天记录](changes/2026-12-06-encrypted-recovery.md)。保留普通文字/真实工具结果；失败图片仍正确计费，但不处罚账号；业务判断不受诊断64条限额影响。完全透传不改写请求 |
| Q07 显式 ctx_pool／保留 | 客户 HTTP 请求按账号显式 ctx_pool 转上游 WS。[连接和恢复策略](changes/2026-12-13-ws-429.md)按账号可配，默认 5000 毫秒、额外 3 次，普通建连失败、握手普通 429 及并发 503 耗尽建连次数后回 HTTP。池满无空位、后台任务直接走 HTTP。不支持缓存默认开启 60 秒，按账号和握手目标隔离 | `backend/internal/service/openai_http_ws_transport.go`；`backend/internal/service/openai_http_ws_policy.go`；`backend/internal/service/openai_http_ws_transport_test.go`；`backend/internal/service/openai_http_ws_policy_test.go`；`backend/internal/service/openai_upstream_connection_reset_quya_test.go` | 已尝试生成后默认禁止重放，显式开启且满足无输出断线等条件时仅限同账号、同代理 HTTP 恢复一次；保持身份、会话、API Key 隔离；同时核对 Q03/Q04/Q10 |
| Q08 GPT-6.2/6.3 缓存前缀／组合保留 | 采用官方 developer 前缀顺序。保留 Quya 日期别名、客户显式 instructions、续聊防重复、GPT-6 身份和 Q02 零新增优先级 | `backend/internal/service/openai_codex_stable_instructions.go`、`backend/internal/service/openai_codex_transform.go`、`backend/internal/service/openai_codex_stable_instructions_test.go`、`backend/internal/service/openai_codex_stable_instructions_forward_test.go` | 旧模型和 compact 沿用原逻辑，缓存命中仍取决于上游 |
| Q09 OAuth／插件身份／组合保留 | 在网关统一 UA/originator 前保存客户自报身份，供传输插件判定来源；私有转发头只交给插件，插件消费或回退时剥离；稳定会话按 API Key 隔离，不混入上游账号，换号时保留第一次捕获的会话锚点 | `backend/internal/server/middleware/client_identity.go`；`backend/internal/service/openai_codex_identity.go`；`backend/internal/service/openai_codex_account_identity.go`；`backend/internal/service/plugin_client_identity.go`；`backend/internal/service/openai_plugin_transport.go`；`backend/internal/service/plugin_client_identity_test.go`；`backend/internal/service/openai_codex_account_identity_test.go` | 官方指纹/身份改动可吸收，但插件接口、稳定身份及隔离必须重验；不把逐请求追踪 ID 固化为连接身份，不把改写后的上游身份当作客户原始身份 |

## 调度、风控、协议与价格

| 编号／状态 | 当前必须保留的行为 | 代码与回归入口 | 合并时的判定 |
| --- | --- | --- | --- |
| Q10 账号级 OAuth429／保留 | 文字入口上游错误消息包含 `too many` 也走同一账号规则。缺省同号重试开启、额外3次、间隔500ms；可设1–10次或关闭，间隔可设0–60000毫秒。API Key 专用兜底缺省关闭，开启后最多两个不同同组合格 API Key 各派发一次；[WS 回退](changes/2026-12-13-ws-handshake-limits.md)首次 HTTP 不扣次数，同账号后续重试继续 HTTP，普通429不新增冷却，quota 保留真实限制 | `backend/internal/service/openai_oauth429_policy.go`；`backend/internal/service/openai_account_runtime_block_fastpath.go`；`backend/internal/handler/openai_oauth429_retry.go`；`backend/internal/service/openai_oauth429_policy_test.go`；`backend/internal/service/openai_account_runtime_block_fastpath_test.go`；`backend/internal/handler/openai_oauth429_retry_test.go`；`backend/internal/repository/scheduler_cache_quya_policy_unit_test.go` | 不恢复两分钟无限循环，也不恢复11/30立即换号或普通冷却。原账号最新资格、预算、同组、风控、传输和防重放一起保留。详见[账号策略](../QUYA-ACCOUNT-OAUTH429-POLICY-20261202.md) |
| Q11 风控用户和账号范围／保留 | 用户白名单 excluded_user_ids 优先排除本地会员；[指定用户](changes/2026-12-13-moderation-users.md)留空覆盖其余用户，非空与分组、模型和账号条件取交集。账号 ID、凭据类型、套餐三者取并集，PRO 包含 pro20/pro200/pro500 等规范化类型。[TEAM 范围](changes/2026-12-28-team-plan-scope.md)仅含 team 与两个自助 Business 套餐，排除账号优先，延后审核绑定实际选中账号 | `backend/internal/service/content_moderation.go`、`backend/internal/service/content_moderation_accounts.go`、`backend/internal/service/content_moderation_pro_plan_test.go`、`backend/internal/service/content_moderation_quya_exclusion_scope_test.go`、`backend/internal/handler/content_moderation_quya_exclusion_scope_test.go`、`frontend/src/views/admin/RiskControlView.vue` | 各引擎共用用户范围，异步审核出队时重查。PRO 只匹配已知类型，范围外放行不能缓存成已审核，换号后按新账号重查 |
| Q12 审核哈希／官方优先 | 已采用官方文本/图片内容哈希；Quya 只保留账号审核范围等组合逻辑 | `backend/internal/service/content_moderation.go`；`backend/internal/securityaudit/prompt_types.go` | 早期 API Key／会话隔离哈希已被替代，不应从旧提交恢复；与账号密钥健康哈希区分 |
| Q13 tool_calls／官方优先、组合保留 | 官方缺省/null index 分槽、对象 arguments、assistant commentary 等协议处理优先；本地同步聚合对齐并继续尊重零新增、用量和不完整输出规则 | `backend/internal/pkg/apicompat/`；`backend/internal/service/openai_sync_upstream_chat.go`；`backend/internal/service/openai_sync_upstream_chat_test.go` | 不把旧重复实现覆盖官方修复；保留真实 call_id/工具结果及未完成调用不可执行的边界 |
| Q14 Codex 明文上下文／组合保留 | browser_tabs 兼容、无 call_id 同名歧义保护，结合官方 terminal_info 与通用名称处理 | `backend/internal/handler/openai_page_context.go`；`backend/internal/handler/openai_standalone_context_test.go` | 不放宽普通工具校验；这类明文兼容不能当作解密能力 |
| Q15 模型与价格／官方优先、补充保留 | GPT-6.2 与官方重叠 Gemini 正式价格使用官方完整结构；保留 Neon/Hydrogen 等尚未等效覆盖的模型、档位/别名及隐式缓存费用修正；使用各层匹配规则：全局价卡、精确档位与分组精确/通配模型不可混作同一层覆盖。Antigravity 仅在基础模型和档位均显式自映射时折叠 Codex 目录、公布可用 reasoning 档位 | `backend/internal/service/pricing_service.go`；`backend/internal/service/billing_service.go`；`backend/internal/service/model_pricing_resolver.go`；`backend/internal/service/gemini_neon_pricing_test.go`；`backend/internal/service/gpt62_pricing_regression_test.go`；`backend/internal/service/codex_antigravity_tiers.go`；`backend/internal/service/codex_antigravity_tiers_test.go`；`frontend/src/composables/useModelWhitelist.ts`；`backend/resources/model-pricing/model_prices_and_context_window.json` | 对比 Standard/Priority/上下文/缓存等完整字段，不回灌最初固定价格。Antigravity 固定别名、独立模型路由及仅档位目录不能被擅自折叠；能力元数据取保守交集，不能扩张实际能力。供应商成本不是客户费用 |
| Q16 图像模型兼容／重叠部分由官方承接 | gpt-image-2.6-flare/sunburst 等别名、图片能力、GIF/MIME/参数与计费一致 | `backend/internal/service/openai_images.go`；`backend/internal/service/openai_images_test.go`；`backend/internal/service/openai_images26_test.go`；`backend/internal/pkg/openai/constants.go` | 直连、多图、遮罩/标注和图片价卡遵循官方；不是 Quya 自定义图片账号策略。生图、编辑保留实际错误码，不额外匹配 too many |

Q15 `gpt-6.3-astra` 已由[官方 v0.2.29 承接](changes/2026-12-12-upstream-v0.2.29.md)，替换[临时实现](changes/2026-12-12-gpt63-astra.md)。保留 12 小时缓存普通及优先价、渠道显式零价、TTL 明细及持续推理的跨协议换号。

## 订阅、状态、查询与交付

| 编号／状态 | 当前必须保留的行为 | 代码与回归入口 | 合并时的判定 |
| --- | --- | --- | --- |
| Q17 原生续购重置／保留 | `subscription_reset_enabled` 缺省关闭；剩余>31天仅是入口，还须验证已使用购买码/实际期限/所属用户组/回执；提前启用一份续购，其余排队；幂等与旧请求结算保留 | `backend/internal/service/subscription_native_reset.go`；`backend/internal/service/subscription_renewal_activation.go`；`backend/internal/service/subscription_store_legacy.go`；`backend/internal/service/subscription_native_reset_test.go`；`backend/internal/repository/subscription_native_reset_postgres_test.go` | 不仅按剩余天数发权益；服务层、回执/事务锁、缓存版本及前端一起保留；不恢复已撤销 replace-store 接口 |
| Q18 自动额度周期重置开关／保留 | `subscription_maintenance.auto_reset_enabled`（`SubscriptionMaintenance.AutoResetEnabled`）默认 false；控制维护任务的自动窗口重置；关闭时不启动自动维护队列，保留累计用量并避免误示自动倒计时 | `backend/internal/config/config.go`；`backend/internal/service/subscription_service.go`；`backend/internal/service/subscription_auto_reset_disabled_test.go`；`backend/internal/service/subscription_daily_midnight_reset_test.go` | 与 Q17 用户提前启用续购、外部 PHP 循环是三种机制；官方窗口计算重构不能擅自重启已关闭的自动重置 |
| Q19 共享 Redis 并发／保留 | 实例启动不清其他实例的有效并发状态；进程拥有的槽位支持安全重启/回滚 | `backend/internal/repository/concurrency_cache.go`；`backend/internal/repository/concurrency_cache_startup_test.go`；`backend/internal/service/concurrency_service.go` | 不恢复启动全局清空；代码合并不等于应当清 Redis |
| Q20 多 Key 与时间用量查询／保留 | `api_key_ids` 接受 1–100 个去重 ID，逐项验证归属；统计/列表一致过滤；保留 reasoning 等条件与分钟/秒精度，结束边界按输入精度加一天/分钟/秒形成半开区间 | `backend/internal/repository/usage_log_repo.go`；`backend/internal/repository/usage_log_repo_multikey_test.go`；`backend/internal/handler/usage_handler.go`；`backend/internal/handler/admin/usage_query_cache.go`；`backend/internal/handler/usage_handler_datetime_test.go`；`backend/internal/pkg/timezone/datetime.go`；`backend/internal/pkg/timezone/datetime_test.go`；`frontend/src/components/common/DateRangePicker.vue`；`frontend/src/components/admin/usage/UsageKeyMultiSelect.vue`；`frontend/src/components/admin/usage/UsageBreakdownPanel.vue` | 聚合/趋势/分页/cache key 与权限必须使用一致条件；不得把精确时间截成整天，也不能改变原整天查询范围 |
| Q21 初始化与 Quya 发行／保留 | `SETUP_ENABLED` 与 `DATABASE_INITIALIZATION_ENABLED` 分别控制安装和数据库初始化，缺省均 false；自动安装须同时显式允许。更新来源与版本元数据指向 Quya；Quya 标签镜像、测试镜像和传输插件发布各按原工作流 | `backend/cmd/server/main.go`；`backend/internal/setup/setup.go`；`backend/internal/setup/setup_test.go`；`backend/internal/repository/ent.go`；`backend/internal/service/update_service.go`；`.github/workflows/release.yml`；`.github/workflows/ctx-pool-test-image.yml`；`.github/workflows/codex-native-transport.yml`；`deploy/` | 普通升级不是首次安装；关闭数据库初始化时不会自动执行待处理 SQL 迁移。保留 Quya 标签默认 amd64 镜像构建、正式标签/VERSION、dry-run、回滚和 CI 门槛，不能随官方 README 覆盖成上游发布目标 |
| Q22 Codex transport／BPS 扩展／独立保留 | 本地传输插件、BPS 鉴权侧车、客户端门控、会话隔离、reasoning 映射及可选 resistor 等自定义行为；BPS、bps-auth、智力巡检、跨机同步和 resistor 总开关默认关闭 | `contrib/codex-native-transport/`；`contrib/bps-auth/`；`backend/internal/service/openai_plugin_transport.go`；`backend/internal/service/plugin_manager.go`；`backend/internal/service/plugin_runtime.go`；`contrib/codex-native-transport/src/config.rs`；`contrib/codex-native-transport/src/resistor.rs` | 以当前源码与配置为准，历史版本号不是已安装状态；宿主协议、Rust插件、侧车和发布打包需组合验收；不要提交真实插件配置或凭据。插件使用量改写会影响计费输入，必须按下述独立边界复验 |

### Q22 插件的独立合并边界

- 默认身份模式和 Profile 为 `passthrough`，默认按账号隔离指纹和 Cookie；它与宿主网关的完整请求透传模式不是同一开关。传输插件的原始客户端私有头按 Q09 捕获和剥离，不能因宿主统一 UA 就把所有客户端误判成官方 Codex。
- BPS 的媒体、动态工具、`previous_response_id` 和官方客户端闸门默认开启。遇到不能安全承接的附件或增量续聊，按既有策略回正常渠道，不能在合并时退回静默删除图片、文件或历史的行为。缺 `type` 的合法 role 消息仍须保留，工具桥接要保持调用与真实结果的对应关系。
- `altman_resistor_enabled` 默认 false；打开后按 `altman_resistor_percent`（默认 90，范围 0–99）调整回给宿主的缓存读取用量。`altman_resistor_above_percent` 默认 0，表示不设触发门限；非零时只处理当前缓存占比高于门限的结果。它不改变上游请求、输出正文、总输入 token 或真实缓存命中情况，但会改变宿主收到的缓存/普通输入拆分，从而可能改变价格计算和账单，不能静默启用。
- resistor 在 BPS 用量归一化之后处理，正常 Codex 通道仅在开关开启时挂过滤器；总输入缺失、数值溢出或输入明细矛盾时保留上游原值。不能把这项计量调整记作真实缓存命中优化，也不能让官方 usage 解析重构绕过原开关和校验。
- 独立回归入口是 `contrib/codex-native-transport/src/config.rs`、`contrib/codex-native-transport/src/resistor.rs` 及其内嵌 Rust 测试；插件工作流执行格式检查、`cargo test`、Linux 构建和包校验。签名种子通过 CI Secret 注入；宿主 SDK 文档/schema 当前只有换行差异，不能把它们整份当作自有协议实现。

## Q07 补充：握手诊断与连续 403

[账号建连额度及递增暂停](changes/2026-12-13-ws-dial-budget.md)：每进程每账号默认每秒 0.9 次、突发 2 次、同时握手 2 个。连接池新建、重试和预热共用额度，复用不扣。普通 HTTP 转 WS 无额度可用时直接回 HTTP。空闲上限只统计可回收的连接。连续普通 403 在上一轮暂停结束后的统计窗口内再次达到阈值，暂停时长翻倍，最高为初始值的 8 倍且不超过 600 秒。

[脱敏诊断与短时暂停](changes/2026-12-13-ws-403.md)仅对 HTTP 转 ctx_pool 的 OAuth 路径暂停新建连接。按账号、上游、代理和授权隔离。开关、次数、窗口和暂停时间按账号设置，默认 5 秒内连续两次普通 403 后暂停 3 秒。达到阈值立即停止当前建连重试并用同账号同代理回 HTTP 一次。优先复用兼容连接，保留绑定续聊和普通 429 策略。真实握手失败和回退以警告级别写入，成功派发记录是否复用。

## Q28 视频识别、并发与 429 切换

0.4.65 [多视频、参考图片与会员限额](changes/2026-12-29-video-media.md)：HTTP server 模式支持 1–3 个不同视频和最多 16 张图片，每个视频必须有实际读取。会员独立限额仅替代会员 RPM 和并发，不赋予权限。处理完毕前不得释放文件或展开图片的内存预算。

0.4.64 [分组视频识别与独立倍率](changes/2026-12-29-group-video-read.md)：OpenAI 组关闭时白名单也不能上传或分析，开启仅允许继续原有检查。无设置沿用原权限和会员实际费率；独立基准按已验证的识别请求固定，含 0，保留高峰。必须同时验证上传、分析、WS 后续轮次、预留与多轮结算，避免与视频生成混淆。

0.4.62 [知识库日期复核与视频节点范围](changes/2026-12-29-date-retry-video-nodes.md)：节点名单默认不限；非空时仅允许已配置且匹配的本机编号，优先于会员白名单和账号显式启用。节点标识来自部署环境，上传与分析保持同一实例。

[官方主线 API Key 中继](changes/2026-12-19-upstream-main.md)与 OAuth 429 兜底分开。直连须账号显式设置 `codex_video_read_bridge=true`，且实际账号不要求本地帧审核。仍检查会员权限、模型、Codex 客户端限制和会员并发；仅 OAuth 占用 OAuth 视频并发槽。上游需要启用文件上传及视频识别。明确拒绝上传可按策略另选账号；上传结果不明或已成功不跨账号重放。未完成视频读取不能把普通文本当作已分析成功。

会员白名单仅绕过视频总开关，按已认证的会员 ID 匹配，保留账号与渠道管控、风控、并发、限频和计费。上传、分析、调度及 API 兜底使用同一权限。删除本人暂存文件仍按文件所有权校验。


[网关设置](../../frontend/src/components/admin/settings/VideoReadPolicyEditor.vue) 维护 [video_read_policy](../../backend/internal/service/setting_video_read_policy.go)。每位会员每分钟 1 次、同时 1 次，每个 OAuth 账号同时 1 次。识别及 API 兜底默认关闭。沿用 settings 表，无新迁移。单独保存的总开关关闭时优先于渠道和账号的启用项，未配置时保持官方开关优先级。

[共享 Redis](../../backend/internal/repository/video_read_limits.go) 在入口按会员计数一次，切号不重复计数。账号并发满可另选 OAuth，不触发 API。Q10 的普通账号兜底不会打开视频兜底。OAuth 429 兜底只有明确允许且不需要本地审核视频帧时，才允许把暂存视频发往同组 HTTPS API 渠道。见[场景与用例](changes/2026-12-17-upstream-v0.2.30.md)。

## Q27 按会员限制模型调用频率／保留

网关设置中的“模型调用频率限制”在现有 `settings` 表中保存 `model_request_limits`，无需迁移。未配置时启用 Luna 规则，`gpt-6-luna` 与 `gpt-5.6-luna` 每名会员滚动 60 秒合计最多 10 次。按会员 ID 和规则 ID 共享 Redis 计数，跨分组、Key、账号和节点。可编辑和停用，显式清空列表后不恢复默认值。正常读库时，本机保存后立即生效，其他节点在 5 秒内刷新。读取配置失败时沿用上一次成功加载的规则，冷启动时还没有快照则暂时放行。

客户端请求和入口已知的渠道映射按模型名精确匹配，忽略大小写。同一规则命中两次只计一次。通过限频检查即占一次，后续失败不返还，内部重试不再计数。超限时直接返回 HTTP 400，附带 `Retry-After`，并提示“Luna 调用频率受到限制，请在 N 秒后重试。”已建立的原生 WS 每轮独立检查，超限发出状态 400 的错误帧后以 1008 关闭连接。本地拦截不触发上游 429 重试或切号。匹配规则的 Redis 计数检查失败时返回 503。

实现见[功能索引](CUSTOMIZATIONS.md)。复验入口包括[规则有效性和快照](../../backend/internal/service/setting_model_request_limits_test.go)、[管理接口](../../backend/internal/handler/admin/setting_model_request_limits_test.go)、[三实例并发和 HTTP](../../backend/internal/handler/model_request_limit_test.go)、[WS 多轮和切号](../../backend/internal/handler/openai_gateway_ws_model_request_limit_test.go)和[设置页](../../frontend/src/views/admin/__tests__/SettingsView.spec.ts)。

## Q26 OpenAI 账号最大输入本地拦截／保留

按上游账号保存独立开关 `openai_input_limit_enabled` 和上限 `openai_max_input_tokens`。开关默认开启。旧账号和导入 JSON 未带开关时自动生效，明确关闭保留数值。未设置上限时默认 922,000 tokens，取自 [GPT-6.3 Astra 官方 API 最大输入](https://developers.openai.com/api/docs/models/gpt-6.3-astra)，各渠道实际可用窗口可能更小。启用后，账号内各模型共用 1 至 10,000,000 的整数上限。Responses、Chat Completions、Messages 和原生 Responses WS 每轮在转发前检查，预估输入严格大于上限才拒绝。本地拒绝不截断、不重试、不切号、不计入账号失败。保留已有上游错误处理。

本地估算可见文本、工具定义、参数、结果和可还原历史。媒体、密文、仅上游保存的历史和后续注入内容无法完整计入。见[变更历史](HISTORY.md#2026-12-15)。

## Q25 Responses 流心跳顺序／保留

首输出暂存时允许保活直写，提交后定时心跳须排在同一缓冲区的正文之后。合并官方时复验慢写、未闭合事件和首输出前切号。见[回归记录](changes/2026-12-12-sse-keepalive-order.md)。

## Q24 网关下游写入超时／保留

普通请求沿用启动配置（默认 120 秒）；仅 POST `/v1/images/generations` 和 `/v1/images/edits` 使用图片时限（默认 600 秒）。后台独立保存 0–3600 秒，0 关闭对应限制；保留单次写入／刷新语义、现有请求快照、旧客户端遗漏字段和 HTTP/2 独立流保护。见 [Q24 设置与验证](changes/2026-12-12-gateway-timeouts.md)。

## Q23 OpenAI OAuth 账号对话代理池／保留

仅允许独立 OpenAI OAuth 账号设置。开关默认关闭；开启时，每个新设备默认随机分配一个池内代理，也可按对话绑定或按列表轮询。绑定在共享 Redis 中按账号、范围和客户端身份隔离，命中续期 30 天。HTTP、WebSocket 和 Live 的对话连接须使用选定代理；后台 OAuth 刷新沿用原代理。普通账号详情只回显地址数量。

创建和编辑账号均可留空代理池。保存旧账号时自动剔除 `extra.quya_proxy_pool` 中明确关闭且无地址的占位。开启的代理池和实际地址只允许写入凭据。

后续合并 Q06 续聊、Q07 WebSocket、Q09 身份处理及 Q22 传输插件时，核对父响应映射、无标识时按客户端 API Key 共用绑定、WS 更换显式标识需重连、Live 重连验证原出口，以及不同代理之间的连接隔离。完整的配置变更语义、实现路径与验收记录见 [Q23 专题](changes/2026-12-11-account-proxy-pool.md)。

## 共享冲突热点

[官方 v0.2.34](changes/2027-01-01-upstream-v0.2.34.md)：

- Q01/Q03/Q10：渠道明确限制模型返回 404；诊断时保留入口限制、原始同步模式与 API 专用兜底资格，不能把临时繁忙混作永久不支持。
- Q07/Q10：原生 WS 握手按当轮模型和图片策略分类一次，初次拨号才允许跨号；续轮、绑定和转发后重连不重放首帧。保留 Q27 WS 错误帧与早断识别。
- Q11：OpenAI 安全预检 invalid_prompt 只留证，不计入封禁或发送违规邮件；继续保留会员和账号排除范围。

[官方 v0.2.33](changes/2026-12-28-upstream-v0.2.33.md)：

- Q07/Q10/Q25：流式 `usage_limit_reached` 按明确额度耗尽处理，跳过同号重试；首次 OAuth 429 后最多再换两个账号。直连 API Key 沿用普通换号上限。仅写过心跳时仍允许安全重试；已计量或已执行工具时，读断不能触发重放。指定 400 跨主机回退默认关闭，不用于显式 `ctx_pool`、视频和已进入 OAuth 429 预算的请求。见[流式回归](../../backend/internal/handler/openai_stream_usage_limit_failover_test.go)和[跨主机回归](../../backend/internal/handler/openai_request_filtered_test.go)。
- Q11：官方非生图上游拒答可能参与违规计数。保留指定用户、分组、模型及账号范围；白名单和排除账号在 OpenAI 上游安全事件中只留证，不参加后续累计。切号和同号重试均清除丢弃尝试的拒答标记。见[风控回归](../../backend/internal/service/content_moderation_quya_exclusion_scope_test.go)。
- Q15/Q16：合入官方 231 项价卡及图片计量修正，保留 Neon 元数据、隐式缓存修正、Astra 12 小时价格和显式覆盖；Gemini 3+ 原生文本搜索按实际查询和分组单价另计。

[官方 v0.2.32](changes/2026-12-22-upstream-v0.2.32.md)：Q02 的零新增和 8K 价格同时进鉴权快照 v30。Q18 自动重置关闭时按累计值展示，不附加倒计时。Q28 叠加视频套餐动态探测，区分暂时满载与无合格渠道。Q05/Q06/Q07/Q10/Q25 保留输出与计费边界，响应不完整、已有用量或密文拒绝时禁止通过删除字段重放。

[v0.2.30 视频桥接](changes/2026-12-17-upstream-v0.2.30.md)默认关闭。复验 Q01/Q02/Q03/Q07/Q10/Q23/Q26 时，检查 `backend/internal/service/codex_video_read_bridge_test.go` 的 `TestQuyaVideoReadPolicies` 和 `TestQuyaVideoReadOAuth429RetryBoundary`。该版本桥接只接受直连 OAuth 非流式请求；主线新增 API Key 中继后按 Q28 分流，先校验客户入口和输入上限，再走独立 HTTP 轮次。上传前创建文件收到普通 429 时沿用账号重试策略，上传后禁止重放整段视频。

Q08 [默认提示词身份](changes/2026-12-15-codex-prompt.md)使用 GPT-6。合并上游提示词时检查默认模板、Codex 模型清单和 Astra 旧模板匹配，保留客户显式内容和零新增规则。

Q10 补充：非生图请求的 OpenAI 上游报错消息含 `too many`（不区分大小写）也走账号已有的 429 策略，见[分类边界与回归](changes/2026-12-07-too-many.md)。不得重新走 OAuth 401 的凭据冷却，也不得增加额外重试预算。

Q07、Q10 的[指定 502 和 503 消息](changes/2026-12-14-oauth-retry-messages.md)也共用账号普通 429 的开关、次数、间隔和 API Key 兜底。502 匹配 `WebSocket payload exceeds`，503 匹配 `Our servers are currently overloaded`。本地 WS 发送前拒绝请求体时，同账号 HTTP 重试计入已有次数。

`backend/internal/service/openai_gateway_forward.go`、`backend/internal/service/openai_gateway_response_handling.go`、`backend/internal/service/openai_gateway_passthrough.go`、`backend/internal/handler/openai_gateway_handler.go`、`backend/internal/service/account.go`、`backend/internal/repository/scheduler_cache.go`、`backend/internal/service/billing_service.go` 及账号/分组前端组件同时承担多个编号的行为。解决一个函数的冲突后，要核对所有涉及编号，不能“保住429，却丢掉零新增或防重放”。

模型价格、tool_calls、审核哈希按上表采用官方优先；其他业务规则默认保留 Quya 语义。官方完整覆盖某一项时，应把编号标为“由官方承接”，记录等效性测试和替代提交，而不是无记录地删除。

## 数据库与文档边界

- 官方 v0.2.34：[255_recreate_ops_alert_silences.sql](../../backend/migrations/255_recreate_ops_alert_silences.sql) 补建告警静默表与索引；不重跑旧 037。

- 官方 v0.2.32：`backend/migrations/253_group_image_price_8k.sql`，可空 8K 单价；与 Q17 迁移按完整文件名并存。
- Q17：`backend/migrations/253_quya_subscription_renewal_activations.sql`，续购激活回执表。
- Q02：`backend/migrations/254_group_openai_zero_prompt_injection.sql`，`groups.openai_zero_prompt_injection`。
- 官方 v0.2.33 新增 [254_allow_8k_image_usage.sql](../../backend/migrations/254_allow_8k_image_usage.sql)，放宽 `usage_logs` 图片尺寸约束以支持 8K，保留视频豁免。两份 254 与两份 253 均按完整文件名登记，勿重命名或改写旧迁移。发布前分别核验主库和逻辑备库的约束与账本。
- Q23：配置复用 `accounts.credentials`，运行时绑定使用 Redis，无 SQL 迁移。
- 近期账号开关保存在既有 `accounts.extra`。Q06 的两次补丁没有数据库迁移。
- Q27 的规则保存在 `settings` 表中，计数按会员和规则 ID 保存在共享 Redis 中。不新增表或字段。
- 以上是代码所需结构，不是任何服务器已执行迁移的证明。后续官方 SQL 编号、Ent schema 与已执行校验和需单独核对，不能改写已执行迁移来消除冲突。
- 完整净差异路径、Ent 生成文件、发布模板及辅助文档另见 [差异清单](UPSTREAM-DIFF-MANIFEST.md)。路径存在不等于功能归属；已上游化的文件不重复列为自有实现。

## Q29 OpenAI API Key 请求压缩

2026-12-18 [Q29 OpenAI API Key 请求压缩](changes/2026-12-18-api-key-zstd.md)。默认关闭，合并时检查调度快照、HTTP 压缩和账号开关独立保存。

2026-12-18 [Q29 压缩回退](changes/2026-12-18-api-key-zstd.md)。单次请求明确拒绝 Zstd 时原文重试一次，不暂停后续压缩。

## Q30 GPT 成功响应的标准用量补全

0.4.66 [空完成与用户白名单](changes/2026-12-30-empty-response.md)：成功判定先于估算和转发；只有推理、元数据或空终态时保留上游实际用量，默认不扣会员。重试仍受既有派发、用量、工具执行、续聊和总切号预算约束。Q11 白名单和全局只记日志名单独立。

2026-12-24 [实现、验证和发布](changes/2026-12-24-gpt-usage-fallback.md)。上游实报优先，含明确零值、先前帧及延迟到达的 Chat 用量。GPT 对话正常结束且有可计量输出时，缺失才估算。按同一份计数返回及结算，倍率不得换算成 Token 数。保留 Q04、Q05 恢复边界。无新配置或数据库迁移。

## Q31 API Key Zstd 并发和运行统计

[配置、统计口径及验证](changes/2026-12-24-api-key-zstd-stats.md)。每个进程默认 16，可设 1–32；共用计数，动态下调要等待在途压缩自然结束，不排队。保留 Q29 逐账号开关，Q07 的 HTTP 回放和账号探测共用额度。按上游账号聚合最近 60 个分钟桶，首次压缩和原文回退分别计数，切勿把原文重发重复计入分母。配置复用 settings，统计使用共享 Redis，无数据库迁移。

## Q32 分组巡检、自动暂停、复检与转组

0.4.63 [分组巡检并发设置](changes/2026-12-29-group-concurrency.md)：普通巡检和手动恢复独立保存 `account_concurrency`（默认 4，可选 8、16、32）与 `parallel_checks`（默认关闭）。自动复检、单号恢复分别沿用对应策略。并行只作用于独立项目，复核仍按顺序，结果按配置顺序汇总，同号一轮只处置一次。

0.4.62 [知识库日期复核与视频节点范围](changes/2026-12-29-date-retry-video-nodes.md)：普通巡检和手动恢复分别保存 knowledge_date_retries，默认 0，额外 1–3 次。首次明确命中旧年份才复核，任一次正常立即通过，无法判断不判降智；全命中才判该项失败。

0.4.61 独立答题[答错后复核一次](changes/2026-12-29-answer-retry.md)：仅独立答题可设 answer_retry_once，普通和手动恢复分别保存，默认关闭。开启时同一账号和模型用 max 复核原题一次，替代随机模式的换题。两次明确错误才计当轮该项降智，不复核无法判断的答案。

Q32 0.4.60 [手动检测恢复](changes/2026-12-28-group-recovery.md)：按来源组保存恢复配置，批量和账号页单号均须全部所选项通过。新转组保留原绑定与优先级，旧转组须预览当前绑定和保存的目标组合。保护人工暂停，沿用调度事件和租约，无迁移。

[转组后启用同步调用](changes/2026-12-27-group-reassign-sync.md)：`enable_sync_on_reassign` 缺省关闭，只能和目标分组一起启用。成功自动转组时在同一事务解除 Q03 的账号限制，失败或未转组时保持原样。不得改变调度状态、Q04 同步转流式或 Q07 WS 设置。

[暂停后自动复检](changes/2026-12-25-group-recheck.md)默认关闭，仅自动暂停可启用。按账号等待指定分钟数，明确正常才恢复，失败或不确定继续等待；手动暂停、其他组和旧规则的暂停不接管。与常规巡检独立计时，复用现有租约与调度事件，无迁移。

[自动转组](changes/2026-12-25-group-reassign.md)与暂停互斥。只在确认降智后替换全部原绑定，保留已有目标的优先级；已暂停账号不转组。判定落库时复核策略、账号、成员关系、目标可用性及隐私限制，原子提交历史与新旧分组的调度事件。

[判断依据、配置及验证](changes/2026-12-24-group-degrade-check.md)。保留 OAuth 范围、独立答题、快检可选复核、连续失败确认、跨节点互斥及手动恢复保护。答题仅跳过已验证的辅助帧；response.metadata、生命周期和答案仍校验响应 ID，答题必须有完整终帧和有效用量。默认关闭、仅标记。无迁移。

[双选巡检](changes/2026-12-28-group-dual-check.md)：快检固定 6.2，答题和复核用 6.3。both 中任一项降智就判本轮降智，两项均正常才可恢复。保留原快检复核，不能与双选叠加。分糖及黑袋题随机排序，答题须两道明确错误才判失败。

[固定题型与文本检测](changes/2026-12-28-group-checks.md)：原三种方式继续兼容。未开启同题复核时固定题只问一次，随机仍按两题规则。知识库日期命中 2024 或 2025 即失败，叮咚鸡不含“狗”即失败。0.4.57 起仅[知识库日期 xhigh](changes/2026-12-28-knowledge-date-effort.md)，独立答题和叮咚鸡仍用 6.3 low。四项可自由组合，任一明确失败整轮失败，全部通过才正常。每账号每轮一次处置，无迁移。

0.4.58 [账号列表降智原因](changes/2026-12-28-account-degrade-reasons.md)：读取最近明确标记的 message，组合检测保留各项失败，检测分组按标记显示。知识库仅记录实际匹配到的固定年份，兼容未保存具体年份的旧标记。

0.4.59 [按检测项选择模型与档位](changes/2026-12-28-group-check-profiles.md)：快检固定，答题、知识库日期及叮咚鸡按组独立设置；仅快检的可选答题复核使用答题项配置。缺省值沿用 .58。验证旧格式、profiled、复检和非法快检配置。

## Q33 个人余额提醒

自 `0.4.53-quya.1` 起，[个人资料页](../../frontend/src/views/user/ProfileView.vue)进入时调用 `fetchPublicSettings(true)`，与用户资料并行刷新。以最新公开设置的总开关和默认阈值为准，不沿用旧 HTML 注入值；资料刷新成功且总开关开启才显示个人设置卡片。见[旧设置回归](../../frontend/src/views/user/__tests__/ProfileView.spec.ts)。此修复不改变系统开关或用户授权。

[个人资料与通知规则](changes/2026-12-26-balance-notify.md)。系统总开关 `balance_low_notify_enabled` 优先。个人固定金额范围 0.01–999999999999.99，最多两位小数。主邮箱须显式选择且当前已验证；原有额外邮箱继续按验证、启用状态筛选并去重。保存设置或变更额外邮箱后使该用户的 API Key 鉴权缓存失效，发送前复核。

仅在实际扣余额使余额从大于等于阈值变为低于阈值时提醒。保留原邮件模板与按扣款去重的规则。合并时不能把旧默认值 `balance_notify_enabled=true` 当作主邮箱授权；`fixed_main` 仅作内部标记，对外仍为 `fixed`。复用现有用户字段，无迁移。
