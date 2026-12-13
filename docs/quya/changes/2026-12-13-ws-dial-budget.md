# 2026-12-13：Q07 账号建连额度、空闲回收与 403 递增暂停

基线：Quya `e0134e7ce`，承接 `3ab013c30` 账号握手设置和官方 v0.2.29。状态：本地候选，未发布或部署。

## 账号配置

OpenAI OAuth、Setup Token 和 API Key 使用已有 `accounts.extra`，无需迁移。
创建、编辑和批量编辑沿用账号 WS 连接设置，批量只写勾选项。旧账号缺字段时使用默认值。

| 键 | 默认 | 允许值 |
| --- | --- | --- |
| `openai_ws_dial_rate` | 0.9 | 每秒 0.1–100，支持小数 |
| `openai_ws_dial_burst` | 2 | 1–100 整数 |
| `openai_ws_dial_concurrent` | 2 | 1–100 整数 |

见[表单](../../../frontend/src/components/account/OpenAIWSConnectionFields.vue)、[序列化](../../../frontend/src/utils/openaiWsMode.ts)、[校验](../../../backend/internal/service/openai_ws_connect_policy.go)及[调度快照](../../../backend/internal/repository/scheduler_cache.go)。

## 行为与边界

- [建连额度](../../../backend/internal/service/openai_ws_dial_budget.go)存于各进程的账号池，跨会话和代理共用，不改变连接身份隔离。三个进程分别计数，未使用跨实例锁。清理连接不补发突发额度；重启进程重新计数。已有租约和复用均不扣额度。
- [连接池](../../../backend/internal/service/openai_ws_pool.go)在替换不兼容的空闲连接前检查限额。前台、失败重试与后台预热逐次准入；握手完成释放并发名额，失败也消耗一次额度。预热不整批预占，不为强制新建的专用连接补池。空闲回收仅计算未租出、无等待者、未绑定的连接，同时保留总连接硬上限。
- HTTP 转 WS 缺少额度且不能复用时，[派发前立即回 HTTP](../../../backend/internal/service/openai_http_ws_policy.go)，日志为 `ws_dial_rate_limited` 或 `ws_dial_concurrency_limited`。例如默认 3 次额外重试仍是上限，连续快速失败可能在两次拨号后回退。原生池请求在原有时限内可等待补充额度或连接释放，绑定续聊仍须原连接。保留 Q06、Q10 的派发后重放保护和 HTTP 429 预算。
- [403 策略](../../../backend/internal/service/openai_http_ws_forbidden.go)保留开关、阈值、窗口和路由隔离。首次按已有配置暂停，结束后一个统计窗口内再次达阈值则翻倍，默认 3/6/12/24 秒，最多初始值的 8 倍且不超过 600 秒。握手成功复位，零散失败重新起算，暂停命中不延长。包含并发限流的包装错误不计入普通 403。暂停期间仍可复用。

## 验证

Windows 本地执行 [连接池与 HTTP 回退测试](../../../backend/internal/service/openai_ws_dial_budget_test.go)、[403 回归](../../../backend/internal/service/openai_http_ws_forbidden_test.go)、[后台校验](../../../backend/internal/service/openai_ws_connect_policy_test.go)及调度快照专项。后端 `go test -tags=unit -p 2 ./... -timeout=600s` 首轮仅仓储包的备份测试缺少 sh；将 Git 的 bin 加入测试进程 PATH 后，完整仓储包复测通过。前端账号相关 304 项测试、类型检查、ESLint 和生产构建通过。未以真实上游流量验收新逻辑。
