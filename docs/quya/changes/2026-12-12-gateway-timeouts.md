# Q24 下游写入超时（2026-12-12）

源码 `fc60614e7532`。非流式图片可能一次写出完整正文；大响应在慢速链路上可能超过原来的 120 秒。延长图片写入时限不改变上游生成时限、SSE 心跳、计费或重试。

- `backend/internal/server/http.go` 与 `backend/cmd/server/wire_gen.go`：进入 HTTP 处理器时按 POST 路径精确选择。图片生成与编辑使用 600 秒；其他路径沿用 `gateway.downstream_write_timeout_seconds`（默认 120）。仍按每次 Write/Flush 设置和清理截止时间。
- `backend/internal/service/setting_gateway_write_timeout.go`、`setting_parse.go`、`setting_update.go`、`backend/internal/handler/admin/setting_handler*.go` 和 DTO：复用 settings 表中的 `downstream_write_timeout_seconds`、`image_downstream_write_timeout_seconds`。两者均允许 0–3600 秒，0 禁用单项，缺项不覆盖。保存后当前实例下次读取生效，其他健康实例缓存 5 秒；数据库异常时沿用上次有效值。无需迁移，旧版本忽略这两个键。
- `frontend/src/views/admin/SettingsView.vue`、`frontend/src/api/admin/settings.ts`、中英文网关设置：表单独立校验并保存。
- 专项验证：后端 `go test -tags=unit ./internal/server ./internal/pkg/httputil ./internal/service ./internal/handler/admin -run 'GatewayWriteTimeout|WriteTimeout|HTTPServer'`，前端 `SettingsView.spec.ts`。检查选路、独立禁用、部分更新、无效输入、缓存与写入期限。构建和测试服务器部署结果另记。
