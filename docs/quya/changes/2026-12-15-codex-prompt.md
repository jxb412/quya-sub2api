# 2026-12-15  Codex 内置提示词

Q08，基线 `2d87b8187`，候选版本 `0.4.38-quya.1`。

部分默认模板会让 Codex 自称 GPT-5。将 `backend/internal/pkg/openai/instructions.txt`、`instructions_gpt5_{1,2,5,6}.txt` 和 `deploy/codex-instructions.md.tmpl` 的自述改成 GPT-6。沿用这些模板的旧型号也会看到新称呼。模型 ID、实际选模、定价及客户自带指令保持原样。

`backend/internal/service/openai_codex_models_service.go` 对 Astra 清单继续识别旧版完整默认模板，含自定义后缀的内容仍按用户指令保留。无数据库变更和新增配置。

回归入口为 `backend/internal/pkg/openai/instructions_test.go`、`backend/internal/service/openai_codex_transform{,_additions}_test.go`、`openai_gpt63_test.go`，同时核对非 GPT 身份剥离、零新增提示词和稳定缓存前缀。
