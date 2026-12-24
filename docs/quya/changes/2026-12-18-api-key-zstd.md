# 2026-12-18 Q29 OpenAI API Key 请求压缩

在账号管理中创建、编辑 OpenAI API Key 账号或批量编辑同类账号，选择“压缩 API Key 请求（Zstd）”。导入时通过 `extra.openai_api_key_zstd` 布尔值开启。缺省关闭，随调度快照保存，无数据库迁移。旧节点忽略该字段。

仅压缩上游 HTTP POST Responses 和 Chat Completions 的最终 JSON 请求体。已有编码或压缩后没有变小则保留原文。独立于 OAuth 压缩、同步转流式、WS 帧和 compact。0.4.42 版本遇到上游拒绝编码时不额外重发。

本地覆盖请求解压还原、调度快照、创建、编辑与批量保存。两条渠道仅实测 Responses 支持 Zstd，启用前还需按实际使用的接口确认兼容性。

复核修订。后台账号测试与实际转发使用同一压缩判断，短探测可能仍发原文。初版每个进程最多同时执行 4 次 API Key 压缩；现行可调并发及运行统计见 [Q31](2026-12-24-api-key-zstd-stats.md)。请求超过 64 MiB、长度未知或不符、带签名或压缩繁忙时跳过。覆盖大小写混用的编码头和长度头，避免二次编码。关联文件见 [传输](../../../backend/internal/service/openai_codex_request_compression.go)、[探测](../../../backend/internal/service/openai_plugin_transport.go)、[测试](../../../backend/internal/service/account_test_service_openai_test.go)。

## 验证与发布

[应用提交 71381a4dea2d](https://github.com/jxb412/quya-sub2api/commit/71381a4dea2d30327da5f723670081bce324e47c) 的 [CI](https://github.com/jxb412/quya-sub2api/actions/runs/50223298759)、[安全扫描](https://github.com/jxb412/quya-sub2api/actions/runs/50223298807)和[镜像构建](https://github.com/jxb412/quya-sub2api/actions/runs/50223303249)均通过。镜像版本为 `0.4.42-quya.1-ctxpool.71381a4dea2d`，摘要为 `sha256:7bb3c27db2212f562ce1d2dfc6ff818f51d3d5062a48efec6d7ccf8b85f274a1`。

测试服在独立数据库和模拟上游验证了两个账号。5 笔按原文转发，5 笔按 Zstd 转发并解压校验。合成重复文本样本由 3678 字节压缩到 112 字节。视频设置、白名单和 Luna 限频验收通过，测试资源已清理。

三台正式服逐台备份、切换和验证，两个公网入口健康和设置接口均返回 200。一个节点的本机探针在切换中记录了约 11.5 秒不可用。另一个节点的临时 BBR 设置随容器重建失效，当前为 CUBIC。未批量开启任何正式账号的 Zstd 开关。

## 0.4.43 单次请求回退

上游内部切换线路时可能仅个别请求拒绝压缩。仅对本次由 Quya 压缩的 API Key 请求，收到标准 415 或明确的编码拒绝类 400/415 后，用同一账号、代理、URL 和原始 JSON 重试一次。重试禁用底层 gzip。下次请求继续按账号开关决定。没有冷却期，无需数据库变更。关闭账号开关即可停用。

参见[传输](../../../backend/internal/service/openai_api_key_zstd_fallback.go)和[拒绝识别](../../../backend/internal/service/openai_zstd_rejection.go)。错误体最大检查 16 KiB，遇到生成内容、用量、SSE、超时、断线、429、5xx 或一般业务错误均不触发压缩回退。原有错误处理继续处理最终结果。覆盖正常转发、账号测试、WS 转 HTTP 路径。

[应用提交 466f2cac2588](https://github.com/jxb412/quya-sub2api/commit/466f2cac2588db2f4ac2d5dcae09e551bcacf576) 的 [CI](https://github.com/jxb412/quya-sub2api/actions/runs/50228378731)、安全扫描与[构建](https://github.com/jxb412/quya-sub2api/actions/runs/50228386388)通过。镜像 `0.4.43-quya.1-ctxpool.466f2cac2588`，摘要 `sha256:87d93e3490c114c47487d2a76f3bab324ed1d6776109843af3be0f003aa82e52`。

测试服用隔离模拟上游分别拒绝第 1 和第 3 笔压缩请求（415、400）。两笔均以原始 JSON 重试一次，内容逐字节相同，其余请求仍压缩。视频白名单、Luna 限频与旧设置回归通过。三台正式服已预拉取并验证镜像、配置和回滚条件，仍运行 0.4.42。
