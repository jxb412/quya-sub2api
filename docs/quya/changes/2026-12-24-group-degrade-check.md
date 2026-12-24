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

## 合并镜像验收

应用提交 [8904ae8d7](https://github.com/jxb412/quya-sub2api/commit/8904ae8d72166ec4b56b350eadb1d9e7a943f33e)，包含 Q31 和 Q32。[镜像构建](https://github.com/jxb412/quya-sub2api/actions/runs/51567812198)通过，版本 0.4.47-quya.1-ctxpool.8904ae8d7216，Linux amd64 清单摘要 sha256:732e7ed8b53cb59f537acdb3debbe5a025e6320b67a22ce1666f9303563d7f6e。

[CI](https://github.com/jxb412/quya-sub2api/actions/runs/51567776739) 的 Linux 单元与集成、Go 静态检查、前端、发布工具测试通过，独立安全扫描通过。macOS 部署脚本任务因 GitHub 托管执行机容量不足未获取机器，重跑仍因执行机容量不足取消；相同部署脚本及工作流在[前一提交](https://github.com/jxb412/quya-sub2api/actions/runs/51566582671/job/159374607821)通过。

隔离测试服已升级，校验版本、页面资源、健康状态与原有数据库、Redis。一次性容器使用合成数据验收，已清理。三台正式服均已按相同摘要预拉并复查，健康、配置和回滚条件正常，预拉时仍运行 0.4.46。

初版 [5a27a3484](https://github.com/jxb412/quya-sub2api/commit/5a27a348410e6ef44fc52f9701de9e514dcc4a09)，修订版补齐三处测试类型断言、简化推理档位识别条件。隔离 PostgreSQL 三组测试通过。浏览器用合成管理员验证两种模式和保存；测试镜像通过默认设置、取值范围、策略冲突、间隔切换、手动启动和 API Key 排除验证。判定逻辑使用模拟上游，未对真实 OAuth 账号做质量结论。

## 正式升级

按用户指令逐台切换到上述已验收镜像。三台应用及两个公网入口均通过健康和版本复查。容器重启计数为 0；WS、运行配置、依赖容器和数据库迁移记录不变，已保留原镜像和回滚配置。切换期间各节点本地健康探针分别约 12.3、12.4、14.6 秒不可用，不能据此推断公网中断时间。正式库只读核实：启用分组检测的策略数为 0，Zstd 并发未覆盖默认值，每进程 16。

## 2026-12-24：0.4.48-quya.1 巡检流解析

独立答题可能在答案增量与文本结束之间收到 `response.metadata`。旧版提前退出，即使完整终帧的答案正确也会显示“无法判断”。仅修复独立答题和快检后的答题复核，快检首帧判定不变。

`backend/internal/service/group_degrade_answer.go` 的答题读取器兼容 `response.metadata`、`codex.response.metadata`、`codex.rate_limits`、`rate_limits.updated` 和 `keepalive`。逐帧检查格式、重复键与错误后跳过，只有 `response.*` 元数据需要与主响应 ID 一致，不能用 Codex 等辅助事件的 ID 替换主响应 ID。仍核对主响应 ID、文本一致性、成功终帧与用量。未知事件、失败或缺少终帧均不算答错。未改变出题、代理、传输、计费、连续失败或自动暂停策略，无新增配置或迁移。

回归入口：同目录的 `group_degrade_answer_test.go` 和 `group_degrade_probe_test.go`，在 backend 下运行 `go test -tags=unit ./internal/service -run '^TestGroupDegrade' -count=1`。合成流覆盖真实事件顺序、不同辅助 ID、冲突文本、错误、重复键、事件类型不符、截断及快检首帧判定。

## 发布记录

提交 `fd0262eb69b05947c9b532f14bec4dd51604176f` 已通过 CI、隔离测试服和专项验收。镜像为 `0.4.48-quya.1-ctxpool.fd0262eb69b0`，摘要为 `sha256:2f762dd584ebb18b088e12912e5cf5e9e62c9fd45a2dc74472af971125aaffcf`。154 测试服和 173、107、142 正式服均完成健康、配置、回滚和数据库账本复查；无迁移。正式服切换后的分组 2 答题巡检返回 4/4 正常，未暂停账号。
