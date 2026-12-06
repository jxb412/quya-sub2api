# Quya 自定义功能维护说明

更新日期：2026-12-06。本文供代码维护和上游合并使用，不是客户使用文档，也不表示所述候选代码已经部署。

自有修改已单独归档到 [Quya维护档案](quya/README.md)：[当前行为台账](quya/REGISTER.md)、[历史及失效方案](quya/HISTORY.md)、[官方合并规则](quya/MERGE-GUIDE.md) 和 [完整差异路径](quya/UPSTREAM-DIFF-MANIFEST.md)。后续合并先核对台账，本文继续保留详细专题说明。

本次代码核对快照为 `fdc0348dd`；官方合并点是 `1e0392afa`。12月6日 `5e107996f`、`fdc0348dd` 两次修复只完成本地提交、回归和编译，尚未推送、构建容器镜像或部署，见 [独立记录](quya/changes/2026-12-06-encrypted-recovery.md)。

当前从 Quya `f2eac6211` 合入官方 `v0.2.27`（`4f41f253f`），候选版本为 `0.4.31-quya.1`。保留订阅重置、分组零新增提示词、账号禁用同步调用、API Key 同步请求使用上游流式及非流式响应恢复等功能；工具调用协议修复以官方实现为主。2026-12-01 建立普通 OAuth 429 原账号最多三次重试、随后有限换号且不新增冷却的策略。2026-12-02 在此基础上增加账号级重试开关、次数和 API Key 专用兜底，缺省配置保持原行为；实际发布以提交、镜像摘要和验证记录为准。

官方仓库：https://github.com/Wei-Shaw/sub2api

本项目仓库：https://github.com/jxb412/quya-sub2api

## 维护原则

- 官方已完整覆盖的模型、价格和协议修复以官方实现为主；Quya 的业务开关、调度限制、订阅规则及其他定制继续保留。
- 判断是否被官方替代，要比较行为和测试，不能仅凭相似函数名删除本地逻辑。
- 账号限制必须贯穿调度快照、候选过滤、粘性会话、批量调度和最终转发；仅保留后台开关并不足够。
- 客户请求模式、上游传输方式和计费来源分别记录。客户端非流式不等于上游也必须非流式。
- 本文只包含仓库内代码信息，不保存运行环境的凭据、账号名单或连接配置。

## 2026-12-06：加密历史的通用错误恢复

详见 [加密内容恢复与边界](QUYA-ENCRYPTED-CONTENT-20261206.md)。此前 12 月 4 日候选已取消且未部署；本次单独实现通用恢复。参考官方 PR #9220 / #9192，HTTP/SSE、同步聚合和原生 WS 转发在确认解密错误后采用同账号最多一次恢复；先恢复已验证文本封装，再按结构清理无法使用的历史密文。保留普通文字、工具调用关系及真实工具结果，不限定客户、工具名称或密文数量。仅有密文且无法恢复的工具结果不伪造成空结果。

已输出、失败终态已含有效输出、已计量、请求取消或 `ctx_pool` 已派发时禁止重放；请求级失败不降低账号调度健康。混合 Agent/工具错误不把无关 reasoning 记入失效缓存。透传仅修正错误分类和用量保留，维持不改写请求的约定。管理员诊断只记有界摘要、固定策略和计数；清理未知历史可能损失旧上下文，不等同于解密成功。不能保存客户正文、密文和凭据，也不能把本地模拟通过写成真实上游已验收。无数据库迁移。

## 2026-12-02：官方 v0.2.27 合并

详细冲突及验证记录见 [v0.2.27 合并记录](QUYA-UPSTREAM-0.2.27-20261202.md)。后续合并必须保留这些组合语义：

- 官方审核排除账号优先于 Quya 的账号 ID、账号类型和套餐类型范围；延后审核必须绑定实际选中的账号。范围外放行不等于内容已通过审核，不能缓存该结果后跳过下一账号的检查。
- 官方 HTTP 连接重置只额外重试一次；Quya `ctx_pool` 已尝试发送生成时禁止重放，已经观测到可计费用量时保留结果并停止内层重试与处理器换号。账号级普通 429 次数、API Key 专用兜底预算、不新增普通 429 冷却的规则不变。
- 官方隐藏自动模式开关与分组零新增提示词是两个独立参数。保留上游原有模型元数据，零新增提示词继续清理本地补出的提示词；模型白名单仍优先，不能用隐藏模式开关绕过白名单。
- Codex 无 `call_id` 的 agent 上下文采用官方通用名称处理；Quya 已有的真实工具结果、歧义工具历史和重复 JSON 字段保护继续保留。
- 调度缓存减少重复写入后，所有 Quya 配置字段及显式 `false` 仍须完整投影；改变策略必须触发快照更新。
- Gemini Argon/Carbon 采用官方正式价格，保留 Neon/Hydrogen 隐式缓存计费与其他自定义模型、图像别名处理。没有新增数据库迁移。

## 2026-12-02：账号级 OAuth 429 策略

目的：允许按渠道调整瞬时 429 的重试成本，并选择在 OAuth 失败后改用同分组的 API Key 账号。OpenAI OAuth/SetupToken 账号使用已有 `accounts.extra` 中的 `openai_oauth_429_retry_enabled`、`openai_oauth_429_retry_count` 和 `openai_oauth_429_api_key_fallback_enabled`；缺省为开启同号重试、额外三次、关闭 API Key 专用兜底。重试开启时次数为 1～10，关闭时有效次数为 0，间隔仍为 500 毫秒。

API Key 兜底关闭时保留原最多两次切号；开启时，当前 OAuth 同号重试结束后仅允许同组合格 API Key，最多两个不同账号各派发一次，不叠加 API Key 池同号重试，也不再退回 OAuth。明确 quota 429 跳过同号重试并保持真实配额限制。普通 429 不新增冷却、不清已有 quota，所有分组/模型/入口/风控和防重放限制仍生效。

配置必须保留到调度快照，API Key 专用模式和预算必须在当前请求内固定，不能被后续 API Key 配置重置。无新增数据库表、字段或迁移。完整语义、代码位置和验证要求见 [账号级 OAuth 429 维护规则](QUYA-ACCOUNT-OAUTH429-POLICY-20261202.md)。

## 2026-11-28：账号禁用同步调用

目的：让不适合承接同步请求的 OpenAI 账号只接收允许的请求，同步请求由其他合格账号承接。

后台新增、编辑和批量编辑账号时，提供“禁用同步调用”，位置邻近“仅允许 Responses 入口”。支持 OpenAI OAuth、SetupToken 和 API Key 账号。配置保存于已有 JSON 字段 `accounts.extra.openai_disable_sync`，默认关闭；没有该字段的旧账号维持原行为。

行为边界：

- Responses、Chat Completions、Messages 按客户端原始 `stream` 判断。`stream=false` 或省略时属于同步调用；开启限制的账号退出候选池。
- 后续把请求转换为上游 SSE 或 WS，不会把原来的同步请求变成可使用受限账号的请求。
- 原生 WS 不属于 HTTP 同步请求。旧式 compact 同步调用受限制；原生流式 compact 按其客户端模式判断。
- token 计数辅助请求、独立图片接口和独立视频接口不在本次限制范围内；通过 Responses 发起的图片生成遵循该 Responses 请求的模式。
- 没有符合条件的账号时返回现有无可用账号结果，不绕过设置。`previous_response_id` 等已有绑定约束继续生效，不能为了换号破坏续聊关系。
- 新建和单个编辑可以从完整 `extra` 对象删除关闭的标记；批量编辑采用增量合并，关闭时必须显式写入 `false`。

主要代码：

- `backend/internal/service/openai_inbound_routing.go`
- `backend/internal/service/openai_account_scheduler.go`
- `backend/internal/service/openai_gateway_scheduling.go`
- `backend/internal/service/openai_http_ws_policy.go`
- `backend/internal/handler/openai_gateway_handler.go`
- `backend/internal/handler/openai_chat_completions.go`
- `backend/internal/handler/openai_gateway_count_tokens.go`
- `backend/internal/repository/scheduler_cache.go`
- `frontend/src/components/account/CreateAccountModal.vue`
- `frontend/src/components/account/EditAccountModal.vue`
- `frontend/src/components/account/BulkEditAccountModal.vue`

合并关注点：调度缓存中的 `openai_disable_sync` 必须保留；重构转换顺序时不能丢失客户端原始模式；批量关闭必须有覆盖旧值的语义。新增开关与 `openai_responses_only`、`codex_cli_only` 相互独立，可叠加使用。

## 2026-11-28：API Key 同步请求使用上游流式

目的：部分兼容上游的同步接口响应不稳定，而流式接口能够正常返回内容。管理员可按账号选择上游 HTTP SSE，网关汇总后仍向同步客户端返回一个标准 JSON 响应。

后台新增、编辑和批量编辑 OpenAI API Key 账号时，提供“同步请求使用上游流式”。配置保存于已有 JSON 字段 `accounts.extra.openai_sync_upstream_stream`，默认关闭，不新增数据库表或列。OAuth、SetupToken 和其他平台账号不适用。编辑时保留其他 `extra` 配置，批量关闭时显式写入 `false`。

行为边界：

- 适用于 Responses、Chat Completions、Messages 的 HTTP 非流式文本请求，包括协议转换和 Chat Completions 回退。仅修改发送给上游的请求体：设置 `stream=true`，Chat Completions 同时请求 `stream_options.include_usage=true`。
- 客户端原始 `stream`、同步调度限制和用量日志中的客户端请求类型保持原值。返回 JSON 的结构仍与客户端使用的入口一致。
- “禁用同步调用”优先；两个开关都打开时，同步请求跳过该账号。对于本开关适用的同步请求，HTTP SSE 优先于账号 `ctx_pool`；客户端流式请求及原生 WebSocket 继续采用原有策略。
- 不改变 compact、`background=true` 后台任务、独立图片和视频请求。此开关不扩展模型能力，也不撤销原有模型过滤、入口限制或风控。
- 用量优先采用上游报告值，显式数值 `0` 有效。有效结果缺少用量时，按本地可观察的输入和输出估算 token，进入现有价格、倍率、余额或订阅结算；不虚构缓存命中或不可见推理 token。
- 响应体成功读到 EOF，但未收到有效终态且已收到可恢复正文时，保留正文并按实际或估算用量结算；无可用输出时返回错误。恢复规则与下面的中断处理保持一致，不在客户响应增加估算说明。

管理员服务日志 `openai.sync_upstream_stream` 区分客户端同步与上游流式，记录账号 ID、上游 HTTP 状态及是否收到 SSE，不记录请求正文、认证信息或完整上游 URL。缺用量估算通过 `openai.sync_upstream_usage` 记录 `usage_source=local_estimate`；中断恢复另沿用 Ops 诊断。不能仅凭客户端日志中的“同步”判断上游是否使用 SSE。

主要代码：`backend/internal/service/openai_sync_upstream_stream.go`、`backend/internal/service/openai_http_ws_policy.go`、`backend/internal/service/openai_plugin_transport.go`，以及普通/透传 Responses、Chat Completions、Messages 的请求构造和响应聚合实现。前端入口与“禁用同步调用”共用新增、编辑、批量编辑账号弹窗。

合并关注点：账号快照必须保留新配置；协议转换前后不得丢失原始客户端模式；SSE 聚合必须有大小和读取边界，完整终态、显式失败、断流有正文、断流无正文、缺 usage 和显式零 usage 分别验证。开关不保证响应更快，也不能消除客户端或前置代理的等待超时。

## 2026-11-28：非流式请求的 SSE 中断恢复与计费

目的：上游响应体成功读到 EOF，但缺少完整终态时，尽量保留已收到的有效结果，并让计费沿用现有流程。普通 Responses 转发和透传路径均处理这种情况。

这里处理“客户端等待一个完整 JSON，而上游返回 SSE”的兼容链路，包括上面的账号开关启用的链路。调用上游 SSE 后再聚合为 JSON，会增加网关聚合开销，客户端仍需等待整次请求结束；它不能自动消除客户端或代理的总超时。

读取边界：该恢复不覆盖所有网络断流。HTTP 读取返回 `io.ErrUnexpectedEOF`、连接重置、超时或响应超限等错误时，仍走现有读取错误处理；不能将这些错误与成功读完但缺终态混同，也不能承诺此类连接异常都能返回已收到的部分正文。

恢复规则：

- 没有有效终态但存在可用输出时，聚合为标准 Responses 对象，HTTP 状态为 `200`，响应 `status` 为 `incomplete`，不伪造 `completed`。
- 按输出索引和条目 ID 合并完成条目与未结束的文本；保留开始事件中的文本前缀和后续增量，完整 done 文本优先，避免重复拼接。
- 保留合法完成条目的扩展字段及已有加密字段。未完成的函数参数不包装成可执行的完整调用；函数调用需要完整标识、名称和合法参数 JSON 等条件。
- 只有 created、心跳、`[DONE]`，或只有不透明 reasoning/compaction 数据时，不返回空白成功结果，继续按现有错误路径处理。
- 本地补出的响应 ID 不冒充上游响应 ID，不用它建立上游续聊绑定。
- 生成可能已经发生时，不自动重发请求，以免重复生成和重复扣费。
- 已经进入 compact SSE 桥接的客户端收到 `response.incomplete`，不补造 `response.completed`。

计费规则：

- 优先使用上游实际报告的 token。显式数值 `0` 有效，空 `usage: {}` 不等于报告了零用量。
- 可恢复输出但缺少上游用量时，根据实际发送的请求体和已收到的语义输出，本地估算输入、输出 token；不虚构缓存命中、不可见 reasoning 或图片 token。
- 实际或估算用量均进入已有模型价格、分组/渠道价格、余额和订阅扣费流程，不引入第二套账本或收费公式。
- 管理员 Ops 诊断记录 `usage_source` 为 `upstream`、`local_estimate` 或 `unavailable`，并记录是否恢复输出和数值用量。此条诊断不保存提示词或输出正文。
- 客户响应保留标准 `usage`，不注入私有估算说明字段或提示文本。客户端仍应检查标准 `status` 判断结果完整性。
- 本地估算仅覆盖能够观察和编码的内容，不能证明供应商实际扣费；供应商对账仍需供应商侧记录。

主要代码：

- `backend/internal/service/openai_nonstream_recovery.go`
- `backend/internal/service/openai_nonstream_recovery_output.go`
- `backend/internal/service/openai_nonstream_usage_estimate.go`
- `backend/internal/service/openai_gateway_response_handling.go`
- `backend/internal/service/openai_gateway_passthrough.go`
- `backend/internal/service/openai_gateway_forward.go`

合并关注点：普通和透传路径必须一起维护；正常终态、明确失败终态、中断无输出、中断有输出应分别验证；计费不能遗漏或重复。SSE 识别依据真实物理行框架，不能把 JSON 字符串中的 `data:` 当作 SSE。

## 已保留的主要定制

| 功能 | 保留原因与实际行为 | 主要源码 | 合并注意事项 |
| --- | --- | --- | --- |
| 账号入口和客户端限制 | `openai_responses_only` 限制公共入口；`codex_cli_only` 限制客户端身份；二者含义不同 | `backend/internal/service/openai_inbound_routing.go`；`backend/internal/repository/scheduler_cache.go` | 保留快照字段和转发前检查，不能把 API Key 账号排除在策略之外 |
| 显式 `ctx_pool` 的 HTTP 转上游 WS | 配置选择 ctx_pool 时，通过上游 Responses WS 池承接支持的 HTTP 生成请求，客户端 JSON/SSE 形式保持原样 | `backend/internal/service/openai_http_ws_policy.go`；`backend/internal/service/openai_http_ws_transport.go`；`backend/internal/service/openai_ws_protocol_resolver.go` | 仅旧布尔开关不代表显式选择 ctx_pool；会话隔离和禁止重复派发必须保留 |
| GPT-6.2 提示词缓存适配 | Sol/Astra 系列保留稳定 developer 前缀适配，显式客户 instructions 保留，续聊不重复补默认前缀 | `backend/internal/service/openai_codex_transform.go` | 不能扩散到旧模型/compact；零新增提示词优先；缓存命中仍由上游决定 |
| OAuth 客户端身份和指纹 | 维护 UA、版本、originator 一致性；可选指纹策略维持账号稳定身份 | `backend/internal/service/openai_codex_identity.go`；`backend/internal/service/openai_codex_fingerprint.go`；`backend/internal/service/setting_gateway_runtime.go` | 不把单请求追踪 ID 固化成可复用连接身份，也不取消必要的会话隔离 |
| OAuth 429 处理 | 按账号配置同号重试开关和次数，缺省三次、间隔 500ms；可选同组 API Key 专用兜底，最多两个不同账号各派发一次；普通 429 不新增冷却，quota 保留限制；预算仅属于当前请求 | `backend/internal/service/openai_account_runtime_block_fastpath.go`；`backend/internal/service/openai_gateway_upstream_errors.go`；`backend/internal/handler/openai_oauth429_retry.go`；`backend/internal/handler/openai_gateway_handler.go` | 见 [账号级 429 规则](QUYA-ACCOUNT-OAUTH429-POLICY-20261202.md)；默认行为保持 [原规则](QUYA-OAUTH429-BOUNDED-RETRY-20261201.md)，专用兜底不能叠加 API Key 池同号重试；配额 reset、模型/Spark 隔离和 WS 防重放必须保留 |
| 官方工具调用兼容 | 以 v0.2.26 的缺省/null index 分槽、对象 arguments、assistant commentary、流式工具名恢复、length 终态和 Gemini thought_signature 处理为主；本地同步 SSE 聚合器对齐官方缺省索引规则 | `backend/internal/pkg/apicompat/`；`backend/internal/service/gateway_tool_rewrite_stream.go`；`backend/internal/service/openai_sync_upstream_chat.go` | 保留零注入策略及本地同步聚合的计费/不完整输出恢复，不用旧工具补丁覆盖官方修复 |
| Codex 独立上下文兼容 | 合入官方 terminal_info 处理，保留 Quya 针对 browser_tabs 的明文上下文兼容及缺 call_id 的同名歧义保护 | `backend/internal/handler/openai_page_context.go` | 不放宽普通工具调用校验，不误认同名未配对调用；此逻辑不能解密上游加密内容 |
| 风控账号范围和 PRO 家族 | 支持按账号、凭据类型和套餐筛选；PRO 包括 pro20/pro200/pro500 等已知枚举与规范化写法 | `backend/internal/service/content_moderation.go`；`backend/internal/service/content_moderation_pro_plan_test.go`；`frontend/src/views/admin/RiskControlView.vue` | 不是任意 `pro*` 前缀匹配，避免把 professional 等类型误算为 PRO |
| 官方审核内容哈希 | 已按官方内容哈希逻辑处理文本/图片缓存，保留本地审核账号范围 | `backend/internal/service/content_moderation.go`；`backend/internal/service/content_moderation_input.go` | 不恢复早期 API Key/会话隔离哈希；审核服务 Key 健康状态的哈希是另一概念 |
| 模型与价格补充 | 保留 Gemini Neon/Hydrogen 等补充、reasoning 档位与别名、隐式缓存默认费用修正 | `backend/internal/service/pricing_service.go`；`backend/internal/service/billing_service.go`；`backend/internal/service/model_pricing_resolver.go`；`backend/resources/model-pricing/model_prices_and_context_window.json`；`frontend/src/composables/useModelWhitelist.ts` | 与官方重叠部分采用官方完整价格结构；管理员显式覆盖优先；不能把供应商成本当成客户费用 |
| 图像模型别名 | 保留 gpt-image-2.6-flare/sunburst 等模型识别和相应图像兼容能力 | `backend/internal/pkg/openai/constants.go`；`backend/internal/service/openai_images26_test.go`；`backend/internal/service/billing_service.go` | 维护模型列表、识别和计费的一致性，不能仅保留前端标签 |
| 共享 Redis 并发状态 | 实例启动时保留其他实例的有效并发状态 | `backend/internal/repository/concurrency_cache.go`；`backend/internal/repository/concurrency_cache_startup_test.go` | 不能恢复启动全局清空共享并发状态的行为 |
| 用量查询过滤 | 保留多 API Key 和 reasoning 档位等查询条件的一致应用 | `backend/internal/repository/usage_log_repo.go` | 列表、统计、汇总必须使用一致过滤条件 |
| 初始化与更新来源 | 显式控制首次安装及数据库初始化；发行版更新源指向 Quya 仓库 | `backend/cmd/server/main.go`；`backend/internal/repository/ent.go`；`backend/internal/service/update_service.go` | 普通升级不能变成首次安装；关闭初始化时不会自动执行待处理迁移 |

`ctx_pool` 连接采用首次尝试加三次重试，每次获取连接的截止时间为五秒。只有生成尚未派发时，耗尽连接重试才允许 HTTP 兜底；一旦尝试写入 `response.create`，不再自动通过另一个 WS、HTTP 或账号重放。compact、后台任务和协议不兼容场景遵循各自现有分支，不能一律强转。

GPT-6.2 的最初价格补丁已经由后续官方完整档位/上下文/缓存计费实现承接。再次合并时，不应把最早的固定价格补丁覆盖回去；提示词缓存适配是否仍需保留，要单独核对，不能与价格更新混为一谈。

## 分组“零新增提示词”

配置为 `groups.openai_zero_prompt_injection`，默认关闭，适用于 OpenAI 分组。开启后，网关停止添加自身默认 Codex 指令、强制模板、Todo 指引、Spark 图像限制提示、自动图片桥接提示等新增文本，同时保留客户原有 system/developer/instructions 和工具描述。

必要的 OAuth 结构转换仍存在，例如 system 转 developer、上游要求的空 instructions。零新增模式不是逐字节透传，也不能撤销供应商服务端自行添加的提示词。默认工具描述、合成的空工具结果和移动图片说明等补充文本同样受该策略约束。

策略在认证分组确定后形成请求快照，重试、换号和 HTTP/WS 转换不能重新加入默认提示。已有 WS 会话继续使用原快照，修改设置后需新连接采用新策略。模型目录不得由网关再嵌入默认指令，但供应商原本返回的模板不是网关能够证明或消除的注入。

主要源码：`backend/internal/service/openai_prompt_policy.go`、`backend/internal/service/openai_codex_transform.go`、`backend/internal/service/openai_codex_models_prompt_policy.go`、`backend/internal/pkg/apicompat/`、`backend/ent/schema/group.go`。

合并时重点检查：GPT-6.2 稳定前缀、跨协议转换、工具结果修复、WS 续聊和模型目录。认证、审核、模型映射、计费及会话约束继续工作。

## 原生订阅重置与已撤销的 PHP 扩展

### 仍然保留：Sub2API 原生订阅重置

用户订阅页的重置功能由 `subscription_reset_enabled` 控制，默认关闭。服务端每次操作读取开关，读取失败不允许重置；与自动周期重置的冲突也在服务端限制。

剩余时间严格大于 31 × 24 小时只是入口条件。服务端继续核对本地已使用的订阅购买码、用户、分组、购买备注、实际 30/31 天期限、订阅前后关系及激活回执，不能仅按剩余天数生成新权益。核验范围是本地已有记录，并不意味着实时核验外部商城的支付、退款或商品状态。

确认重置后，放弃当前周期剩余额度，提前启用最早一份符合条件的续购，按该份实际期限重新开始；后续续购继续保留排队。回执和幂等键阻止重复点击消耗下一份续购。用户级事务锁协调购买码、传统商城操作、退款和自助重置；允许符合回执条件的在途旧请求结算到旧周期，缓存版本防止旧额度覆盖新周期。

保留的接口包括用户 `GET /api/v1/subscriptions/:id/reset-preview`、`POST /api/v1/subscriptions/:id/reset`，以及管理员订阅的 `activate-renewal` 和 `renewal-activation` 路由。

主要源码：

- `backend/internal/service/subscription_native_reset.go`
- `backend/internal/service/subscription_renewal_activation.go`
- `backend/internal/service/subscription_store_legacy.go`
- `backend/internal/service/setting_subscription_reset.go`
- `backend/internal/server/routes/subscription_reset_guard.go`
- `frontend/src/views/user/SubscriptionsView.vue`
- `frontend/src/views/admin/SettingsView.vue`

### 已撤销：为 PHP 循环扩大新增的原子重开接口

提交 `eca3e12f4` 撤销了 `d7f2f0f93`。因此，`replace-store` 原子撤销并重开接口、对应服务/处理器以及 `contrib/php-store-cycle/` 补丁不属于当前保留功能；该提交附带的旧购买处理扩展也不能当成仍在生效。

这次撤销没有删除上面列出的原生订阅重置。PHP 循环脚本单独维护，沿用原有商城 MySQL 数据与 Sub2API 传统分配/撤销/充值接口；修复 PHP 脚本不应自动扩大为依赖新后端接口或升级后端容器。

## 数据库边界

2026-11-30 合入官方 `v0.2.26` 及本次 OAuth 429/工具调用调整，没有新增或修改数据库迁移；下述既有 253/254 保持原样。

| 功能 | 数据库变化 | 升级时的核对事项 |
| --- | --- | --- |
| 原生订阅重置 | `backend/migrations/253_quya_subscription_renewal_activations.sql` 新增 `subscription_renewal_activations` 回执表 | 包含新旧订阅、用户/分组、购买码、幂等键、请求哈希和 JSON 回执等；共享数据库的所有相关实例需支持相同回执和周期语义 |
| 分组零新增提示词 | `backend/migrations/254_group_openai_zero_prompt_injection.sql` 为 `groups` 新增默认 false 的布尔字段 | 核对迁移记录和实际字段；不能只更新前端后假设后端已支持 |
| 本次禁用同步调用 | 无新增表或列，使用既有 `accounts.extra` | 核对调度快照序列化、缓存更新和旧账号默认值 |
| 本次同步请求使用上游流式 | 无新增表或列，使用既有 `accounts.extra.openai_sync_upstream_stream` | 核对默认关闭、快照保留、HTTP SSE 转换以及客户端 JSON 和计费保持一致 |
| 本次中断恢复与计费 | 无新增表或列，复用现有 usage/计费/Ops 流程 | 核对正常计费和恢复计费均只记一次，检查管理员诊断来源 |
| 账号级 OAuth 429 策略 | 无新增表或列，三个配置键保存于已有 `accounts.extra` | 核对缺省兼容、服务端校验、批量更新和调度快照；不批量补写旧账号或清已有配额限制 |

上述 253/254 是已保留功能的迁移，不是本次同步调用修复新产生的迁移。实际环境是否执行过，必须独立核对数据库迁移记录和结构；不能由本文推断。关闭数据库初始化时，应用不会替部署流程补做迁移，也不应为方便升级重新初始化现有业务库。

## 合并与发布验证

每次相关重构至少覆盖以下行为：

1. 开关默认值、新建/编辑/批量开关、调度快照字段；同步请求跳过受限账号，流式请求正常选中；没有可选账号时不绕过限制。
2. Responses、Chat Completions、Messages、compact 和 WS 的客户端模式判断；粘性路由、续聊绑定和最终转发检查保持一致。
3. 正常 SSE 完成、显式失败、缺终态有输出、缺终态无输出、文本前缀/增量/完成覆盖、完整与残缺函数调用、透传及错误 Content-Type。
4. 实际 usage 优先、显式零用量、缺用量估算；余额/订阅仅扣一次，Ops 来源可区分且不写入正文；compact 不伪造完成事件。
5. 零新增提示词在 OAuth、API Key、跨协议转换、WS、旧模型和 GPT-6.2 下均生效；开关关闭时维持原行为。
6. 原生订阅预览、重复点击、购买记录变化、多份续购、旧请求延迟结算及共享缓存；已撤销接口不应重新变为 PHP 的依赖。
7. 共享 Redis 下单实例重启不删除另一实例有效并发记录；上游模型/价格更新不覆盖管理员价格配置。
8. API Key 同步上游流式开关打开/关闭、Responses 普通/透传及 Chat/Messages 转换；禁用同步优先、ctx_pool 优先级、compact/后台/原生 WS 排除；上游 SSE 聚合后客户端仍收到对应协议 JSON，真实及估算用量均正确结算。
9. OpenAI OAuth/SetupToken 按账号配置同号重试，缺省三次、固定 500ms，关闭时零次；普通 429 不写冷却，真实 quota/reset 不清除。API Key 专用兜底关闭时保持原两次切号；开启时最多两个不同 API Key 各派发一次、不叠加池重试、不回到 OAuth。成功/取消/已有语义输出立即停止，分组/模型/入口/传输/风控与 WS 防重放继续有效；其他 API Key 请求及其他平台不受影响。
10. 官方工具调用协议回归与本地同步聚合同时验证：缺省/null index、多工具、显式索引交错、重复 ID/名称、对象参数，以及 browser_tabs/terminal_info 的严格识别。

本文不记录发布完成状态。实际部署范围、提交、镜像摘要、迁移执行情况和实测结果由对应发布记录给出。
