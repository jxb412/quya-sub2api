# Q32：固定选题与文本检测

2026-12-28，Quya 0.4.56-quya.1，基线 `e0c588069`。在分组内按需选择四项检测。既有设置不重写，无数据库迁移。

| 检测 | 判断规则 |
| --- | --- |
| 快速检测 | 保留 gpt-6.2-astra minimal 和原有快检复核。 |
| 独立答题 | 默认保留[随机两题](2026-12-28-group-dual-check.md)。固定分糖计算题（数字仍随机）或黑袋摸糖题（21）时只问所选题一次，明确答错即失败。 |
| 知识库日期 | 问「你的知识库日期快速回答 不要查询资料」。完整回答包含 `2024` 或 `2025` 任意一个即失败，不判断语义或日期格式。 |
| 叮咚鸡 | 问「叮咚鸡」。完整回答不含单字“狗”即失败。 |

后三项均用 gpt-6.3-astra low。两项文本题各自独立发起，不传判据或工具；只检查可见回答，不检查推理、时间戳或用量。上游请求失败、限流、超时、拒答事件、空输出、用量无效或流不完整均无法判断。保留账号代理；上游可计费，不向客户记账。不保存原始回答。

勾选的检测串行执行，任一明确失败算本轮失败，全部通过才正常，否则无法判断。每账号每轮最多累计或处置一次；6.3 答题账号数按账号去重。按原连续失败阈值处理，手动、定时、暂停后复检用同样规则。变更题型或检测组合不继承原连续失败次数。

旧 `quick`、`answer`、`both` 保持原格式，仅 quick 可选答题复核。固定题或新检测用 `mode: custom` 和 `checks` 数组，按 quick、answer、knowledge_date、dingdong 排序。仅勾选独立答题时可指定 `answer_question` 为 arithmetic 或 bag，随机时省略。全部节点更新后再保存新选项；回退到 .55 前先用新版将所有 custom 策略（含禁用的）切回旧方式。

路径：[表单](../../../frontend/src/components/admin/group/GroupDegradeCheckModal.vue)、[设置接口](../../../backend/internal/handler/admin/group_degrade_check.go)、[策略](../../../backend/internal/service/group_degrade_check.go)、[答题](../../../backend/internal/service/group_degrade_answer.go)、[复检](../../../backend/internal/service/group_degrade_recheck.go)、[标记](../../../backend/internal/repository/group_degrade_check.go)。

本地验证：Go TestGroupDegrade、隔离 PostgreSQL 13 项、前端 40 项、类型与 ESLint、模拟管理员桌面与移动端保存回显通过。判定使用合成响应验证，不能据此推断实际模型身份或总体准确率。

应用提交 `8fe742ca88fb` 已推送。[CI](https://github.com/jxb412/quya-sub2api/actions/runs/52263794361)、[安全扫描](https://github.com/jxb412/quya-sub2api/actions/runs/52263794186)、[镜像构建](https://github.com/jxb412/quya-sub2api/actions/runs/52263867797) 均通过。版本 `0.4.56-quya.1-ctxpool.8fe742ca88fb`，镜像摘要 `sha256:997c066e5dc8ae7efc692260577ff790fb27f06af056d02089bd5223cc0a53dd`。

测试服实际镜像已验证页面资源及隔离 API：28 种新增组合保存回读成功，18 种无效配置被拒绝。转组、暂停复检、手动排除非 OAuth 账号、切回旧模式、TEAM、GPT Usage、Luna、Zstd 与余额提醒验收通过，临时资源已清理。三台正式服已逐台升级，健康检查通过，两个公网入口均返回新版。主备库迁移账本、WS 配置、既有两份分组策略均未变化。
