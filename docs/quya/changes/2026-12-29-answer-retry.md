# Q32 独立答题答错后复核一次

0.4.61-quya.1，基于 0.4.60（应用 `139994b3cb1f`）。固定题偶发错答可能直接触发处置。分组巡检和手动检测恢复分别保存 `answer_retry_once`；只在选择独立答题时可开启，默认关闭，关闭时省略。账号页沿用来源组的恢复设置，暂停后自动复检沿用普通策略。

- 关闭时固定题只问一次，随机模式首次明确答错后换另一题。开启后无论题型，首答按原模型和档位；只有收到完整有效且明确错误的整数答案，才复用账号、代理和模型，以 max、新对话复核同题一次。保留分糖数字，黑袋补充取法及题意，不提供答案或首答。两种模式最多各发两次请求，复核可能消耗额外上游用量。
- 一次答对即通过；两次都明确答错才判该项失败，记录题型和复核失败原因。拒绝 max、429、超时、流或答案无效等均为无法判断。每账号每轮仅计一次；其他检测项的明确失败仍生效。旧的快检异常后答题复核不与新开关叠加。修改规则清除旧连败，不改变已有自动暂停的归属。
- 沿用 settings 和账号标记，不增加迁移。旧节点可能忽略此字段，全部升级后再开启，回退到旧版前先关闭。未配置时沿用原行为。

入口：`backend/internal/handler/admin/group_degrade_check.go`、`backend/internal/service/group_degrade_{answer,check,recheck,recovery}.go`、`backend/internal/repository/group_degrade_check.go`；前端 `frontend/src/api/admin/groups.ts`、`components/admin/group/` 下的 GroupDegradeMethods、两个设置弹窗及对应中英文文案。

验证覆盖：GroupDegrade 服务和管理员入口、PostgreSQL 标记、策略隔离和连续失败轮数、两个弹窗保存与回读及账号页。隔离应用使用模拟上游核对批量和单号恢复，不改真实账号。
