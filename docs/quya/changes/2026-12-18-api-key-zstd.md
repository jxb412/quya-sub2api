# 2026-12-18 Q29 OpenAI API Key 请求压缩

在账号管理中创建、编辑 OpenAI API Key 账号或批量编辑同类账号，选择“压缩 API Key 请求（Zstd）”。导入时通过 `extra.openai_api_key_zstd` 布尔值开启。缺省关闭，随调度快照保存，无数据库迁移。旧节点忽略该字段。

仅压缩上游 HTTP POST Responses 和 Chat Completions 的最终 JSON 请求体。已有编码或压缩后没有变小则保留原文。独立于 OAuth 压缩、同步转流式、WS 帧和 compact。上游拒绝编码时不额外重发，可关闭开关回退。

本地覆盖请求解压还原、调度快照、创建、编辑与批量保存。两条渠道仅实测 Responses 支持 Zstd，启用前还需按实际使用的接口确认兼容性。
