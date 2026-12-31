# Quya 自有修改档案

维护日期为 2027-01-01。范围是本仓库当前代码及其可核实历史。运行环境的账号、密钥、连接配置和客户对话不在这里保存。

| 记录 | 用途 |
| --- | --- |
| [自定义功能索引](CUSTOMIZATIONS.md) | 汇总 Q01–Q33，按功能查找代码、维护状态和验证入口 |
| [v0.2.34 合并与验证](changes/2027-01-01-upstream-v0.2.34.md) | 原生 WS 拨号、渠道限制 404、预检仅留证和运维告警迁移 255 |
| [Q11 / Q30 空完成与用户白名单](changes/2026-12-30-empty-response.md) | Responses 按实际输出验收；本地会员跳过内容审核 |
| [Q11 TEAM 套餐范围](changes/2026-12-28-team-plan-scope.md) | 账号风控覆盖 Business 和 Business Premium 的两个自助套餐，不扩大到 Enterprise |
| [v0.2.33 合并与本地验证](changes/2026-12-28-upstream-v0.2.33.md) | 对照 101 个双方改动路径，记录 30 个文本冲突、71 个自动合并结果及两份 254 迁移 |
| [Q33 个人余额提醒](changes/2026-12-26-balance-notify.md) | 用户自选阈值和已验证的收件邮箱，实际扣费使余额跌破阈值时提醒 |
| [Q32 分组巡检](changes/2026-12-24-group-degrade-check.md) | 快检、独立答题、[暂停后自动复检](changes/2026-12-25-group-recheck.md)、[多目标转组](changes/2026-12-25-group-reassign.md)及[转组后启用同步调用](changes/2026-12-27-group-reassign-sync.md) |
| [Q31 API Key Zstd 统计与并发](changes/2026-12-24-api-key-zstd-stats.md) | 后台自定义压缩并发，查看成功占比、跳过、回退、请求体大小和耗时 |
| [Q30 GPT 用量补全](changes/2026-12-24-gpt-usage-fallback.md) | 成功回答缺失用量时，按标准格式回传并沿用原有计费流程 |
| [当前功能台账](REGISTER.md) | 按稳定编号记录必须保留的行为、配置、源码、测试及官方替代规则 |
| [修改历史与失效方案](HISTORY.md) | 查日期、提交及被后续方案替代或撤销的内容 |
| [v0.2.28 合并与本地验证](changes/2026-12-10-upstream-v0.2.28.md) | 续聊、加密恢复、账号 429、官方图片与价卡、迁移实测 |
| [官方合并指南](MERGE-GUIDE.md) | 合并前后逐项核对，特别检查自动合并没有提示的语义冲突 |
| [相对官方的完整差异路径](UPSTREAM-DIFF-MANIFEST.md) | 固定基线下所有净差异文件；避免只凭近期记忆漏掉历史代码 |
| [新修改记录模板](changes/TEMPLATE.md) | 后续每次自定义修改或官方替代都追加一条记录 |
| [既有详细维护说明](../QUYA-CUSTOMIZATIONS.md) | 原有业务规则及专题文档入口，继续保留 |

当前源码为 Quya `0.4.67-quya.1`，基于[官方 v0.2.34](changes/2027-01-01-upstream-v0.2.34.md)。0.4.66 [空完成与白名单](changes/2026-12-30-empty-response.md) 沿用[官方 v0.2.33 合并版本](changes/2026-12-28-upstream-v0.2.33.md)（`efc24fdc0`）。上一基线为[官方 v0.2.32](changes/2026-12-22-upstream-v0.2.32.md)（`998890b2d`）。0.4.65 [多视频、参考图片与会员限额](changes/2026-12-29-video-media.md)；0.4.64 [分组视频识别与独立倍率](changes/2026-12-29-group-video-read.md)；0.4.63 [分组巡检并发设置](changes/2026-12-29-group-concurrency.md)；0.4.62 [知识库日期复核与视频节点范围](changes/2026-12-29-date-retry-video-nodes.md)；0.4.61 [答错后复核一次](changes/2026-12-29-answer-retry.md)；0.4.60 [手动检测恢复](changes/2026-12-28-group-recovery.md)；0.4.59 [按检测项选择模型与档位](changes/2026-12-28-group-check-profiles.md)；0.4.58 [账号列表降智原因](changes/2026-12-28-account-degrade-reasons.md)；0.4.57 [知识库日期 xhigh](changes/2026-12-28-knowledge-date-effort.md)；0.4.56 [固定题型与文本检测](changes/2026-12-28-group-checks.md)；0.4.55 [Q32](changes/2026-12-28-group-dual-check.md)；0.4.54 只调整 Q11 的 TEAM 范围；从 0.4.52 升级仍需核对[两份 254 迁移](REGISTER.md#数据库与文档边界)。

源码版本和本地验证不代表服务器已升级。按[项目约定](../../AGENTS.md)，自有修改完成后更新清单、检查、推送、构建镜像，先在测试服升级验收，再为三台正式服预拉镜像并核对回退条件。正式切换按用户指令执行。

## 状态约定

- **保留**：官方合并后必须继续提供对应行为；允许重构实现，不允许静默改变默认值或边界。
- **官方优先／组合保留**：官方已覆盖的协议、模型或价格实现优先；Quya 的开关、计费、隔离和调度规则仍需接回。
- **历史／已替代**：仅用于追溯；不能当作当前实现要求。
- **已撤销**：不能因为旧提交或旧说明还在就重新启用。
- **待实测**：代码和本地回归有依据，真实上游或运行环境验收尚未证明。

本档案能帮助发现和处理冲突，不能让 Git 永远不出现冲突。后续每次合并都要比较行为及测试，而不是整文件选择“ours/theirs”。已有专题若与台账冲突，先按代码、最新用户要求和最近有效提交核实，再修正文档；不要按旧文档直接回退功能。

PHP 商城与循环脚本、服务器代理配置以及独立视频分支各自维护。不能把本仓库中上游已有的 Seedance/MiniMax 文件，或另一分支上做过的功能，直接当成当前 Quya 相对官方的净差异。具体路径以本次差异清单为准。

2026-12-18 [Q29 OpenAI API Key 请求压缩](changes/2026-12-18-api-key-zstd.md)。默认关闭，合并时检查调度快照、HTTP 压缩和账号开关独立保存。
