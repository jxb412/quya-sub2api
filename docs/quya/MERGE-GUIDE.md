# 官方更新合并指南

本指南用于维护 Quya 自有行为。它不替代具体任务范围，也不把代码合并等同于镜像发布或生产升级。当前台账与历史分别见 [REGISTER.md](REGISTER.md)、[HISTORY.md](HISTORY.md)。

## 先固定比较基线

2027-01-01 的[官方 v0.2.34](changes/2027-01-01-upstream-v0.2.34.md)以 Quya `c5aa739d6` 和官方 `73c6954c4` 为双亲。复验 WS 首轮与重新拨号的重放界限、并发错误与图片分类、渠道限制与临时忙的区别，以及 255 告警静默表和索引。

2026-12-22 的[官方 v0.2.32](changes/2026-12-22-upstream-v0.2.32.md)以 Quya `abd27924d` 和官方 `998890b2d` 为双亲。合并同编号迁移按完整文件名核对，保留已部署校验和。并行新增字段后须重新生成核对 Ent 索引、鉴权快照及零新增策略；复验订阅关闭自动重置、视频动态探测、SSE 已计费错误与不完整拒绝响应不可重放。

2026-12-19 的[官方主线合并](changes/2026-12-19-upstream-main.md)以 Quya `4428743f2` 与官方 `fd2cd2e02` 为双亲。检查 Q28 的 API 直连与 429 兜底是否独立，Q11 上游事件是否保留用户与账号范围，Q02 模型清单是否同时执行渠道过滤和零新增。检查上传回执断线、结果缺少视频调用和失败计费，不能只测 HTTP 200。

2026-12-17 的[官方 v0.2.30 合并](changes/2026-12-17-upstream-v0.2.30.md)基于 Quya `4ef0c3489` 与官方 `bbdd6de93`。复验时覆盖视频桥接与账号入口、零新增、HTTP 转 WS、单轮和多轮计费的组合。原生 WS 保留工具引用 ID，转 HTTP 时再压缩。

2026-12-12：官方 v0.2.29 已合入 `aa664a0d06e0`。模型、推理、缓存覆盖与跨协议保护见[本次记录](changes/2026-12-12-upstream-v0.2.29.md)。

记录本地提交、待合并的官方 tag/commit、工作区状态。2026-12-06 核对时最近已合入官方 `v0.2.27` / `4f41f253f`，Quya 合并点为 `1e0392afa`；其后的 `5e107996f`、`fdc0348dd` 是本地加密恢复候选，记录时未推送、未发布镜像、未部署。

先读[功能台账](REGISTER.md)的状态及[净差异路径](UPSTREAM-DIFF-MANIFEST.md)，再比较官方新增提交。净差异清单只属于其标注的固定基线，官方更新后应重新生成；不能把旧清单当作最新事实。保留原工作区未提交内容，用独立分支或工作树准备合并，避免覆盖其他正在处理的修改。

## 采用官方还是保留 Quya

| 范围 | 合并原则 |
| --- | --- |
| Q15 模型与价格 | 官方已完整覆盖的模型、Standard/Priority、上下文及缓存结构优先。保留尚未覆盖的 Neon/Hydrogen 等别名与档位、隐式缓存默认费用修正，以及管理员显式覆盖优先级。不能用早期固定价格补丁覆盖官方完整结构 |
| Q13 tool_calls | 官方缺省/null index 分槽、对象 arguments、assistant commentary 等协议修复优先；本地同步聚合的计费、零新增和不完整输出边界继续保留 |
| Q12 审核哈希 | 使用官方内容哈希；不恢复旧 API Key/会话隔离。Q11 本地审核账号/类型/套餐范围仍与官方排除账号、延后审核组合工作 |
| 其他 Quya 功能 | 默认保留台账中的行为及配置语义；官方等效覆盖时记录“由官方承接”、替代提交和回归依据，再删除重复实现 |
| 已撤销方案 | 不恢复 PHP `replace-store` 扩展、旧 429 策略或已取消加密候选；依[历史记录](HISTORY.md)判断，不能只看旧文件仍存在于 Git |

解决冲突时逐个行为组合，禁止用整文件 `ours/theirs` 代替分析。无文本冲突也可能丢默认值、调度字段、计费或检查时机；自动合并成功不是验收结果。

## 高风险文件与组合检查

下列链接相对本页，指向仓库源码。文件移动后应更新链接，稳定编号保持不变。

| 文件或模块 | 同时需要核对的行为 |
| --- | --- |
| [网关转发](../../backend/internal/service/openai_gateway_forward.go)、[响应处理](../../backend/internal/service/openai_gateway_response_handling.go)、[透传](../../backend/internal/service/openai_gateway_passthrough.go)、[HTTP 处理器](../../backend/internal/handler/openai_gateway_handler.go) | Q02～Q08/Q10/Q13：原始客户端模式、零新增、SSE 聚合、明文/密文恢复、实际/估算用量、成功与失败终态；响应一旦已输出或已计量，不能重复生成或扣费 |
| [ctx_pool 策略](../../backend/internal/service/openai_http_ws_policy.go)、[传输](../../backend/internal/service/openai_http_ws_transport.go)、[原生 WS](../../backend/internal/service/openai_ws_forwarder_v2.go) | Q03/Q04/Q06/Q07/Q10：禁同步优先；API Key 同步 SSE 对适用请求优先；连接获取与生成重试分开；HTTP 转 ctx_pool 在派发后默认禁止重放，仅保留[账号级 HTTP 恢复](changes/2026-12-13-ws-429.md)的一次性例外；原生 WS 保留明确拒绝且无输出/用量时的一次恢复预算。HTTP 转 WS 握手普通限流先按 WS 设置重试，再用同账号同代理回 HTTP。HTTP 仍普通限流才使用原号重试预算，当前账号不再重启 WS |
| [入口规则](../../backend/internal/service/openai_inbound_routing.go)、[账号调度](../../backend/internal/service/openai_account_scheduler.go)、[调度缓存](../../backend/internal/repository/scheduler_cache.go)、[账号结构](../../backend/internal/service/account.go) | Q01/Q03/Q04/Q10：配置进入全部候选/粘性/续聊/最终转发路径；快照保留新增键和显式 false；策略更新不能被缓存去重吞掉 |
| [OAuth 429 策略](../../backend/internal/service/openai_oauth429_policy.go)、[处理器重试](../../backend/internal/handler/openai_oauth429_retry.go)、[运行时限制](../../backend/internal/service/openai_account_runtime_block_fastpath.go) | Q10：默认额外三次、500ms、1～10 次可配或关闭，间隔 0～60000 毫秒；普通 429 不新增冷却；真实 quota 保留；API Key 专用兜底默认关闭，启用后最多两个不同同组合格账号各派发一次，不叠加池重试、不回 OAuth |
| [提示词策略](../../backend/internal/service/openai_prompt_policy.go)、[Codex 转换](../../backend/internal/service/openai_codex_transform.go)、[模型目录](../../backend/internal/service/openai_codex_models_prompt_policy.go)、[协议转换](../../backend/internal/pkg/apicompat/) | Q02/Q08/Q13：零新增保留客户原文，策略随请求固定；GPT-6.2 默认前缀、官方隐藏模式和模型白名单彼此独立；旧模型/compact 不改变行为 |
| [审核服务](../../backend/internal/service/content_moderation.go)、[审核输入](../../backend/internal/service/content_moderation_input.go) | Q11/Q12：官方排除账号优先；审核范围外放行不能缓存成已审核；换号后根据实际账号重新判断；PRO 是已知类型规范化匹配 |
| [价格](../../backend/internal/service/pricing_service.go)、[计费](../../backend/internal/service/billing_service.go)、[模型价格解析](../../backend/internal/service/model_pricing_resolver.go) | Q05/Q06/Q15/Q16：真实 usage 和显式零值优先；缺用量估算不虚构缓存/隐藏推理；失败已有用量继续正确结算；客户费用与供应商成本分开 |
| [原生订阅重置](../../backend/internal/service/subscription_native_reset.go)、[续购激活](../../backend/internal/service/subscription_renewal_activation.go)、[传统商城操作](../../backend/internal/service/subscription_store_legacy.go)、[订阅服务](../../backend/internal/service/subscription_service.go) | Q17/Q18：>31 天仅是入口，购买码/期限/回执仍核验；事务锁、幂等和旧请求结算；自动额度窗口关闭时保留累计用量。不得新增 PHP 对已撤销接口的依赖 |
| [并发缓存](../../backend/internal/repository/concurrency_cache.go)、[并发服务](../../backend/internal/service/concurrency_service.go) | Q19：实例重启与回滚仅清理该实例过期状态，保留共享 Redis 其他实例的有效槽位 |
| [用量查询](../../backend/internal/repository/usage_log_repo.go)、[时间解析](../../backend/internal/pkg/timezone/datetime.go) | Q20：多 Key 归属与限额、精确时间、reasoning 条件同时进入列表、总计、趋势及缓存键，不把客户费用换成账号成本 |
| [插件身份](../../backend/internal/service/plugin_client_identity.go)、[插件传输](../../backend/internal/service/openai_plugin_transport.go)、[Rust 插件](../../contrib/codex-native-transport/)、[BPS 侧车](../../contrib/bps-auth/) | Q09/Q22：账号改写前的客户端快照、API Key 隔离、稳定会话键、私有头剥离、客户端/工具门控；不自动开启实验功能 |
| [账号组件](../../frontend/src/components/account/)、[分组页](../../frontend/src/views/admin/GroupsView.vue)、[用户订阅页](../../frontend/src/views/user/SubscriptionsView.vue)、[发布工作流](../../.github/workflows/release.yml) | UI 与后端字段/默认值一致，新增/编辑/批量编辑显式关闭有效；保留 Quya 仓库、版本及 amd64 镜像策略，不把页面存在当作服务端功能已启用 |

## 数据库与初始化边界

已有 Quya 迁移：

- [253_quya_subscription_renewal_activations.sql](../../backend/migrations/253_quya_subscription_renewal_activations.sql)：续购激活回执。
- [254_group_openai_zero_prompt_injection.sql](../../backend/migrations/254_group_openai_zero_prompt_injection.sql)：分组零新增提示词字段。

已执行的迁移不能修改正文、改编号或删除来解决冲突。官方新增同编号文件时，对照迁移加载/校验机制、历史执行记录和实际结构，形成新的兼容增量，不覆盖既有 253/254。Ent schema 及生成代码要与最终迁移一致；不能只改生成文件而遗漏 schema、轻量认证查询或缓存投影。

Q03/Q04/Q10 账号开关使用既有 `accounts.extra`，今天 Q06 没有迁移。后续官方可能引入新结构，仍需逐次查看 [migrations](../../backend/migrations/) 与 [Ent schema](../../backend/ent/schema/) 的差异。仓库包含迁移不代表某数据库已经执行。保留[服务启动](../../backend/cmd/server/main.go)和[数据库初始化](../../backend/internal/repository/ent.go)的显式开关；关闭初始化的现有实例不会替部署流程自动补迁移，更不能对生产库运行首次安装、重建或重置测试。

Q07 合并时核对 [WS 403 处理](changes/2026-12-13-ws-403.md)。保留错误分类与请求关联，禁止输出原始错误体或敏感头。暂停应在连接复用之后检查，后台预热也要遵守暂停。复验 403 包装的并发错误仍按 Q10 的原规则处理。

## 合并后的验证

Q28 回归应覆盖 `TestGatewayVideoRead`、`TestVideoReadLimits`、视频设置和 API 上传测试。检查普通 429 原号重试开关的两种状态，分别验证视频兜底、同组限制、风控范围内的帧审核、上传后禁止重放、失败用量，以及关闭时普通文本请求不受影响。

按改动范围执行现有回归。涉及公共网关、调度、账务或多个台账编号时，专项通过后执行后端全量单元测试及前端必需检查。测试结果写清命令、源码提交、环境与未覆盖项，不用重复运行同一组来替代检查遗漏。

工具链按当前源码核对：本次 [go.mod](../../backend/go.mod) 要求 Go `1.27.4`，[发布工作流](../../.github/workflows/release.yml) 使用 Node.js `24`、pnpm `9`，前端脚本以 [package.json](../../frontend/package.json) 为准。合入新版本后重新检查这些文件，不采用旧 README 中过时的 Go 版本；依赖安装使用 `--frozen-lockfile`，不顺手更新锁文件。

| 范围 | 已有复验入口 |
| --- | --- |
| 429、账号配置、快照 | [策略测试](../../backend/internal/service/openai_oauth429_policy_test.go)、[处理器测试](../../backend/internal/handler/openai_oauth429_retry_test.go)、[快照测试](../../backend/internal/repository/scheduler_cache_quya_policy_unit_test.go) |
| 同步路由、SSE、正文与计费 | [同步上游测试](../../backend/internal/service/openai_sync_upstream_stream_test.go)、[缺终态测试](../../backend/internal/service/openai_nonstream_missing_terminal_test.go)、[恢复计费测试](../../backend/internal/service/openai_nonstream_recovered_billing_test.go)、[入口测试](../../backend/internal/service/openai_inbound_routing_test.go) |
| 加密恢复 | [HTTP 复查](../../backend/internal/service/openai_encrypted_http_review_test.go)、[WS 复查](../../backend/internal/service/openai_encrypted_ws_review_test.go)、[恢复规划](../../backend/internal/service/openai_encrypted_content_recovery_test.go)、[同步恢复](../../backend/internal/service/openai_nonstream_encrypted_recovery_test.go)；同时复验已输出、已用量、重复拒绝、透传及普通 401/429 不误分类 |
| ctx_pool、零新增、缓存前缀 | [HTTP/WS 策略测试](../../backend/internal/service/openai_http_ws_policy_test.go)、[稳定前缀](../../backend/internal/service/openai_codex_stable_instructions_test.go)、[认证缓存](../../backend/internal/service/api_key_auth_cache_zero_prompt_injection_test.go)、[协议零新增](../../backend/internal/pkg/apicompat/zero_prompt_injection_test.go) |
| 官方工具与明文上下文 | [apicompat](../../backend/internal/pkg/apicompat/)、[同步工具聚合](../../backend/internal/service/openai_sync_upstream_chat_test.go)、[上下文兼容](../../backend/internal/handler/openai_standalone_context_test.go) |
| 风控、价格 | [PRO 范围](../../backend/internal/service/content_moderation_pro_plan_test.go)、[官方排除组合](../../backend/internal/service/content_moderation_quya_exclusion_scope_test.go)、[GPT-6.2 价格](../../backend/internal/service/gpt62_pricing_regression_test.go)、[Gemini 价格](../../backend/internal/service/gemini_neon_pricing_test.go) |
| 订阅和共享状态 | [原生重置](../../backend/internal/service/subscription_native_reset_test.go)、[禁用自动重置](../../backend/internal/service/subscription_auto_reset_disabled_test.go)、[真实事务测试](../../backend/internal/repository/subscription_native_reset_postgres_test.go)、[Redis 启动](../../backend/internal/repository/concurrency_cache_startup_test.go) |
| 用量和插件身份 | [精确时间](../../backend/internal/handler/usage_handler_datetime_test.go)、[多 Key 查询](../../backend/internal/repository/usage_log_repo_multikey_test.go)、[插件身份](../../backend/internal/service/plugin_client_identity_test.go) |

后端全量单元测试示例（在 `backend` 目录）：

```text
go test -tags=unit -p 4 ./... -timeout=600s
```

前端使用锁文件安装后，在仓库根执行已有脚本；发布需要的后端 lint/编译和前端关键测试以 [Makefile](../../Makefile)、[package.json](../../frontend/package.json) 与 CI 为准：

```text
pnpm --dir frontend run lint:check
pnpm --dir frontend run typecheck
pnpm --dir frontend run test:run
pnpm --dir frontend run build
```

涉及 253/254 或订阅事务时，执行[测试镜像工作流](../../.github/workflows/ctx-pool-test-image.yml)定义的隔离 PostgreSQL 集成验证；共享 Redis 相关改动使用隔离 Redis 验证。不得把生产连接串作为测试输入。Windows 上跳过的 Linux 文件权限/容器用例、没有容器环境时未运行的集成测试必须单列；本地模拟通过不能写成真实上游或生产验收通过。

## 提交、记录与敏感信息

提交前检查最终差异、未解决标记和 `git diff --check`；明确列出要跟踪的文档与源码。此仓库 [.gitignore](../../.gitignore) 对 `docs/*` 有忽略规则，新文档应按既有约定纳入跟踪并确认 `git ls-files` 可见，不能仅放在本地目录中。

新增内容不保存 SSH 地址/端口/密码、API Key、Redis/数据库密码或连接串、生产 `.env`、插件实际配置、Cookie/Authorization、客户邮箱/账号清单、原始请求响应、密文或聊天正文。排查示例采用合成数据与占位符；扫描命中时只输出文件/行号或类别，避免检查日志反而泄露正文。Git 远程地址和命令输出也可能携带认证信息，不要原样复制进记录。不能用忽略规则证明已经暂存或已提交的内容安全，仍要核对暂存内容。

每个新改动或官方替代使用[记录模板](changes/TEMPLATE.md)，更新受影响编号、原因、默认值、字段/迁移、源码、回归和剩余限制。已替代的历史不删除，增加状态与接替提交，防止下一次又恢复旧方案。

发布记录分别写明：源码提交、推送状态、CI 运行结果、镜像 tag/digest、测试环境验收、实际部署范围和迁移执行情况。Quya 标签、[VERSION](../../backend/cmd/server/VERSION)、镜像构建参数必须一致。准备回滚时记录当前镜像和配置、向前/向后兼容边界；不要把“回滚容器”写成自动撤销数据库迁移。记录只能描述已经验证的状态，不能从构建成功推断生产已经升级。

2026-12-18 [Q29 OpenAI API Key 请求压缩](changes/2026-12-18-api-key-zstd.md)。默认关闭，合并时检查调度快照、HTTP 压缩和账号开关独立保存。
