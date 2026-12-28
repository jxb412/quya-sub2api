# Q32 独立答题答错后复核一次

0.4.61-quya.1，基于 0.4.60（应用 `139994b3cb1f`）。固定题偶发错答可能直接触发处置。分组巡检和手动检测恢复分别保存 `answer_retry_once`；只在选择独立答题时可开启，默认关闭，关闭时省略。账号页沿用来源组的恢复设置，暂停后自动复检沿用普通策略。

- 关闭时固定题只问一次，随机模式首次明确答错后换另一题。开启后无论题型，首答按原模型和档位；只有收到完整有效且明确错误的整数答案，才复用账号、代理和模型，以 max、新对话复核同题一次。保留分糖数字，黑袋补充取法及题意，不提供答案或首答。两种模式最多各发两次请求，复核可能消耗额外上游用量。
- 一次答对即通过；两次都明确答错才判该项失败，记录题型和复核失败原因。拒绝 max、429、超时、流或答案无效等均为无法判断。每账号每轮仅计一次；其他检测项的明确失败仍生效。旧的快检异常后答题复核不与新开关叠加。修改规则清除旧连败，不改变已有自动暂停的归属。
- 沿用 settings 和账号标记，不增加迁移。旧节点可能忽略此字段，全部升级后再开启，回退到旧版前先关闭。未配置时沿用原行为。

入口：`backend/internal/handler/admin/group_degrade_check.go`、`backend/internal/service/group_degrade_{answer,check,recheck,recovery}.go`、`backend/internal/repository/group_degrade_check.go`；前端 `frontend/src/api/admin/groups.ts`、`components/admin/group/` 下的 GroupDegradeMethods、两个设置弹窗及对应中英文文案。

验证覆盖：GroupDegrade 服务和管理员入口、PostgreSQL 标记、策略隔离和连续失败轮数、两个弹窗保存与回读及账号页。隔离应用使用模拟上游核对批量和单号恢复，不改真实账号。

## 交付记录

[应用提交 b287dbf01fc1](https://github.com/jxb412/quya-sub2api/commit/b287dbf01fc123b4334ae42aaffb5259d131a338)。本地 Go 巡检与管理接口专项、21 组隔离 PostgreSQL 测试、前端 58 个定向用例、ESLint、类型检查和前端构建均通过。浏览器模拟保存及刷新回读成功；隔离应用的四项联检覆盖首答正确、复核改对和两次答错，最后一类未恢复，同一账号再单独复测通过后恢复分组和优先级。

[CI](https://github.com/jxb412/quya-sub2api/actions/runs/52341939391) 的 Linux 单元及集成测试、前端、静态检查、发布工具和[安全扫描](https://github.com/jxb412/quya-sub2api/actions/runs/52341939301)通过。macOS 任务因托管执行机不足取消，部署脚本和工作流与上版一致。本地 Git Bash 通过语法与四项跨平台检查，未验证 macOS 专用的 stat 权限断言。

[镜像构建](https://github.com/jxb412/quya-sub2api/actions/runs/52341944229)通过，版本 `0.4.61-quya.1-ctxpool.b287dbf01fc1`，摘要 `sha256:41e5bfe73a695eba04fc04c1dbc2eece702f5565a0a992506b6e1c4bcc4844fd`。测试服已部署，健康且无重启。独立答题开关默认关闭、巡检及恢复分别保存、关闭、拒绝非法组合，以及用量、Luna、Zstd、TEAM、余额提醒等隔离验收通过，临时资源已清理。

三台正式服已从 0.4.60 逐台升级到上述镜像，仅替换应用容器，配置备份和回滚镜像均已核验。每台切换时本机探针分别观测到约 7.8、9.7、11.6 秒不可用，不代表全站中断。最终三台均健康，容器重启次数均为 0，两个公网入口版本一致且健康。三台的分组、账号和恢复页面资源一致，复核开关存在，未登录读取两种管理配置均返回 401。主备库迁移账本、WS、巡检及手动恢复配置均未改变，未自动开启复核。
