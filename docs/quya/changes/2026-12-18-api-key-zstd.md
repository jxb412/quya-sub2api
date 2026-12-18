# 2026-12-18 Q29 OpenAI API Key 请求压缩

在账号管理中创建、编辑 OpenAI API Key 账号或批量编辑同类账号，选择“压缩 API Key 请求（Zstd）”。导入时通过 `extra.openai_api_key_zstd` 布尔值开启。缺省关闭，随调度快照保存，无数据库迁移。旧节点忽略该字段。

仅压缩上游 HTTP POST Responses 和 Chat Completions 的最终 JSON 请求体。已有编码或压缩后没有变小则保留原文。独立于 OAuth 压缩、同步转流式、WS 帧和 compact。上游拒绝编码时不额外重发，可关闭开关回退。

本地覆盖请求解压还原、调度快照、创建、编辑与批量保存。两条渠道仅实测 Responses 支持 Zstd，启用前还需按实际使用的接口确认兼容性。

复核修订。后台账号测试与实际转发使用同一压缩判断，短探测可能仍发原文。每个进程最多同时执行 4 次 API Key 压缩。请求超过 64 MiB、长度未知或不符、带签名或压缩繁忙时跳过。覆盖大小写混用的编码头和长度头，避免二次编码。关联文件见 [传输](../../../backend/internal/service/openai_codex_request_compression.go)、[探测](../../../backend/internal/service/openai_plugin_transport.go)、[测试](../../../backend/internal/service/account_test_service_openai_test.go)。
