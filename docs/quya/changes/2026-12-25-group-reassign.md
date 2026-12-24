# Q32 分组降智检测：自动转组

2026-12-25 · 0.4.49-quya.1 · 延续[原有巡检规则](2026-12-24-group-degrade-check.md)。

在分组管理 → 降智检测中选择自动转组，勾选 1–50 个其他已启用的 OpenAI 分组后保存。快检、答题和连续失败判断不变。确认降智且原可调度时仅保留所选分组；已在目标的绑定保持优先级，新增绑定按选择顺序设置优先级。即使手动检测包含暂停账号，也不移动或恢复已暂停账号。恢复正常不自动转回。转组失败不改为暂停。

- `backend/internal/handler/admin/group_degrade_check.go` 与 `backend/internal/service/group_degrade_check.go`：完整管理员可维护 `reassign_group_ids`。非空与自动暂停互斥，保存及运行时检查转组环。最近一次报告独立保留当时的目标、成功/失败数量及每账号结果。
- `backend/internal/repository/group_degrade_check.go`：同一事务复核运行租约、策略、账号、绑定及目标组，检查隐私要求，写入绑定、标记、去重拦截历史与覆盖新旧组的调度事件。提交后刷新账号快照。转组和暂停均计入拦截数。
- `frontend/src/components/admin/group/GroupDegradeCheckModal.vue`、`frontend/src/api/admin/groups.ts`、中英文分组文案：支持多选、筛选和失效提示。
- 使用现有 settings、account_groups、accounts.extra 及 scheduler_outbox，无迁移。旧策略没有目标列表，保留原行为。各节点均升级后再开启，旧节点可能重写策略丢失新字段。回滚前关闭转组；切回旧镜像不会恢复历史绑定。


## 验证

本地 Go 服务专项 `^TestGroupDegrade`、隔离 PostgreSQL `^TestGroupDegradePostgres`（5 组）通过，覆盖多目标替换、已有优先级、手动暂停、不确定及过期结果、转组环、上限和回滚。前端弹窗和文案 15 项测试、类型检查与 ESLint 通过。
