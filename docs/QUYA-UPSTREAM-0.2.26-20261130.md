# Quya 合入官方 v0.2.26

日期：2026-11-30。候选版本：`0.4.30-quya.1`。

> 历史记录，2026-12-06 复核：下文“OAuth 429 立即换号”和“默认五秒冷却”只描述 11 月 30 日候选，已被 `46baff9b9`、`869d4f5cd`、`f2eac6211` 替代，不能用于恢复当前策略。现行普通 429 默认在原账号额外重试 3 次、间隔约 500 毫秒，然后进入换号流程；明确额度耗尽直接换号；普通 429 不新增账号冷却。账号可单独关闭重试或设置 1–10 次，并可启用默认关闭的 API Key 兜底，最多选择两条合格 API Key 账号。完整边界和合并保留要求见 [当前自定义记录](QUYA-CUSTOMIZATIONS.md) 与 [独立维护登记表](quya/REGISTER.md)。本文其余内容继续保留为当次合并和验证的历史证据，不代表当前部署状态。

## 基线与范围

- Quya 基线：`6147a62b959874b26a4c0d2497fe9878bb7ffccc`。
- 官方发行版：[v0.2.26](https://github.com/Wei-Shaw/sub2api/releases/tag/v0.2.26)，发布于 2026-11-28；对应提交 `9494105c7e350937a61bd78b3f913a5a10867f58`。
- 合并最新已发布版本，不额外追入官方 main 上未发布的变更。
- 本次只更新 Quya 代码。未执行生产部署、数据库修改或 PHP 文件替换。

## OAuth 429 立即换号

原行为允许 OpenAI OAuth 普通 429 在账号共享的两分钟窗口内继续重试。本次按要求删除该窗口及其状态记录：OAuth 和同类 SetupToken 账号遇到 429 时，不在原账号等待重试，直接进入现有换号流程。

- 包括普通 HTTP 429、请求容量限流及可安全换号的 SSE 终态 429；当前请求把失败账号加入排除集合。
- 保留 OAuth 429 的现有三个失败候选账号预算；连续选择 OAuth 且都返回 429 时，最多首发加两次换号。全局换号设置、可用账号数量和账号限制仍可能使流程更早结束。
- 普通账号冷却继续使用既有设置，未配置时回退五秒；明确配额 reset 仍按上游重置时间处理。容量限流、模型级规则和 Spark 影子的健康状态隔离继续保留，不把请求级过载误记为整个账号配额耗尽。
- API Key 池的同账号重试次数/状态码设置保持原样；其他平台重试策略不变。
- 换号仍从同一分组的合格账号中选择，不限定凭据类型。同组 API Key 渠道满足模型、入口和传输等限制时也可能被选中，此后按 API Key 渠道的既有重试策略处理；不新增 OAuth 专用账号池。
- 已向客户发送生成内容、客户端已断开或 WS 生成已派发等场景，继续遵守原有禁止重放规则；“立即换号”不授权重复生成和重复计费。

改动原因和日期已标注于错误构造、运行时冷却及共享重试辅助函数附近。相关回归验证 OAuth/SetupToken 的同账号重试标志关闭、配额时间、API Key 池行为、容量限流、Spark 隔离和换号预算。

## 官方工具调用修复优先

合入官方 Chat/Responses 转换对缺省/null 工具索引、对象形式函数参数、assistant commentary、length 结束状态和 Gemini thought_signature 的修复，以及 Anthropic 流中被分片的工具名称恢复。保留 Quya 零新增提示词策略，不用旧版工具补丁覆盖官方行为。

用户特别指定的三项修复已经逐项核对官方历史：

| 问题 | 官方修复 | 合并结果 |
| --- | --- | --- |
| 无 index 的并行 tool_calls 被合并成一项 | [PR #9131](https://github.com/Wei-Shaw/sub2api/pull/9131)，`59caf6d08` | 采用官方缺省/null index 槽位分配和分片续接逻辑 |
| 紧跟 tool_call 的 assistant 文本未合并 | [PR #9130](https://github.com/Wei-Shaw/sub2api/pull/9130)，`63b5e11e0` | 采用官方 assistant 消息合并，维持工具调用/结果顺序 |
| Responses 输入的 JSON 对象 arguments 无法解析 | [PR #9129](https://github.com/Wei-Shaw/sub2api/pull/9129)，`bb58d8103` | 采用官方反序列化处理，保留字符串和 null 的兼容 |

三项均已包含在官方 v0.2.26。回查本次合并前的 Quya `6147a62b9`，缺省索引仍归零，assistant 文本仍直接追加，arguments 仍由 string 字段直接解码，因而该基线并未完整解决这三个具体边界。不能把此前的零注入、明文上下文兼容或同步 SSE 正文恢复误认成这三项修复。合并后的这些协议逻辑采用官方代码，相关官方测试与整个 apicompat 包回归通过。

Quya 的同步 SSE 聚合器也对齐官方工具槽位规则：新 ID 开始新的无索引工具调用，缺少或重复 ID 延续最近调用；显式索引允许交错增量。重复 ID/名称按官方规则覆盖，避免重复拼接导致错误调用标识。原有 JSON 输出、用量结算和不完整正文恢复保留。

独立上下文部分合入官方 `terminal_info` 边界回归，同时保留 Quya 针对 #8999 的 `browser_tabs` 兼容及缺失 call_id 的同名歧义保护。它只能处理明文结构，不能解密上游加密内容。

## 自定义保留审查

已核对分组零新增提示词、禁用同步调用、API Key 同步转上游 SSE、非流式正文恢复和估算计费、Codex/Responses 入口限制与调度快照、ctx_pool、GPT-6.2 稳定缓存前缀、PRO 家族风控匹配、官方审核内容哈希、图像别名及计费、订阅重置和共享 Redis 启动保护。

前端 GroupsView 的官方 HelpTooltip 改造保留了零注入默认值、创建/编辑状态、平台切换及提交字段。官方风控队列内存调整保留本地账号范围和 PRO 筛选逻辑。完整维护规则见 [QUYA-CUSTOMIZATIONS.md](QUYA-CUSTOMIZATIONS.md)。

## 数据库

官方 v0.2.26 在此次合并范围内没有新增迁移或 Ent schema 改动；本次 OAuth 429、工具聚合调整也不新增字段。Quya 已有的 `253_quya_subscription_renewal_activations.sql` 和 `254_group_openai_zero_prompt_injection.sql` 保持原样。本次没有连接或更改生产数据库。

## 验证记录

验证仅使用本地隔离的测试输入与模拟上游，不使用生产客户请求或真实认证信息。

- 前端按锁文件安装独立依赖后，Vitest 全量 394 个文件、3292 个用例通过，包含 Makefile 的 31 项关键测试；ESLint、类型检查和 Vite 生产构建通过。
- 前端修正三处测试维护问题：沿用 Quya ctx_pool 行为的文案断言、MCP 下拉实际关闭等待、账号筛选的卸载与异步清理。没有为测试改变业务实现或依赖锁文件。
- 执行后端 `go test -tags=unit ./...`：首轮仅 repository 的本机 shell/时序问题及新增容量限流测试样例失败。补齐本机 Git sh 环境后 repository 全包重测通过；容量限流样例改为真实 `server_is_overloaded`，没有扩大业务匹配，429 专项复测通过。其余包和 service 的其他用例在全量运行中通过。
- 429 专项覆盖 OAuth/SetupToken、普通 HTTP、流内失败、WS 握手、alpha/images、换号预算、缓存错误体、容量限流及 API Key 池行为；官方 apicompat 全包及独立上下文专项通过。
- `golangci-lint`：0 issues；Git diff 空白检查、冲突标记检查及新增行敏感信息审查通过。
- 镜像工作流新增 OAuth 429 专项发布门槛。另修正既有订阅缓存集成测试的样例：测试缺失 status 时提供有效 subscription_id，避免先触发缺失 ID 校验；保留全部错误断言，不改变业务解析规则。
- Docker Compose 安全/网关环境/运行时资源及 Caddy 缓存/SSE 检查通过。本机为 Windows，macOS 脚本权限测试和 Linux 发布产物 executable mode 用例无法在 NTFS 上完成；Linux/macOS 和 PostgreSQL/Redis 容器集成结果需看对应 CI，不能将本地环境跳过当作通过。

以上记录不代表镜像已经发布或生产已经升级。
