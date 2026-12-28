# Q32 手动检测恢复

Quya 0.4.60-quya.1，基于 0.4.59（应用 406b1544bcf1、文档 c8603cfd4）。转组后账号已不在原组，原来的「手动检测」也不负责将其转回。

- 在来源组的降智检测中独立保存手动恢复设置。快检固定 6.2 Astra minimal；独立答题、知识库日期、叮咚鸡可分别选用或填写模型和推理档位。答题保留随机、固定分糖或黑袋题。按检测项判定，随机答题仍是最多两题、答对一道该项通过。主动发起才请求上游，沿用原代理及原有用量边界。
- 支持选定 1–500 个账号，最多 4 个并发。账号列表单独恢复提交一个 ID，共用保存的配置。仅所选项全部明确正常时提交恢复。失败、无法判断、版本冲突、过期、冷却、人工暂停等不恢复。手动恢复和原巡检共享组租约，但不重置定时计划，不累计失败轮数。
- 按降智标记的来源组筛选。自动暂停只恢复巡检拥有的暂停；仅标记时不动分组。新版自动转组记录原绑定、优先级、转入后的绑定和自动解除的同步限制。原来已有的停用 OpenAI 组可保留绑定，不修改组状态。转组后被编辑、原有效组不可用、隐私条件不符等不覆盖。保留历史统计；用新恢复代次使旧连败失效。
- 旧版转组记录缺完整快照，须明确保存包含来源组的有效目标组合。可由部署侧按来源组在 settings 的 quya_degrade_recovery_defaults:<组号> 预置有序 ID 数组；预填仅在首次保存前有效，清空后不再套用。旧记录在提交和写回前均复核已展示的分组，恢复时替换为已保存组合，不能推断旧版同步设置。
- 使用现有 settings 和 accounts.extra，无迁移。混合版本期间旧节点回写巡检文档可能丢弃 recovery 字段；所有节点升级完成后再保存和运行。回退前先记录已保存设置；已完成的恢复不会随应用回退撤销。

入口：backend/internal/handler/admin/group_degrade_recovery.go、server/routes/admin.go；GET/PUT /api/v1/admin/groups/:id/degrade-check/recovery，POST 同路径 /run。完整管理员，排除简单模式。服务和事务见 internal/service/group_degrade_{check,recovery,restoration}.go、internal/repository/group_degrade_{check,recovery}.go；前端见 GroupDegradeCheckModal、GroupDegradeRecoveryModal、GroupDegradeMethods、AccountsView 及 admin/groups.ts。回归覆盖 GroupDegrade 服务、管理员入口、隔离 PostgreSQL、分组和账号页面。

## 实现和验证

[应用提交 61c1ab6cf](https://github.com/jxb412/quya-sub2api/commit/61c1ab6cf63f050637cfd8165c810233e428869e)，[复用分组比对及测试类型检查 139994b3c](https://github.com/jxb412/quya-sub2api/commit/139994b3cb1f043ed9a0b8ae1c3892bb7eb2b21b)。本地后端 GroupDegrade 服务和管理员入口回归通过，隔离 PostgreSQL 21 个顶层用例通过。另用完整迁移、真实管理接口及进程内模拟上游验证：三个账号四项联检，两个恢复、一个末项失败保留原组；单独复测全部通过后恢复其分组及优先级。未对真实客户账号发起恢复。

前端 ESLint、类型检查、3,654 个测试、生产构建通过。浏览器以合成管理员、模拟响应核对批量选择、单号发起、人工暂停禁选、保存回读和结果显示。

[镜像构建](https://github.com/jxb412/quya-sub2api/actions/runs/52321098888)通过。测试服已部署 0.4.60-quya.1-ctxpool.139994b3cb1f，摘要 sha256:e8c3eacb1a65c3d2c1ad4cb8ad538b821803d7e03549c6cac1c243cba5e740bc。隔离验收通过：默认分组预填与清空、设置独立保存、旧标记来源预览、过期预览和正常账号拒绝、无有效凭据整轮不确定不恢复，以及原分组策略、账号原因、Zstd、用量、余额提醒等回归。临时资源已清理。

[CI](https://github.com/jxb412/quya-sub2api/actions/runs/52321090071) Linux 单元和集成测试、前端、静态检查、发布工具及[独立安全扫描](https://github.com/jxb412/quya-sub2api/actions/runs/52321090169)通过。macOS 任务首次及重跑均因托管执行机容量不足取消。部署脚本和工作流与[上版通过的版本](https://github.com/jxb412/quya-sub2api/actions/runs/52288549972)一致。本地 Git Bash 验证语法和四项跨平台部署检查，无法验证 macOS 专用 stat 文件权限断言。

三台正式服已从 0.4.59 逐台升级至上述 0.4.60 镜像，仅替换应用容器，保留配置备份和回滚镜像。切换期间各节点本机探针分别记录约 13.4、14.9、29.9 秒不可用，不能据此推断全站中断时间。最终三台均健康，容器重启次数均为 0，两个公网入口健康且版本一致。已核对三台批量、单号恢复的前端资源及接口鉴权（未登录返回 401）。

原定时巡检策略保持不变。复查确认新增一份独立手动恢复设置，勾选四项且须全部通过；历史转组缺少快照时使用指定的 14 个启用组，排除停用组。本次发布验证未对正式账号执行复测或恢复。
