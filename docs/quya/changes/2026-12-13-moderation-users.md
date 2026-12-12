# 2026-12-13 风控审计范围支持指定用户

Q11 随 `0.4.33-quya.1` 源码一并提交。基于 Quya `e3a061e99e41e15a160a934d23795f658d2bb4dd`，已含官方 v0.2.29（`b0d97176144fddc6e860a011bb43e10397650165`）。构建和部署以独立发布记录为准。

## 范围与配置

需要仅对部分平台用户启用内容审计时，原有分组、模型和上游账号条件不能区分同组的不同用户。管理员可在「风控中心 → 内容审计设置 → 审计范围 → 指定用户」按邮箱搜索、多选、移除或清空。该条件由各审计引擎共享。名单留空时全部用户沿用既有范围，非空时用户、分组、模型和上游账号条件要同时满足。上游账号内部仍按账号 ID、凭据类型和套餐取并集，排除账号优先。独立的提示词审计、会话封禁和可信用户白名单规则保持原义。

在原有配置 JSON 顶层保存 `user_ids`，使用平台用户 ID。读取旧设置默认为全部，更新时省略字段保留现值，提交空数组清除限制。服务端拒绝非正 ID，去重后排序，运行时快照预编译用户集合。没有表结构变更或迁移。旧程序不识别用户范围，回退版本可能让审计重新覆盖原范围内的所有用户。

## 合并与回归入口

- [审核服务](../../../backend/internal/service/content_moderation.go)、[账号与用户范围](../../../backend/internal/service/content_moderation_accounts.go)、[图片拒绝记录](../../../backend/internal/service/content_moderation_image_safety.go) 和 [管理接口](../../../backend/internal/handler/admin/content_moderation_handler.go)。同步、选号后审核和观察模式均需按用户过滤。上游 cyber_policy 和图像安全拒绝的风控记录也按用户筛选，不改变上游拒绝结果。
- 观察模式的后台任务在队列中等待期间可能遇到名单更新。出队后重读内存快照，刚加入的用户首笔请求也应审核，已移出用户的待审任务应跳过。已经完成审核、仅待保存的日志仍使用原决策配置。
- [范围及队列测试](../../../backend/internal/service/content_moderation_quya_exclusion_scope_test.go)、[管理接口回显](../../../backend/internal/handler/admin/content_moderation_accounts_handler_test.go)、[上游策略](../../../backend/internal/service/content_moderation_cyber_test.go)、[图像拒绝](../../../backend/internal/service/content_moderation_image_safety_test.go)。
- [管理页](../../../frontend/src/views/admin/RiskControlView.vue)、[接口类型](../../../frontend/src/api/admin/riskControl.ts)、[中文](../../../frontend/src/i18n/locales/zh/admin/channels.ts)、[英文](../../../frontend/src/i18n/locales/en/admin/channels.ts) 和 [页面测试](../../../frontend/src/views/admin/__tests__/RiskControlView.spec.ts)。复用现有用户选择器，用户资料暂时无法读取时保留 ID。

## 本地验证

后端在 `backend` 执行 `go test -tags=unit -p 3 ./... -timeout=600s`，61 个包通过。新增观察模式用例在修正出队时序前复现了新用户首笔漏审，修正后通过。

Windows 本地使用合成请求和模拟审核接口。前端 `vitest run --minWorkers=1 --maxWorkers=4` 通过 398 个文件、3427 个用例，含语言键完整性、搜索选择、切换引擎、回显和清空。全量 ESLint、`vue-tsc -b` 和 `vite build` 通过。未执行容器、Linux 专用、真实上游或线上验收。
