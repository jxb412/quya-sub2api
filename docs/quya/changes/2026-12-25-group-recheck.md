# Q32 分组降智检测：暂停后自动复检

2026-12-25 · 0.4.50-quya.1 · 延续[分组巡检](2026-12-24-group-degrade-check.md)和[自动转组](2026-12-25-group-reassign.md)。

在「分组管理 → 降智检测 → 标记并自动暂停」下启用「暂停后自动复检」。默认关闭，勾选时预填 30 分钟，可填 1–1440 的整数。仅标记、自动转组与自动复检互斥。普通巡检仍按原来的连续失败轮次判断是否暂停。普通巡检间隔为 0 时也能复检手动巡检新触发的自动暂停。

- 从每个账号实际暂停时间算起，到期后由原分组按当前检测方式和账号代理复检。调度器每 15 秒扫描一次，分组任务互斥，忙时顺延。一次明确正常即可恢复调度；仍降智或无法判断时保持暂停，从本次结果起再等相同分钟数。账号的调度状态对所有分组生效，复检不移动账号。
- 仅管理本次连续启用期间新暂停的账号。单改复检分钟数按原暂停或上次复检时间重新算，不重置其他账号的连续失败次数。关闭复检、关闭巡检或切换处置方式后停止复检，已暂停账号仍暂停，再开不会接管旧暂停。手动检测包含暂停账号时，待复检账号仅报告，不提前恢复。
- 手动暂停（包括再次暂停）、手动恢复、禁用或置错撤销复检资格。恢复前复核原组绑定、账号、运行租约、策略版本、暂停标记及可调度条件。限流、过载、临时不可调度和按规则已过期的账号不会被复检强制恢复。自动恢复刷新调度快照，作废各组恢复前的连续失败计数。重复复检不重复记拦截历史。

## 维护

- `backend/internal/handler/admin/group_degrade_check.go`、`backend/internal/service/group_degrade_{check,recheck}.go`：`recheck_minutes` 为 0 或缺省表示关闭。独立的 `next_recheck_at` 和 `last_recheck` 保留常规检测结果、计划与复检恢复/等待数。复用跨节点租约，中断后按持久化暂停标记补扫。
- `backend/internal/repository/{group_degrade_check,account_repo}.go`：使用现有 settings、accounts.extra 和 scheduler_outbox。调度状态、标记与事件同事务更新，手动操作优先。无新增表、列或迁移。
- `frontend/src/components/admin/group/GroupDegradeCheckModal.vue`、`frontend/src/api/admin/groups.ts` 和中英文分组文案：互斥校验、分钟数与独立复检状态。
- 全部节点升级后刷新管理页再启用；旧程序回写设置会丢失新字段。回退前先关闭复检；旧程序不会自动恢复已暂停账号。

## 验证

本地 Go 服务专项 `^TestGroupDegrade` 及隔离 PostgreSQL `^TestGroupDegradePostgres`（10 组）通过。覆盖有效期、复检独立计时、任务中断、单次恢复、失败再等待、无结论、手动撤权、跨组隔离、冷却拦截、调度事件回滚与原有转组。管理端处理器编译、前端弹窗及文案 19 项测试、类型检查和 ESLint 通过。

## 发布记录

- 业务提交 [3e78fb723](https://github.com/jxb412/quya-sub2api/commit/3e78fb723aeeb93142115f6f159341ec6d58b2da)。补齐 PostgreSQL 测试中的类型断言检查后，以 [1e223baa7](https://github.com/jxb412/quya-sub2api/commit/1e223baa71847c9b4f090403c9fbc8497a29e2e2) 为发布版本。[安全扫描](https://github.com/jxb412/quya-sub2api/actions/runs/51771054926)及[镜像构建](https://github.com/jxb412/quya-sub2api/actions/runs/51771066813)通过。版本 `0.4.50-quya.1-ctxpool.1e223baa7184`，镜像 `ghcr.io/jxb412/sub2api:ctx-pool-1e223baa71847c9b4f090403c9fbc8497a29e2e2`，摘要 `sha256:793083c6728bbc148bb393f11dda0a9535312322a28e811458c4d8830e7f8860`。
- 测试服升级后健康，重启计数 0，管理端复检控件已发布。用隔离的合成数据验证分钟范围、开关及互斥、独立计时、重新启用不复用旧授权、转组规则；临时资源已清理。暂停、复检结论和恢复事务由本地及镜像流水线合成测试验证，未对真实账号触发答题。
- [独立 CI](https://github.com/jxb412/quya-sub2api/actions/runs/51771054831)：首轮临时 PostgreSQL 启动超时，重跑后单元及集成测试、前端、静态和发布工具检查通过。macOS 脚本任务两次未分配到执行机，未运行；部署脚本和检查定义与[已通过的基线](https://github.com/jxb412/quya-sub2api/actions/runs/51632788348/job/159595964232)相同。

## 正式升级

2026-12-25 按指令将三台正式服逐台切到上述同一镜像。节点与两个公网入口的版本、健康检查均通过，容器重启计数为 0。各节点本地健康探针不可用约 10.8、10.5、15.9 秒，不代表公网中断时长。已核对 WS、运行配置、依赖容器、迁移记录与巡检策略未变，保留回退镜像与配置。复检默认关闭，本次未开启。
