# 0.4.62：知识库日期异常复核与视频服务器范围

基于 0.4.61（应用 b287dbf01fc1）。单次知识库日期回答偶有波动；不同服务器的容器也不一定能看到宿主机的主网卡。沿用现有分组策略、账号标记与网关 settings，无表结构或迁移变化。

## Q32

- 分组巡检和手动检测恢复分别保存 `knowledge_date_retries`。默认省略或 0；仅选择知识库日期时可额外复核 1–3 次。自动复检沿用普通策略，单号恢复沿用来源组恢复配置。独立答题的 max 复核和连续确认轮数互不影响。
- 完整回答含 2024 或 2025 才继续，任一次正常即通过。全部命中才算该项一次失败；账号原因记录次数与各次匹配年份，不存原文。超时、限流、缺少终帧等视作无法判断。组合巡检中其他项明确失败仍生效，恢复须全部通过。
- 同账号同代理、模型与档位，独立请求不带上次回答；资格和代理只准备一次，单次文本检测仍限 12 秒。仅异常时多消耗上游用量；保留单号串行、组内最多四个账号并行和原租约。
- 实现及测试：`backend/internal/{handler/admin,service,repository}/group_degrade*`、`frontend/src/api/admin/groups.ts`、`frontend/src/components/admin/group/`。复验首次正常、复核改判、全命中、无结论、配置隔离、停用和历史连败。

## Q28

- 每个应用容器设置不同的 `QUYA_NODE_ID`（如 edge-a），各节点配置同一份 `QUYA_NODE_IDS=edge-a,edge-b` 供后台选择。最多 64 个编号，每个 1–64 字符，由小写字母、数字及点、下划线、短横线组成，首位为字母或数字。列表不是在线状态，不从客户端头部或网卡地址推断身份。见 `deploy/.env.example` 与 Compose 模板。
- 网关设置 → 视频识别：`video_read_policy.allowed_node_ids` 空数组不限，旧客户端不传保留已保存值；最后一项不能直接取消，点“不限服务器”清空。选择后未配置或不匹配的节点拒绝视频请求，白名单、账号、渠道和 429 兜底都不能绕过；删除旧文件仍校验所有权。普通请求、限额、收费和视频重放边界不变。
- 只控制本机是否接收，不做请求转发。暂存文件位于接收上传的进程，入口需把同一视频的上传和分析固定到同一实例。正常读库时其他节点设置缓存最多约 5 秒。
- 实现及测试：`backend/internal/service/{setting_video_read_policy,codex_video_read_bridge,openai_video_api_fallback}.go`、`handler/admin/setting*`、`handler/{openai_video_files,openai_gateway_handler,gateway_handler_responses}.go`、`pkg/openaivideo/turn.go`、`server/routes/gateway_video_read_test.go` 和 `frontend/src/components/admin/settings/VideoReadPolicyEditor.vue`、`views/admin/SettingsView.vue` 及测试。覆盖白名单、非本机、HTTP 上传及分析、WS 首轮及后续视频引用和普通文本。

旧节点不能执行这两条新增规则，全部应用升级并确认编号后再开启；回退旧版前关闭日期复核并在入口处维持视频访问范围。

## 交付与验收

[应用 b1ab0f3c5f19](https://github.com/jxb412/quya-sub2api/commit/b1ab0f3c5f1925757ac2a20f129e42f54d612052) 已推送。[CI](https://github.com/jxb412/quya-sub2api/actions/runs/52432411752) 的 Linux 单元与集成、macOS 脚本、前端、Go 静态检查、发布工具及[安全扫描](https://github.com/jxb412/quya-sub2api/actions/runs/52432411663)均通过。本地 3,661 个前端测试、类型、ESLint、构建、浏览器合成数据回读、日期及视频专项和 21 项隔离 PostgreSQL 巡检测试通过。更新管理设置响应契约测试，并在含 Git Bash 的环境复跑备份测试通过。

[镜像](https://github.com/jxb412/quya-sub2api/actions/runs/52432415833)：`0.4.62-quya.1-ctxpool.b1ab0f3c5f19`，`sha256:950e74f8a072bf9edc388aeed87aefb1940dba2f1d53286e1a8397d1e8af3e26`。测试服已升级、健康、重启次数 0。隔离验证日期复核 1–3 次、清空、旧版本冲突、无效组合，视频限制优先于白名单、允许节点进入文件检查、旧客户端保留名单，未向真实上游发送视频。测试资源已清理，原设置摘要与迁移记录一致。

三台正式服已从 0.4.61 逐台升级到上述镜像。仅替换应用容器并设置本机编号和统一的候选列表，配置备份与回滚镜像已核验。切换期间三台本机探针依次观测到约 10.8、11.2、16.7 秒不可用，不代表全站中断。最终三台均健康，重启次数均为 0，两个公网入口健康且版本一致。

后台资源一致，已核对分组巡检、恢复弹窗的日期复核及视频节点范围控件。主备迁移记录、WS 配置、巡检、手动恢复及视频设置均未改变。本次未开启日期复核，也未限定视频节点。
