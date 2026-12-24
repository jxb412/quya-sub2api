# Q30 · 2026-12-24 GPT 对话用量补全

Quya `0.4.46-quya.1`，基于本地合并分支 `047ea70ff`（官方 v0.2.32）。

部分兼容上游返回了可用的回答，最终事件却没有用量。客户无法从响应取得计数，网关也可能记成零。按本轮的实际 GPT 上游模型应用，无账号开关，不要求修改客户端，不新增数据库结构、不补扣历史请求。

## 行为

- 上游给出的数字（包括明确的 0）优先。终态没有用量但先前有数字时复用实报，Chat 等到 `[DONE]` 或正常结束后才判定是否缺失。缺字段、null 和空对象均不代表明确的零。
- GPT 对话正常完成，有可见文本或可计数的工具调用，又没有上游数字时，复用本地分词器估算本轮可见的输入、指令、工具定义、回答、可见推理摘要和函数调用。估算副本排除结构化内联媒体。不会还原上游隐藏上下文、缓存命中、不可见推理或图片 Token。仅有引用 ID 的历史无法完整估算。
- Responses 在 JSON 的 `usage` 或完成帧的 `response.usage` 返回 input_tokens、output_tokens、total_tokens；Chat 用 prompt_tokens、completion_tokens、total_tokens，流式在结束标志前补一条 choices 为空的用量块。Messages 沿用其原生协议。后台日志使用 `usage_source=local_estimate`，不向客户添加自定义字段。
- 估算只更新原计量结果，不额外调用上游或单独扣款。按既有模型价格、订阅/余额及用户或分组倍率结算一次。客户端计数不乘倍率。
- 失败、取消、进行中、空白、仅有隐藏推理、未完成等不启用本次新增估算。已存在的 Q04/Q05 恢复规则独立保留。流式辅助收集有空间上限，超限后不使用残缺的增量推算；可直接使用完整终态。对非 GPT 及独立生图接口不增加该逻辑。

## 代码及回归

路径均相对 `backend/internal/service/`：

- 共用判定与计数：`openai_quya_usage_fallback.go`、`openai_quya_usage_input.go`，复用 `openai_nonstream_usage_estimate.go`。普通/透传：`openai_gateway_response_handling.go`、`openai_gateway_passthrough.go`。
- Chat 与 Messages：`openai_quya_chat_usage.go`、`openai_gateway_chat_completions*.go`、`openai_gateway_messages.go`、`openai_sync_upstream_chat.go`。
- WS 逐轮隔离：`openai_ws_forwarder_{ingress,logutil,v2}.go`、`openai_ws_http_bridge.go`、`openai_ws_v2_passthrough_adapter.go`。
- 合成回归：`openai_quya_{usage_fallback,usage_input,chat_usage,ws_usage_fallback}_test.go`、`openai_nonstream_recovered_billing_test.go`。覆盖缺失、实报零、渐进用量、工具、媒体、失败和中断、多轮隔离、单笔扣费。构建门禁：`.github/workflows/ctx-pool-test-image.yml`。

## 发布记录

应用提交、验证结果和发布范围见后续记录。
