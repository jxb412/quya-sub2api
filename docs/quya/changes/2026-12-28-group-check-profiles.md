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

功能提交 `d33fe22e9`，静态检查修正 `d01129964`。最终应用 `406b1544bcf17fbe75c6e1b8f318c8448118268b` 补充复检计时兼容性：管理 API 显式保存默认值、页面省略默认值，两者实际检测项相同时，仅修改复检间隔会保留原巡检时间和待确认次数。独立答题与快检后的答题复核均有[回归用例](../../../backend/internal/service/group_degrade_recheck_test.go)。

隔离 PostgreSQL 巡检 14 项通过。[完整 CI](https://github.com/jxb412/quya-sub2api/actions/runs/52288549972)、[安全扫描](https://github.com/jxb412/quya-sub2api/actions/runs/52288549905)及[镜像构建](https://github.com/jxb412/quya-sub2api/actions/runs/52288569602)通过。测试服已部署 `0.4.59-quya.1-ctxpool.406b1544bcf1`，摘要 `sha256:febdb3e696bd1ca69bfa9093717bff36ea9b54b527ba5d83b6f8154d8ebfcfbe`。

测试服验收通过：旧策略 28 种组合、新配置 14 种组合、三项各 7 档，拒绝 18 个旧规则与 41 个新增规则的非法配置。覆盖快检复核、固定题、转组、复检、恢复默认、5 种账号原因、TEAM、用量、Luna、Zstd 及余额提醒，临时数据已清理。

正式发布：预拉后分组策略有调整，切换前按最新策略重新预检。三台正式服自 0.4.58 逐台升级至上述测试服同一摘要，均健康、容器重启次数为 0，回滚镜像和配置备份已验证。主备各 324 条迁移记录、8K 约束、WS 与分组设置在升级期间保持一致。两个公网入口健康并返回目标版本。
