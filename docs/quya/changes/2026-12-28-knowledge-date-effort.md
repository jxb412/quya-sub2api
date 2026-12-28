# Q32：知识库日期检测改用 xhigh

2026-12-28，Quya 0.4.57-quya.1，基线 `b4adce4f1`。在同账号对照中，low 对日期问题的回答容易与快检结论相反。根据管理员选择，仅将知识库日期检测改为 `gpt-6.3-astra` 的 `xhigh`。抽样结果不代表模型身份或总体准确率。

提问仍为「你的知识库日期快速回答 不要查询资料」。只在完整有效的可见正文查找 `2024` 或 `2025`，任一出现即判该项降智，不解析日期语义。有效回答不含二者即通过，包括没有给出年份的回答；超时、429、断流等仍为无法判断。保留 12 秒单题超时、账号代理及原检测组合。快检仍为 6.2 minimal，叮咚鸡、独立答题与快检复核仍为 6.3 low。

[请求和判定](../../../backend/internal/service/group_degrade_answer.go)按题目指定推理档位，单独日期检测的 method 为 `oauth_xhigh_knowledge_date`。[分组页面](../../../frontend/src/components/admin/group/GroupDegradeCheckModal.vue)分别显示各答题项档位，并同步更新中英文提示。沿用[原有设置](2026-12-28-group-checks.md)，不添加开关、不重写策略，不改数据库结构。已选中日期检测的分组升级后自动使用新档位，回退 .56 会恢复 low。

本地验证：后端 TestGroupDegrade 通过，[请求测试](../../../backend/internal/service/group_degrade_answer_test.go)核对上游请求模型和推理档位，覆盖单个年份、两个年份、无年份、部分响应和限流。前端 40 项测试、类型检查及 ESLint 通过。

提交 `b380c41d5bbd` 未单独切换服务器。与[账号降智原因](2026-12-28-account-degrade-reasons.md)一同随 `9e206d89ec4e` 发布，测试服核对了实际前端包中的 xhigh 和 low 标签，正式服三台均完成升级。
