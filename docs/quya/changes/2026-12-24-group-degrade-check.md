# Q32：OpenAI 分组快速检测和独立答题巡检

日期：2026-12-24。原因：管理员需要识别 OAuth 账号的模型访问、路由或回答异常，并在确认后按策略处理。与 Q31 一起验收。无数据库迁移。

## 判断依据

参考 [King 快检](https://github.com/HaitoWang/sub2api-king/blob/745930a88e7cbc59021d74ff0e3a5df9b03a0f32/backend/internal/service/group_degrade_check_service.go) 与 [Ranxi 严格巡检](https://github.com/ranxi2001/sub2api/blob/a5da6c62bb2d76f7f0492881d84d66e8faf488fd/backend/internal/service/strict_quality_patrol.go)。King 发送内容 1 和 instructions=OK，检查参数校验和模型名，不给回答打分。Ranxi 严格巡检默认每轮 8 次、至少答对 7 次、连续 2 轮不合格后移出目标分组，另有可选推理 Token 阈值。Quya 借鉴其连续失败确认，保留用户要求的 King 标记或暂停方式。

- 后台分组管理 → OpenAI 分组 → 快速降智检测。默认关闭，启用后默认快检、仅标记、手动、连续 2 轮。间隔 0 表示仅手动，1–1440 分钟自动检测。连续失败阈值 1–10 轮。
- 快检：以原账号和代理发起 gpt-6.2-astra、minimal、store=false 的 HTTP 探测。校验错误列出 low/medium/high 且不含 none 属于预期；包含 none、明确模型无权访问、接受异常档位或切换实际模型（排除日期快照）属可疑。仅适用的网络或服务端错误允许按原 ctx_pool 配置复检。401/403/429、无法判读或不完整结果不据此暂停。参数特征可能随上游演进，不能证明实际底层模型身份。
- 独立答题：不跑快检。gpt-6.2-astra、low，每个账号每轮最多两道随机多步计数题，本地验算。答对即过；连续两道明确答错算本轮失败。只接受完整成功事件、有效用量和唯一规范整数；缺失、异常或截断均为不确定。快检也可打开疑似异常时答题复核，按答题结果决定是否累计失败。探测可能产生上游用量，不记入客户用量。
- 分组内按账号连续累计；正常、不确定、手动恢复或更改策略会打断旧连败。正常清标但不自动恢复；不确定保留已有标记。仅明确达到阈值时标记，开启自动暂停将停止整个账号调度，影响其所有分组。手动可选包含暂停账号，跳过冷却、限流、影子、PAT、Agent 和非 OpenAI OAuth 账号。
- 共享 settings 保存策略、运行租约、最近结果及去重拦截统计，按北京时间统计今日，最多展示 50 个异常账号。跨节点按版本及任务标识原子认领。账号 extra.fast_degrade_check 标记、可调度状态、历史和调度事件在同一事务更新；写入前复核分组成员、账号、恢复版本和策略。不保留原始答题内容、令牌或上游错误正文。

## 代码与验收入口

服务：backend/internal/service/group_degrade_{check,probe,answer}.go 及对应测试。存储：backend/internal/repository/group_degrade_{check,settings}.go、account_repo.go 和 group_degrade_check_test.go。入口：backend/internal/handler/admin/group_degrade_check.go、server/routes/admin.go、wire 与应用生命周期。管理端：frontend/src/views/admin/GroupsView.vue、components/admin/group/GroupDegradeCheckModal.vue、components/account/AccountStatusIndicator.vue 和 api/admin/groups.ts。

管理员接口：GET、PUT /api/v1/admin/groups/:id/degrade-check；POST 同路径 /run 异步启动。校验策略修订号，禁止过期表单覆盖。用合成 HTTP/WS、独立 PostgreSQL 和前端测试覆盖档位、异常边界、独立答题、连续失败、跨节点互斥、原子暂停和手动恢复。
