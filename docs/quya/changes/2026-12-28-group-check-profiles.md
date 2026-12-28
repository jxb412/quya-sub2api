# Q32：按检测项选择模型与档位

2026-12-28，Quya 0.4.59-quya.1，基线应用 `9e206d89ec4e`、文档 `4a7745356186`。不同测试需要的模型和推理强度可能不同。管理员现在可以在[分组巡检](../../../frontend/src/components/admin/group/GroupDegradeCheckModal.vue)分别选用常用模型或手填名称，并独立选择推理档位、恢复默认值。

| 项目 | 默认模型 | 默认档位 |
| --- | --- | --- |
| 快检（固定） | gpt-6.2-astra | minimal |
| 独立答题、快检异常后的答题复核 | gpt-6.3-astra | low |
| 知识库日期 | gpt-6.3-astra | xhigh |
| 叮咚鸡 | gpt-6.3-astra | low |

[管理员 API](../../../backend/internal/handler/admin/group_degrade_check.go) 与 [策略](../../../backend/internal/service/group_degrade_profiles.go) 限制模型名 1–128 字符，档位为 none、minimal、low、medium、high、xhigh、max。上游明确拒绝或响应无效时该项无法判断。快检专用的 6.2 minimal 判据不可覆盖。

仅当活动项有自定义值时，前端提交 `mode=profiled`、`checks` 和 `check_profiles`。旧版本遇到新模式不会按原模型执行。恢复默认可回到原策略格式。保存于现有分组设置，不改数据库，不回填旧数据。回滚前须把使用 profiled 的分组还原默认配置。

[执行](../../../backend/internal/service/group_degrade_check.go)和[请求](../../../backend/internal/service/group_degrade_answer.go)按已保存版本取值，固定题、随机两题、定时、手动与[暂停复检](../../../backend/internal/service/group_degrade_recheck.go)共用。改模型后不延续原连续失败计数。原判题规则、代理、处置、超时不变。[账号标记](../../../backend/internal/repository/group_degrade_check.go)随新模式记录各项请求模型和档位，不记录回答。

本地验证：服务和仓库层 TestGroupDegrade；管理页、弹窗及语言包 44 项；vue-tsc、ESLint、浏览器中英文和窄屏检查。用模拟上游核对实际请求及不支持档位时的行为。
