# Q32 手动检测恢复

Quya 0.4.60-quya.1，基于 0.4.59（应用 406b1544bcf1、文档 c8603cfd4）。转组后账号已不在原组，原来的「手动检测」也不负责将其转回。

- 在来源组的降智检测中独立保存手动恢复设置。快检固定 6.2 Astra minimal；独立答题、知识库日期、叮咚鸡可分别选用或填写模型和推理档位。答题保留随机、固定分糖或黑袋题。按检测项判定，随机答题仍是最多两题、答对一道该项通过。主动发起才请求上游，沿用原代理及原有用量边界。
- 支持选定 1–500 个账号，最多 4 个并发。账号列表单独恢复提交一个 ID，共用保存的配置。仅所选项全部明确正常时提交恢复。失败、无法判断、版本冲突、过期、冷却、人工暂停等不恢复。手动恢复和原巡检共享组租约，但不重置定时计划，不累计失败轮数。
- 按降智标记的来源组筛选。自动暂停只恢复巡检拥有的暂停；仅标记时不动分组。新版自动转组记录原绑定、优先级、转入后的绑定和自动解除的同步限制。原来已有的停用 OpenAI 组可保留绑定，不修改组状态。转组后被编辑、原有效组不可用、隐私条件不符等不覆盖。保留历史统计；用新恢复代次使旧连败失效。
- 旧版转组记录缺完整快照，须明确保存包含来源组的有效目标组合。可由部署侧按来源组在 settings 的 quya_degrade_recovery_defaults:<组号> 预置有序 ID 数组；预填仅在首次保存前有效，清空后不再套用。旧记录在提交和写回前均复核已展示的分组，恢复时替换为已保存组合，不能推断旧版同步设置。
- 使用现有 settings 和 accounts.extra，无迁移。混合版本期间旧节点回写巡检文档可能丢弃 recovery 字段；所有节点升级完成后再保存和运行。回退前先记录已保存设置；已完成的恢复不会随应用回退撤销。

入口：backend/internal/handler/admin/group_degrade_recovery.go、server/routes/admin.go；GET/PUT /api/v1/admin/groups/:id/degrade-check/recovery，POST 同路径 /run。完整管理员，排除简单模式。服务和事务见 internal/service/group_degrade_{check,recovery,restoration}.go、internal/repository/group_degrade_{check,recovery}.go；前端见 GroupDegradeCheckModal、GroupDegradeRecoveryModal、GroupDegradeMethods、AccountsView 及 admin/groups.ts。回归覆盖 GroupDegrade 服务、管理员入口、隔离 PostgreSQL、分组和账号页面。
