# 2026-12-24：OpenAI API Key Zstd 并发与统计

- 台账编号：Q31。
- 状态：0.4.47-quya.1 通过测试服验收，三台正式服已升级。
- 基础版本：Quya 0.4.46-quya.1（e116187bc），官方 v0.2.32（998890b2d）。
- 原因：此前每个进程固定 4 个压缩名额，没有空闲名额时静默按原文发送，后台无法判断实际覆盖率。
- 默认值：每个网关进程 16 个并发；后台范围为 1–32。
- 数据库：复用现有 settings 键 openai_api_key_zstd_concurrency；没有 schema 或 SQL 迁移。统计使用共享 Redis 分钟快照。

## 最终行为

在「网关设置 → OpenAI API Key 请求压缩（Zstd）」中显示 Zstd 并发配置和最近 60 分钟、全部网关实例的统计。后台可查看请求总数、首次压缩次数及比例、并发满跳过、超 64 MiB 跳过、其他跳过、上游明确拒绝后的原文回退、压缩前后请求体字节和节省比例、平均压缩耗时。可以手动刷新。

计数只针对明确启用了 openai_api_key_zstd 的 OpenAI API Key 账号，最终上游路径为 Responses 或 Chat Completions、POST JSON、没有已有内容编码和签名。每个适用请求进入分母一次。成功压缩是指本机成功生成 Zstd 请求体准备首发，后续被上游拒绝也仍保留该次数；按既有规则明确拒绝后改发原文时只增加单独的回退计数，不再扩大分母。达到并发上限、超过 64 MiB 或其他条件不符均分开计数。请求体字节和耗时反映本地压缩结果，不保证对应上游已完整收到；原文回退的字节不加入 Zstd 节省率。

每进程用非阻塞原子并发门控。降低设置时，已在执行的压缩会正常结束，后续请求使用新上限。请求路径不等待数据库或 Redis。配置保存在 settings；当前节点保存后立即使用，其他节点经过约 5 秒的缓存周期更新。统计以账号和 UTC 分钟保存在 Redis 约 65 分钟，通过写入完整累计快照实现重试幂等；所有节点共用 Redis 时后台聚合显示集群总数。不会存储请求正文、密钥、用户名或 IP。

## 代码及回归

运行配置与缓存：backend/internal/service/setting_api_key_zstd.go、setting_update.go、setting_parse.go、settings_view.go、backend/internal/handler/dto/settings.go、backend/internal/handler/admin/setting_handler_update.go。

压缩和计数：backend/internal/service/openai_codex_request_compression.go、openai_api_key_zstd_fallback.go、openai_http_ws_replay.go、openai_plugin_transport.go、openai_zstd_stats.go、setting_service.go、wire.go。

Redis 与后台路由：backend/internal/repository/zstd_stats.go、wire.go、backend/internal/handler/admin/setting_zstd_stats.go、backend/internal/server/routes/admin.go。

设置页：frontend/src/components/admin/settings/OpenAIKeyZstdSettings.vue、frontend/src/views/admin/SettingsView.vue、frontend/src/api/admin/settings.ts 和管理设置中英文本。

管理员查询：GET /api/v1/admin/settings/openai-api-key-zstd-stats，当前分钟及之前 59 分钟。接口读取最近一次已发布快照，每 5 秒异步上报；回退按实际触发时间归属。上报失败按分钟保留在内存至窗口结束，恢复时重复发布同一进程的累计快照，读取失败返回 503。正常退出在关闭 Redis 前刷新；非正常退出可能损失尚未同步的统计。仅供运行观察，不参与计费、调度或重试判定。

## 检查重点

- 初次保存默认 16，设为 1 和 32 生效，0、非整数与超范围拒绝。
- 部分设置请求遗漏并发字段时不重置用户保存值。
- 并发满时请求不等待，原文仍走原 HTTP 发送路径。
- 大于 64 MiB 单独计数；小请求、已有编码或签名不会误当成成功压缩。
- 账号测试、普通 HTTP 和 WS→HTTP 回放使用同一上限。
- 400/415 中符合既有明确拒绝判定时，同账号原文最多回退一次；回退不重复计请求数，并在分母外单独显示。
- Redis 多节点快照按进程字段覆盖，不重复累加；管理员读接口只返回汇总数字并标为不可缓存。
- OAuth 压缩没有被本次 API Key 并发设置改变。API Key 账号压缩开关仍默认关闭且互相独立。
- 合计平均耗时按所有压缩请求的耗时之和除以压缩次数，不能直接平均各账号均值。


## 本地验收

前端 ESLint、类型检查、407 个测试文件共 3,569 项用例、中英文键完整性、vue-tsc -b 和 Vite 构建通过。Windows 本地使用 pnpm --ignore-workspace 单独执行各构建步骤。

应用提交 [8ea385f0a](https://github.com/jxb412/quya-sub2api/commit/8ea385f0aefca7aeee5cc583f5fd39a9b0077c9f)。Go 1.27.5 用 go test -tags=unit -p 2 ./... -timeout=600s 完成全量回归，63 个包通过。更新后台设置的两处 API 契约预期。专项覆盖并发占满、调整时的在途请求、空请求体、长度不匹配、本地读取失败、超大请求、回退、跨进程分钟快照更新、Redis 超时后恢复、过期清理与加权平均。

首次远端检查发现既有依赖版本及 Go 静态检查问题。前端仅更新 axios 1.21.0 与 es-toolkit 1.53.1，按原有规则验证依赖审计，通过冻结锁文件安装、3,569 项测试、类型检查和构建。Go 统一统计错误文案，显式忽略 strings.Builder.WriteString 恒为 nil 的错误返回；保留原 Chat 拼接逻辑。

## 合并镜像验收

应用提交 [8904ae8d7](https://github.com/jxb412/quya-sub2api/commit/8904ae8d72166ec4b56b350eadb1d9e7a943f33e)，包含 Q31 和 Q32。[镜像构建](https://github.com/jxb412/quya-sub2api/actions/runs/51567812198)通过，版本 0.4.47-quya.1-ctxpool.8904ae8d7216，Linux amd64 清单摘要 sha256:732e7ed8b53cb59f537acdb3debbe5a025e6320b67a22ce1666f9303563d7f6e。

[CI](https://github.com/jxb412/quya-sub2api/actions/runs/51567776739) 的 Linux 单元与集成、Go 静态检查、前端、发布工具测试通过，独立安全扫描通过。macOS 部署脚本任务因 GitHub 托管执行机容量不足未获取机器，重跑仍因执行机容量不足取消；相同部署脚本及工作流在[前一提交](https://github.com/jxb412/quya-sub2api/actions/runs/51566582671/job/159374607821)通过。

隔离测试服已升级，校验版本、页面资源、健康状态与原有数据库、Redis。一次性容器使用合成数据验收，已清理。三台正式服均已按相同摘要预拉并复查，健康、配置和回滚条件正常，预拉时仍运行 0.4.46。

使用独立测试账号确认默认 16，改为 3、1 均生效；0、33、非整数拒绝，旧版保存保留现值。重复文本合成样本 5/5 压缩，原始 18,386 B、压缩后 554 B、压缩体积减少 96.99%，平均 1.45 ms。明确拒绝 2 次后原文回退 2 次，分母仍为 5；另 5 笔未开压缩的请求未计入。上限改为 1 后，6 笔并发有 4 笔压缩、2 笔忙跳过，实收字节及计数相符。合成样本不代表生产节省率或实际首字变化。

## 正式升级

按用户指令逐台切换到上述已验收镜像。三台应用及两个公网入口均通过健康和版本复查。容器重启计数为 0；WS、运行配置、依赖容器和数据库迁移记录不变，已保留原镜像和回滚配置。切换期间各节点本地健康探针分别约 12.3、12.4、14.6 秒不可用，不能据此推断公网中断时间。正式库只读核实：启用分组检测的策略数为 0，Zstd 并发未覆盖默认值，每进程 16。
