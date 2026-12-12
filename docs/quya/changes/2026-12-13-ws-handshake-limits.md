# 2026-12-13 握手限流先按 WS 设置重试，再回退 HTTP

Q07、Q10 随 `0.4.34-quya.1` 代码提交。开发基线 `01744960a`，上版镜像源码 `bbd7481a674d`，含官方 v0.2.29。部署情况另记。

## 变更原因和处理顺序

先前普通 OAuth 握手 429 会直接进入原账号重试。每次重试都重新选择 WS，同一账号的 HTTP 可能一次也没有机会发出。对于客户端发到网关的 HTTP 请求，经账号显式 `ctx_pool` 选择上游 WS 后，普通 429 和按既有规则识别的并发拒绝（包括 503 或错误正文中包含 503 的 too many 错误）现在按如下顺序处理。

1. 在生成帧派发前按账号的 WS 建连上限和额外重试次数尝试。单次时限包含获取连接的时间。收到明确错误即可重试，无需等满时限。连接池无可用容量、不支持 WS 时仍可提前走 HTTP。
2. 普通握手失败次数用完，用同一账号、同一代理和原 HTTP 请求回退一次。此前没有派发生成，故与「WS 已发送后允许通过 HTTP 重发一次」开关无关。
3. HTTP 仍普通限流时，才进入「普通 429 原账号重试」的次数、间隔和资格复检。只在当前客户请求的该账号内继续走 HTTP，其他账号或下一次请求可以重新尝试 WS。若普通重试关闭，首次 HTTP 回退仍执行。次数用完后按原规则决定切号或走 API Key 兜底。

原生 WS、已经派发的生成、明确额度耗尽、已产生输出或用量、模型专用限流和专用 API Key 兜底各自沿用原保护。原有账号配置直接生效，无新增字段、表或迁移，无需重写账号设置。

补充回归发现，若上游以 400 包装并发错误，单看状态码会提前回退 HTTP。握手重试与“不支持 WS”缓存现共用同一判定。优先识别并发错误，只有未命中限流规则的 400、404、405、426、501 才按不支持 WS 处理。

## 源码及验证

- [传输及握手分类](../../../backend/internal/service/openai_http_ws_transport.go)、[连接预算和 HTTP 重试](../../../backend/internal/service/openai_http_ws_policy.go)、[已计量判断](../../../backend/internal/service/openai_nonstream_encrypted_recovery.go) 和 [回归用例](../../../backend/internal/service/openai_http_ws_policy_test.go)。
- 管理端 [中文](../../../frontend/src/i18n/locales/zh/admin/accounts.ts)、[英文](../../../frontend/src/i18n/locales/en/admin/accounts.ts) 更新两项重试提示。账号表单与语言键共 290 项 Vitest 通过，修改文件 ESLint 通过。
- 本地 Windows 合成验证。服务专项 `go test -tags=unit ./internal/service -run 'Test.*(HTTPWS|OpenAIOAuth429|OpenAIMeteredRateLimit)' -count=1` 通过，覆盖 3000 毫秒、额外 0 次等设置。另在完整处理器注入离线模拟拨号器，18 种场景通过，包含 Responses、Chat、Messages、关闭普通 429 重试、换号、真实额度耗尽信号与派发后保护。设置 WS 额外 1 次、普通 429 额外 2 次时，持续普通限流的单个账号实际经历 2 次握手、3 次 HTTP 请求。结果来自模拟上游。
