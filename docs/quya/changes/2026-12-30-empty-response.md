# Q30 / Q11 0.4.66-quya.1：空完成与用户白名单

日期：2026-12-30。基线 e39f7b5ed。应用提交及部署范围见 [历史](../HISTORY.md)。

## GPT Responses

旧版可将带 usage、没有任何可用输出的完成事件当成成功。保护作用于 GPT Responses，普通和透传、HTTP 与 WS 上游、SSE 转同步和客户端 WS 按轮判断。以整条可交付响应为准，不以 token 数量为准。短文本、拒答、工具调用、搜索结果、图片和音频仍是有效产物；只有元数据、推理、空完成或单独结束标记不算正文。已明确失败、incomplete、后台收据、压缩和预热按各自协议处理。不能据此反推没有原始帧的历史请求。

网关设置的 openai_empty_response_ 前缀下，enabled、retry_enabled、free、log_enabled 缺省开启，max_retries 缺省 1，范围 0–3。0 或关闭重试只报告失败。关闭总开关沿用旧版（包括原有静默拒绝保护）。新增诊断不记录正文。未提交写 502，已开始流写 response.failed，错误码 empty_response。流错误不得越过缓冲中的事件，未提交的首输出暂存不得刷出。

只对未计量、无已交付内容、无工具执行证据且满足原有重放条件的请求尝试换号，受总切号预算限制。禁止重放已派发的 WS、续聊绑定、客户端取消等请求。保留真实用量和供应商成本；默认豁免客户费用，关闭免费后按原价结算。检测先于估算，不为失败补造用量。不回溯调整历史账单。

实现：backend/internal/service 下 openai_empty_response.go、openai_nonstream_empty_response.go、openai_ws_empty_response.go、openai_gateway_*、openai_ws_*、setting_openai_empty_response.go，backend/internal/handler 下 openai_gateway_handler.go 与 admin/setting_handler*；前端 SettingsView.vue 及对应 API、翻译。

## 风控中心

内容审计按平台会员 ID 保存 excluded_user_ids，缺省为空；可搜索、多选、移除和清空。白名单优先于指定用户，也适用于按账号延后审核及排队任务重查。跳过此模块的本地检测与命中统计，包括相应上游安全事件的本地风控处理。与上游账号排除、系统只记日志名单、独立提示词审计不同。不会解除已有封禁、改变上游拒绝、会员鉴权、限流或正常用量计费。

实现：backend/internal/service/content_moderation*.go、backend/internal/handler/admin/content_moderation_handler.go，前端 RiskControlView.vue、riskControl.ts 与中英文翻译。

## 验证与回退

复用 settings 和现有审核配置 JSON，不新增表、迁移或缓存服务。回滚旧镜像会停止识别新策略，保留升级前配置备份；旧版编辑风控配置可能丢弃新字段。回归入口：openai_empty_response*_test.go、openai_nonstream_empty_response_test.go、openai_ws_empty_response_test.go、setting_openai_empty_response_test.go、content_moderation_quya_exclusion_scope_test.go、SettingsView.spec.ts、RiskControlView.spec.ts。旧版成功测试样本若只有空终帧则补齐文本，保留原有协议和计量断言。
