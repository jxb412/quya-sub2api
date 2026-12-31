# Quya 自定义功能索引

核对日期为 2027-01-01，Quya `0.4.68-quya.1` 比较基线为[官方 v0.2.34](changes/2027-01-01-upstream-v0.2.34.md)（`73c6954c4`）。下表按 [台账](REGISTER.md) 的稳定编号列出 33 项合并时需核对的行为，包括已由官方实现的部分。Q27 对应应用提交 `85d7691d453c`。各次替代、撤销、验证和发布记录见 [历史](HISTORY.md)。查看所有文件及纯格式差异可用 [净差异清单](UPSTREAM-DIFF-MANIFEST.md)。

## 请求入口与传输

| 编号 | 范围 | 合并时保留的行为 | 核对入口 |
| --- | --- | --- | --- |
| Q01 | OpenAI 账号准入 | 仅限 Responses 和仅限 Codex 客户端分别设置。API Key、粘性会话和续聊均检查，最终转发前再核对。 | [入口策略](../../backend/internal/service/openai_inbound_routing.go) · [调度快照](../../backend/internal/repository/scheduler_cache.go) |
| Q02 | 分组零新增提示词 | 默认关闭。开启后保留用户原文，不补模板、工具说明或占位文本，重试和续聊沿用同一策略。 | [提示词策略](../../backend/internal/service/openai_prompt_policy.go) · [迁移 254](../../backend/migrations/254_group_openai_zero_prompt_injection.sql) |
| Q03 | 账号禁用同步 | 默认关闭。根据客户原始 `stream` 判定，后续上游改用 SSE 或 WS 也须遵守。 | [策略测试](../../backend/internal/service/openai_disable_sync_test.go) · [入口测试](../../backend/internal/handler/openai_disable_sync_test.go) |
| Q04 | API Key 同步转上游 SSE | 默认关闭。通过 Q03 后优先于 `ctx_pool`，对客户仍返回同步 JSON，只结算一次。 | [Responses](../../backend/internal/service/openai_sync_upstream_stream.go) · [Chat](../../backend/internal/service/openai_sync_upstream_chat.go) |
| Q05 | 非流式输出恢复 | 正常 EOF 缺终态且已有正文时返回 `incomplete`，优先使用实际上报用量。超时和连接重置单独处理。 | [恢复](../../backend/internal/service/openai_nonstream_recovery.go) · [结算测试](../../backend/internal/service/openai_nonstream_recovered_billing_test.go) |
| Q06 | 加密历史与续聊 | 保留有效父响应或重建可验证历史。明确加密拒绝时同渠道最多恢复一次，已输出、已计量或已派发的请求受重放保护。真实上游验收仍见专题。 | [历史恢复](../../backend/internal/service/openai_encrypted_history_recovery.go) · [专题](changes/2026-12-06-encrypted-recovery.md) |
| Q07 | HTTP 转上游 WS | 按账号显式启用 `ctx_pool`。默认每次 5 秒、额外 3 次。预热和重试共享建连额度，复用免扣。保留 403 递增暂停、握手限流、同号同代理 HTTP 回退与已派发保护。 | [传输](../../backend/internal/service/openai_http_ws_transport.go) · [建连额度](changes/2026-12-13-ws-dial-budget.md) · [握手限流](changes/2026-12-13-ws-handshake-limits.md) |
| Q08 | Codex 默认提示词 | 内置身份为 GPT-6。GPT-6.2 Sol 和 Astra、GPT-6.3 Astra 使用稳定的 developer 前缀，保留开头的工具声明和配置更新。尊重用户显式指令，续聊不重复补入，Q02 优先。 | [前缀适配](../../backend/internal/service/openai_codex_stable_instructions.go) · [模板变更](changes/2026-12-15-codex-prompt.md) |
| Q09 | OAuth 与插件身份 | 改写前记录客户端身份，插件私有头在消费或回退时剥离，稳定会话按 API Key 隔离，切号保留首次会话标识。 | [身份采集](../../backend/internal/server/middleware/client_identity.go) · [插件接口](../../backend/internal/service/plugin_client_identity.go) |

## 调度、审核与模型兼容

| 编号 | 范围 | 合并时保留的行为 | 核对入口 |
| --- | --- | --- | --- |
| Q10 | OAuth 限流与兜底 | 默认同号额外重试 3 次、间隔 500 毫秒。指定 502、503 及 `too many` 错误共用预算。可选同组 API Key 兜底默认关，最多两个不同账号各一次。 | [账号策略](../../backend/internal/service/openai_oauth429_policy.go) · [重试入口](../../backend/internal/handler/openai_oauth429_retry.go) · [错误范围](changes/2026-12-14-oauth-retry-messages.md) |
| Q11 | 风控适用范围 | 用户白名单优先排除本地会员；指定用户留空时覆盖其余用户，与分组、模型、账号条件取交集。账号、凭据类型、套餐取并集，[TEAM 范围](changes/2026-12-28-team-plan-scope.md)仅含 team 与两个自助 Business 套餐，排除账号优先，换号和异步审核均复核。 | [账号范围](../../backend/internal/service/content_moderation_accounts.go) · [用户范围](changes/2026-12-13-moderation-users.md) |
| Q12 | 审核内容哈希 | 文本、图片沿用官方哈希，继续执行 Q11。旧版按 Key 或会话隔离的哈希已撤销。 | [内容审核](../../backend/internal/service/content_moderation.go) · [审核输入](../../backend/internal/securityaudit/prompt_types.go) |
| Q13 | 工具调用 | 官方实现处理缺省索引、对象参数和 commentary。本地同步聚合保持调用与结果对应，不执行未完成的调用。 | [协议转换](../../backend/internal/pkg/apicompat/) · [聚合测试](../../backend/internal/service/openai_sync_upstream_chat_test.go) |
| Q14 | Codex 明文上下文 | 保留 `browser_tabs`，与官方终端上下文兼容。缺少调用 ID 且同名工具有歧义时，避免错误配对。 | [上下文处理](../../backend/internal/handler/openai_page_context.go) · [回归测试](../../backend/internal/handler/openai_standalone_context_test.go) |
| Q15 | 模型、推理档位与价格 | GPT-6.3 Astra 等采用官方完整价卡。保留 Gemini 补充模型、Antigravity 档位规则、缓存时长明细和管理员显式零价。 | [价格解析](../../backend/internal/service/model_pricing_resolver.go) · [模型目录](../../backend/internal/service/codex_antigravity_tiers.go) · [官方合并](changes/2026-12-12-upstream-v0.2.29.md) |
| Q16 | 图片模型 | 图像 2.6 系列、flare 和 sunburst 别名、格式、遮罩和计费按官方实现核对。生图和编辑保留实际错误码。 | [图片网关](../../backend/internal/service/openai_images.go) · [模型测试](../../backend/internal/service/openai_images26_test.go) |

## 订阅、运维与插件

| 编号 | 范围 | 合并时保留的行为 | 核对入口 |
| --- | --- | --- | --- |
| Q17 | 原生订阅提前启用 | 默认关闭。核验购买码、期限、分组及回执，事务内幂等激活一份续购，兼容旧请求结算。PHP 专用重开接口已撤销。 | [提前启用](../../backend/internal/service/subscription_native_reset.go) · [迁移 253](../../backend/migrations/253_quya_subscription_renewal_activations.sql) |
| Q18 | 订阅额度自动重置 | 默认关闭。禁用时不启动周期重置队列，保留累计用量，用户主动续购仍由 Q17 控制。 | [订阅服务](../../backend/internal/service/subscription_service.go) · [默认行为测试](../../backend/internal/service/subscription_auto_reset_disabled_test.go) |
| Q19 | 共享 Redis 并发 | 重启或回滚时按进程处理并发槽位，保留其他实例的有效状态。 | [并发缓存](../../backend/internal/repository/concurrency_cache.go) · [启动测试](../../backend/internal/repository/concurrency_cache_startup_test.go) |
| Q20 | 用量查询 | 多 Key 最多 100 个并逐项验权。列表、汇总、趋势及缓存统一过滤，时间区间保留输入精度，结束边界不包含在内。 | [用量接口](../../backend/internal/handler/usage_handler.go) · [时间解析](../../backend/internal/pkg/timezone/datetime.go) · [多 Key 测试](../../backend/internal/repository/usage_log_repo_multikey_test.go) |
| Q21 | 安装、数据库与发行 | 安装和数据库初始化独立控制，默认均关闭。保留 Quya 更新来源、管理员文档链接、镜像标签、amd64 构建和回滚方式。 | [启动入口](../../backend/cmd/server/main.go) · [发行流程](../../.github/workflows/release.yml) · [版本与回滚](../../frontend/src/components/common/VersionBadge.vue) |
| Q22 | Codex Native Transport 与 BPS | 保留插件身份、指纹和会话隔离、工具兼容及侧车。BPS 和用量覆盖默认关闭，启用用量覆盖会改变宿主收到的缓存拆分，可能影响计费。 | [插件配置](../../contrib/codex-native-transport/src/config.rs) · [用量覆盖](../../contrib/codex-native-transport/src/resistor.rs) · [侧车](../../contrib/bps-auth/) |
| Q23 | OAuth 对话代理池 | 独立 OpenAI OAuth 账号按设备、对话或轮询分配。默认关闭。共享绑定命中续期 30 天，HTTP、WS、Live 统一出口，后台刷新沿用账号原代理。 | [对话代理](../../backend/internal/service/quya_conversation_proxy.go) · [代理池专题](changes/2026-12-11-account-proxy-pool.md) |
| Q33 | 个人余额提醒 | 进入个人资料时刷新总开关和默认阈值，用户自主设置是否开启及金额。主邮箱须主动选择并通过验证。保留已验证的额外邮箱，合并去重。实际扣余额跌破阈值才发送，充值恢复后可再次触发。 | [页面刷新](../../frontend/src/views/user/ProfileView.vue) · [个人设置](../../frontend/src/components/user/profile/ProfileBalanceNotifyCard.vue) · [收件规则](../../backend/internal/service/balance_notify_profile.go) · [兼容与验收](changes/2026-12-26-balance-notify.md) |

## 网关时限与本地拦截

| 编号 | 范围 | 合并时保留的行为 | 核对入口 |
| --- | --- | --- | --- |
| Q24 | 下游单次写入超时 | 普通请求默认 120 秒，仅 POST 生图和图片编辑默认 600 秒。两项均可设 0–3600 秒，0 关闭对应时限。 | [路由](../../backend/internal/server/http.go) · [配置与验证](changes/2026-12-12-gateway-timeouts.md) |
| Q25 | Responses 保活 | 首输出暂存时允许直写心跳。提交后心跳排在已缓冲的事件尾部之后，不能截断 JSON 或影响首输出前切号。 | [流写回](../../backend/internal/service/openai_gateway_response_handling.go) · [慢写测试](../../backend/internal/service/openai_gateway_keepalive_order_test.go) |
| Q26 | OpenAI 账号最大输入 | 默认开启，未设上限时为 922,000 tokens，账号可调或关闭。按可见内容估算，严格超过才拦截。保留原文，不重试、不切号，原生 WS 每轮检查。 | [账号配置](../../backend/internal/service/account_openai_input_limit.go) · [输入估算](../../backend/internal/service/openai_local_input_limit.go) · [账号界面](../../frontend/src/components/account/OpenAIInputLimitField.vue) |
| Q27 | 每位会员的模型调用频率 | 网关按会员和规则共用滚动窗口，跨分组、API Key、账号及共享 Redis 的实例。默认 `gpt-6-luna` 和 `gpt-5.6-luna` 合计 60 秒 10 次。HTTP 按请求、原生 WS 按轮计数，内部重试不重复扣，超限返回 400 并提示等待秒数。 | [网关配置](../../backend/internal/service/setting_model_request_limits.go) · [计数逻辑](../../backend/internal/service/model_request_limiter.go) · [Redis 滚动窗口](../../backend/internal/repository/model_request_counter.go) · [设置界面](../../frontend/src/components/admin/settings/ModelRequestLimitsEditor.vue) |
| Q28 | 视频识别与 429 兜底 | [多视频、参考图片与会员限额](changes/2026-12-29-video-media.md)；[分组视频识别与独立倍率](changes/2026-12-29-group-video-read.md)；关闭优先于会员白名单，默认跟随有效费率。[可按节点限制](changes/2026-12-29-date-retry-video-nodes.md)，默认不限。识别和 API 兜底默认关闭。API Key 直连须逐账号显式启用，不能绕过独立的 429 兜底开关或本地帧审核。白名单允许指定会员在总开关关闭时使用。按会员和 OAuth 账号限制并发，会员频次按滚动 60 秒计。上传前可按策略切换，上传后不重放整段视频。 | [设置](../../frontend/src/components/admin/settings/VideoReadPolicyEditor.vue) · [并发](../../backend/internal/repository/video_read_limits.go) · [API 兜底](../../backend/internal/service/openai_video_api_fallback.go) |
| Q29 | API Key 请求压缩 | 按账号开启 Zstd，默认关闭。明确拒绝压缩时仅本次用原文重试一次。 | [Q29 OpenAI API Key 请求压缩](changes/2026-12-18-api-key-zstd.md) |
| Q30 | GPT 对话用量补全 | [空完成与用户白名单](changes/2026-12-30-empty-response.md)；仅成功且有输出、上游全程未报数字时估算。标准用量与计费使用一致的计数。 | [规则及回归](changes/2026-12-24-gpt-usage-fallback.md) |
| [Q32](changes/2026-12-28-group-checks.md) | OpenAI 分组巡检 | [分组巡检并发设置](changes/2026-12-29-group-concurrency.md)：账号并发默认 4，可选 8、16、32；单账号多项并行默认关。快检、独立答题（随机或固定，可选[答错后复核一次](changes/2026-12-29-answer-retry.md)）、[知识库日期 xhigh](changes/2026-12-28-knowledge-date-effort.md)（可选[异常复核](changes/2026-12-29-date-retry-video-nodes.md)）和叮咚鸡可组合，快检外可[按项选择模型及档位](changes/2026-12-28-group-check-profiles.md)，连续失败后的[账号原因标记](changes/2026-12-28-account-degrade-reasons.md)、暂停或自动转组。暂停复检和转组后启用同步调用分别可选，默认关闭。 | [手动检测恢复](changes/2026-12-28-group-recovery.md) · [判断规则](changes/2026-12-24-group-degrade-check.md) · [复检恢复](changes/2026-12-25-group-recheck.md) · [转组同步调用](changes/2026-12-27-group-reassign-sync.md) |
| Q31 | API Key Zstd 并发与统计 | 每进程默认并发 16，可设 1–32；按集群统计压缩、跳过、回退、请求体大小和耗时。 | [规则及回归](changes/2026-12-24-api-key-zstd-stats.md) |

Q26 按上游账号限制单次输入大小，Q27 按会员限制指定模型的请求次数。Q27 的规则存入现有 `settings` 表的 `model_request_limits` 配置项，清空数组后不再应用默认规则。Q10 管理上游报错后的重试，不处理 Q27 的本地拒绝。

v0.2.33 的 [8K 用量约束](../../backend/migrations/254_allow_8k_image_usage.sql)与 Q02 的零新增提示词均使用迁移编号 254。两份 SQL 按完整文件名分别核对，见[迁移台账](REGISTER.md#数据库与文档边界)。
