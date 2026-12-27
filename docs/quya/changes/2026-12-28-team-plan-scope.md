# 2026-12-28 Q11：风控 TEAM 覆盖自助 Business 套餐

基于 [0.4.53](2026-12-28-upstream-v0.2.33.md) 的 `0.4.54-quya.1`。此前账号列表显示 Business 或 Business Premium，但 TEAM 只接受原始 `team`，导致两个套餐没有进入相应审核。

| 上游套餐 | 账号列表 | 仅选 TEAM 时 |
| --- | --- | --- |
| `team` | Business | 匹配 |
| `self_serve_business_usage_based` | Business | 匹配 |
| `self_serve_business_prolite` | Business Premium | 匹配 |
| `business`、`enterprise`、`edu`、个人 Pro | 其他 | 不匹配 |

[共用匹配逻辑](../../../backend/internal/service/content_moderation.go)保留原值比较，只对两个自助套餐忽略大小写、空白、下划线和短横线。仍按凭据优先、缺失时读取 extra 的顺序取套餐。账号 ID、凭据类型、套餐取并集，排除账号仍优先。未选择 TEAM 的套餐规则不变。已选择 TEAM 不需要重新保存。后台[中文](../../../frontend/src/i18n/locales/zh/admin/channels.ts)及[英文](../../../frontend/src/i18n/locales/en/admin/channels.ts)说明同步修改。

本次无新配置、存储或 SQL 迁移，不回写账号，不影响套餐定价和调度。正式环境从 0.4.52 升级仍需执行 0.4.53 带入的 8K 约束迁移，先核验主库和逻辑备库。

本地[服务层](../../../backend/internal/service/content_moderation_team_plan_test.go)及[切号](../../../backend/internal/handler/content_moderation_quya_exclusion_scope_test.go)回归通过，覆盖正反例、实际选中套餐、视频审核、上游安全事件、旧路由及协调器切号。风控界面和套餐展示 31 项前端测试通过。

[首次完整 CI](https://github.com/jxb412/quya-sub2api/actions/runs/52151641388) 发现风控后台清理与用例修改配置时并发读写[测试仓库](../../../backend/internal/handler/openai_gateway_handler_test.go)中的同一个 map。测试仓库所有读写方法统一使用读写锁，[切号测试](../../../backend/internal/handler/content_moderation_account_gate_test.go)及首帧审核用例结束时停止后台工作协程。正式[设置仓库](../../../backend/internal/repository/setting_repo.go)每次查询返回独立 map，未修改生产读写路径。
