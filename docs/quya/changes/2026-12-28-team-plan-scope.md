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

## 发布与验收

- 实现 `e5799b665b9e`，测试修正后[最终提交](https://github.com/jxb412/quya-sub2api/commit/f1149d0fabf18f1a88c84f62ffb435eb5fb3b956) `f1149d0fabf1`。相关切号、账号排除及 WS 首帧审核用例连续 20 轮通过，随机顺序的 handler 全包单测通过。
- [CI](https://github.com/jxb412/quya-sub2api/actions/runs/52153333314) 的 Linux 单元及集成、Go 静态检查、前端和发行辅助检查通过。[安全扫描](https://github.com/jxb412/quya-sub2api/actions/runs/52153333341)及[15 项发布前检查和构建](https://github.com/jxb412/quya-sub2api/actions/runs/52153334639)通过。
- macOS 脚本检查首次因托管运行器容量不足未执行，[重跑](https://github.com/jxb412/quya-sub2api/actions/runs/52153333314/job/161275143248)通过，最终 CI 成功。
- 镜像 `ghcr.io/jxb412/sub2api@sha256:ba7982bce1ad09e232368e0ec5bcf0830e7754fd64cd7903197ef8ec6f3594f9`，Linux amd64，版本 `0.4.54-quya.1-ctxpool.f1149d0fabf1`。测试服健康、零重启，数据库及 Redis 保持原样，原 316 条迁移记录、8K 约束、备份及风控页面的中英文说明核验通过。
- 在隔离临时库按 TEAM（含排除）→ PRO → TEAM（取消排除）运行 14 个合成账号、24 笔请求。12 笔按关键词拦截且无转发，另 12 笔正常到达本地模拟上游。审核与用量记录逐账号相符，未改动套餐。其中三个 OAuth 账号用于验证三种 TEAM 套餐在转发前拦截，未连接真实上游。
- GPT 用量与单次结算、Luna 第 11 次本地 400、Zstd 默认并发 16 及两次明确拒绝回退、降智巡检转组与复检、个人余额提醒（12 笔模拟结算、3 封预期邮件）通过。临时资源已清理。
- 准备阶段三台正式服均已预拉并验证镜像，使用相同摘要从 `0.4.52-quya.1-ctxpool.a21159b9a022` 升级。

## 正式上线

1. 主库与逻辑备库分别备份数据库结构、迁移账本及 Atlas 元数据，校验备份可读取。`usage_logs`、`schema_migrations` 不在逻辑复制范围内，先在备库、后在主库执行[官方 8K 用量约束](../../../backend/migrations/254_allow_8k_image_usage.sql)。主库首次执行未提交，核对原约束与 323 条记录完整后重试成功。两边账本均为 324 条，旧记录及 Atlas 校验值不变，复制进度已追过主库变更后的标记。
2. 在各节点保留原配置和回滚镜像，逐台替换应用。三台均健康、零重启，WS、降智策略、余额提醒设置及关联容器核验通过。按切换顺序，本机健康检查采样未响应累计约 8.7、9.7、12.3 秒。双公网入口最终健康及版本均正确。
3. 如需回退应用，恢复原镜像和应用配置，保留向后兼容的 8K 约束，避免影响新产生的 8K 记录。
