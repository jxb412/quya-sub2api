# Q32 自动转组后启用同步调用

2026-12-27 · 0.4.52-quya.1 · Quya 基线 `5488ef2cb`，官方 v0.2.32（`998890b2d`）。

在「分组管理 → 降智检测 → 自动转组」勾选「转组后启用同步调用」，保存后对该组新发生的自动转组生效。默认关闭，原来禁止同步调用的账号仍保留限制。开启后，账号达到确认轮次并成功转入目标分组时，关闭账号的「禁用同步调用」，允许非流式请求。其他入口规则照常生效。

- `backend/internal/handler/admin/group_degrade_check.go`、`backend/internal/service/group_degrade_check.go`：策略与最近一次报告保存 `enable_sync_on_reassign`。没有转组目标不能启用。旧策略缺省为关闭，切换到仅标记或暂停时清空。
- `backend/internal/repository/group_degrade_check.go`：复核策略和任务的一致性。仅在成功转组的事务中移除 `accounts.extra.openai_disable_sync`，保留其他账号键；同事务写标记、历史和新旧分组调度事件，提交后刷新调度快照。仅标记、未确认、手动暂停、复检、失败回滚均不解除限制。
- `frontend/src/components/admin/group/GroupDegradeCheckModal.vue`、`frontend/src/api/admin/groups.ts`、`frontend/src/i18n/locales/{zh,en}/admin/overview.ts`：仅自动转组显示开关。最近报告显示当次策略，与当前编辑独立。
- 复用现有 settings 和账号字段，无迁移。此操作与 Q04 同步转流、Q07 WS 无关，不追溯已转组账号，不阻止后续外部编辑。关闭策略或回退镜像不反向更改已经转组的账号。各节点均升级后再开启。

## 验证

本地 Go 专项 `^TestGroupDegrade`、禁同步路由测试与隔离 PostgreSQL `^TestGroupDegradePostgres`（11 组）通过。覆盖旧策略、确认轮次、策略变化、手动暂停、成功转组后的账号资格与快照字段、目标组校验及调度事件失败回滚。管理端 40 项 Vitest、类型检查和变更文件 ESLint 通过。

## 发布记录

[应用提交 `a21159b9a022`](https://github.com/jxb412/quya-sub2api/commit/a21159b9a022a59c877b4a8eb32ec7e1266aaf75) 的 [CI](https://github.com/jxb412/quya-sub2api/actions/runs/52121094561)、[安全扫描](https://github.com/jxb412/quya-sub2api/actions/runs/52121094566)与[镜像构建](https://github.com/jxb412/quya-sub2api/actions/runs/52121124214)均通过。已核对 Linux amd64 镜像、源码提交、版本 `0.4.52-quya.1-ctxpool.a21159b9a022` 与摘要 `sha256:881d6f01b2870f834431774896af7ee33a7cb2e55093976049be79e0f779af7b`。

测试服已升级并核对版本、健康状态、前端开关和迁移账本。用临时数据库验证勾选后保存与回读、取消后清除、未选目标分组或选择自动暂停时拒绝开启；未用真实账号执行降智检测。转组的账号字段变更与回滚由隔离 PostgreSQL 专项验证。复检、GPT 用量、Luna、Zstd 和余额提醒回归通过，临时资源已清理。

三台正式服按同一摘要预拉后，从 0.4.50 逐台升级到 0.4.52。每台切换后验证容器、版本、运行配置、健康、WS、相邻服务和回滚条件，重启计数均为 0。切换期间各节点本地健康探测累计未通过约 16.3、18.8 和 23.6 秒（单机采样，不代表公网中断时长）。两处公网入口复查均返回新版本且健康。升级前后 323 条迁移账本及分组降智策略校验一致。Q33 个人余额提醒随本版首次上线，保留关闭的总开关。
