# Q32：快检与独立答题双选

2026-12-28，Quya 0.4.55-quya.1。基线 6bd2131b3，官方 v0.2.33。原快检复核只能用答题覆盖快检，不能独立检测两项。新增方式由管理员在分组内选择，升级不替用户改动策略。无数据库迁移。

| 模式 | 执行与判定 |
| --- | --- |
| quick | 默认，gpt-6.2-astra minimal。仅这一模式允许 verify_answer=true，快检异常时再按答题结果判定。 |
| answer | 只跑 gpt-6.3-astra low 答题，复核也使用同一个答题器。 |
| both | 两项依次运行，任一明确异常即本轮失败；两项都正常才通过，否则无法判断。与 verify_answer 互斥。 |

同一轮不重复累计或处置。手动、定时、暂停后复检共用判断逻辑，保留阈值、手动恢复保护、转组后同步调用和原账号代理。双检复检须两项正常才恢复。答题取分糖和黑袋两种模板随机排序，首题答对就结束，明确答错才换题，两道都明确答错才记答题失败。异常终帧、超时、限流不作为错题。答题检查计账号而非题数，产生上游用量，不写客户账单。

黑袋题可按形状选取、不放回、取前不知口味。12 星必含苹果和桃子，9 圆必有非西瓜，故 21 足够；每种形状均先取完西瓜再苹果最后桃子时，20 颗内要么一边全是西瓜，要么两边都没有桃子。分糖限 12 秒，黑袋限 45 秒，两题共用 60 秒上限。

同账号同代理只读对照：28 组有效配对中，6.2 返回含 none 的档位列表 23 次，6.3 为 0 次，故不换快检模型。另抽测 8 个账号，1 个限流，7 个完成两题；4 个快检异常账号中，分糖全对，黑袋 3 错 1 对，黑袋耗时 35.6–43.8 秒。3 个快检正常账号两题均对。样本不能证明模型身份或给出总体准确率。

代码：[判定](../../../backend/internal/service/group_degrade_check.go)、[快检](../../../backend/internal/service/group_degrade_probe.go)、[答题](../../../backend/internal/service/group_degrade_answer.go)、[标记](../../../backend/internal/repository/group_degrade_check.go)、[表单](../../../frontend/src/components/admin/group/GroupDegradeCheckModal.vue)。复用 settings 和账号 extra；双检记录 probe_model 和 answer_model。旧版本不识别 both，回滚前先在新版将双选分组改回单选并保存。

首版 68e7f890db44。后端 TestGroupDegrade、隔离 PostgreSQL TestGroupDegradePostgres（12 项）、前端 GroupDegradeCheckModal 及翻译测试（33 项）通过。浏览器以模拟管理员验证双选保存、刷新回显、空选拦截和切回快检复核。静态检查指出数据库测试的类型断言未检查结果，已加入显式断言。发布与验收结果另记。
