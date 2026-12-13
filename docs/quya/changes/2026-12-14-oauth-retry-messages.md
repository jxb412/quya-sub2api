# 2026-12-14 指定的 502 和 503 共用普通 429 策略

Q07、Q10。Quya `0.4.37-quya.1` 基于 `c942ef88f` 和官方 `v0.2.29`。

| 状态及报错消息包含的短语 | 原有行为 | 调整后 |
| --- | --- | --- |
| 502 `WebSocket payload exceeds` | 本地 ctx_pool 在发送生成请求前拒绝请求体时直接失败 | 将该错误交给普通 429 处理。同号重试从完整请求重建 HTTP，消耗一次同号重试次数 |
| 503 `Our servers are currently overloaded` | 过载策略按上游建议的等待时间决定重试或切号 | 使用普通 429 策略，取消该次错误的独立过载重试 |

[报错匹配](../../../backend/internal/service/openai_concurrency_429.go)忽略大小写，只检查错误消息。匹配适用现有 OpenAI OAuth 429 策略的非生图请求。[重试处理](../../../backend/internal/handler/openai_oauth429_retry.go)沿用账号原有开关、次数、间隔和 API Key 兜底。一次请求混合遇到上述错误和普通 429 时共用次数。未配置时沿用默认额外 3 次、间隔 500 毫秒、API Key 兜底关闭。无新增开关、数据库迁移或快照字段。

[WS 适配器](../../../backend/internal/service/openai_http_ws_transport.go)保留原始错误记录。普通握手失败先按 WS 建连设置处理。WS 已经派发时，只有收到指定的明确失败事件且尚未发出正文，才能按账号 429 策略[改走 HTTP](../../../backend/internal/service/openai_http_ws_policy.go)。断线、写入结果不明和带 `previous_response_id` 的绑定续聊沿用原保护。明确额度限制及模型冷却仍优先。

## 重试边界

[Responses](../../../backend/internal/service/openai_gateway_response_handling.go)、[Chat](../../../backend/internal/service/openai_gateway_chat_completions.go) 和 [Messages](../../../backend/internal/service/openai_gateway_messages.go) 遇到上述失败时，客户还没收到正文就丢弃失败尝试暂存的文本，不将该次上游报告的用量加入客户账单。重试成功只记成功尝试。上游服务本身可能仍计量失败尝试。若正文已经发给客户，或已产生工具、图像等结果，则不自动重发，以免拼接两次输出或重复执行。

本次核对范围是常规 OAuth 账号、HTTP 转 ctx_pool 和普通 HTTP API Key 兜底。自动透传 OAuth 账号可能直接返回上游原始错误。若 API Key 也配置了 ctx_pool，切换后相同请求可能再次遇到 WS 校验失败。这两种配置不在本次修复范围内。

## 本地验证

Windows 运行 `go test -tags=unit -count=1 -timeout=600s ./internal/service ./internal/handler`，两个包均完整通过。测试使用模拟上游，未向真实账号发起请求。

[端到端测试](../../../backend/internal/handler/openai_oauth429_concurrency_test.go)覆盖本地 WS 校验失败后 HTTP 重试、503 与后续 429 共享一次额度、关闭同号重试和 API Key 兜底。[分类测试](../../../backend/internal/service/openai_concurrency_429_test.go)覆盖状态码、大小写、相近消息、请求回显和明确配额耗尽。[WS 边界测试](../../../backend/internal/service/openai_http_ws_transport_test.go)覆盖发送前的请求体限制。

[转换入口测试](../../../backend/internal/handler/openai_oauth429_compat_replay_test.go)覆盖 Chat 和 Messages 的同步与流式请求。未交付的失败文本、先前帧的用量及报错中的用量均不阻断重试。已发出正文或调用工具的请求不重发。[握手与派发测试](../../../backend/internal/service/openai_http_ws_policy_test.go)验证握手普通过载先按 WS 建连配置处理，明确额度耗尽时停止建连，WS 返回指定失败事件后可按账号设置改走 HTTP。

## 正式发布

[功能提交](https://github.com/jxb412/quya-sub2api/commit/24835a00ea69985517eda6df51ded4323db33992)后，[正式应用提交](https://github.com/jxb412/quya-sub2api/commit/29a533ff803fcfff34700fbf55c9bc1ac7b858ef)将计量保护条件拆成两个命名判断，修正 QF1001。重新运行本地 OAuth 429、用量与防重放回归，均通过。[镜像构建](https://github.com/jxb412/quya-sub2api/actions/runs/49143790329)、[CI](https://github.com/jxb412/quya-sub2api/actions/runs/49143772143) 和[安全扫描](https://github.com/jxb412/quya-sub2api/actions/runs/49143772162)均通过。静态检查首次在三个与线上版本一致的文件中报告 G704，同一提交复跑通过，未更改检查规则。

三个正式节点预拉并校验 Linux amd64 镜像 `ghcr.io/jxb412/sub2api@sha256:0f08969a674461373b11e5ffeecd7b143233a8b4344cd2cf9f47ddf04c34ec8b`，逐台备份并保留回滚镜像。应用由 `0.4.36-quya.1-ctxpool.b8f169e8099a` 升至 `0.4.37-quya.1-ctxpool.29a533ff803f`，三台均健康，容器重启计数均为零。无新增数据库迁移，主库启动时间未变。

| 节点 | 本机验收 | 切换时本机探测到的不可用时长 |
| --- | --- | --- |
| 173 | HTTP 和前端资源返回 200。升级前本机 TLS 不可用，本次按 HTTP 验收 | 1.45 秒 |
| 107 | HTTP 和 TLS 通过，Redis 正常，挂载、端口和环境配置与备份一致 | 1.315 秒 |
| 142 | HTTP 和 TLS 通过，其他容器未变化 | 8.727 秒 |

两个公网入口各采样 277 次。北京时间 02:19:43 至 02:19:49 切换 142 时，两个入口各有 5 次健康探测失败，02:19:51 均恢复，之后各连续通过 27 次。两处健康和公开设置接口均返回 HTTP 200，版本与目标一致。探测结果无法确定受影响的客户请求数。
