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

## 发布验证

- 已推送应用 `d994b2ef65b2` 和仅含 WS 客户端成功测试样本的 `454f3ccfedc2`。运行代码与应用提交一致。[镜像构建](https://github.com/jxb412/quya-sub2api/actions/runs/52754951722) 成功，linux/amd64 `0.4.66-quya.1-ctxpool.d994b2ef65b2`，镜像摘要 `sha256:9f662a40a75f85ad8a29f19c2dec208589a67e43ff581244f7867f9a76f34798`。
- 本机 Go unit 标签 service、handler、handler/admin、server 四包通过；管理端和语言键 82 项、vue-tsc、Vite 构建通过。覆盖 4-token 短答和空回复、拒答、工具、搜索、图片、长推理、心跳、重放限制、计费开关及 WS 多轮。
- 测试服升级、静态界面和健康检查通过。以同一镜像在隔离网络、临时数据库和 Redis 中执行 6 次合成上游请求：带实际用量的空回复报 502 且上游只调用一次，免费与收费模式的余额和成本均符合预期；白名单内／普通／移出后审核调用为 0／1／1。风控总开关须启用，跨进程配置更新受原有异步快照刷新影响。临时容器和网络已清理，测试服复验通过。未回放客户数据。
- 三台正式服健康、配置、数据库迁移账本和回滚镜像复核通过，已预拉并核对同一摘要。预拉时仍运行 0.4.65。

## 正式部署

三台正式服已逐台从 0.4.65 切换到上述 0.4.66 镜像，版本和健康检查通过，重启计数均为 0。两个公网入口均返回新版本且健康。单节点本地探测不可用约 16.5–33.9 秒，不代表全站中断时长。

逐台核验配置备份和回滚镜像。仅替换应用镜像，节点标识、WS、关联容器、风控与空完成配置、视频策略、巡检和余额提醒配置均保持原值。主备迁移记录各 324 条不变。功能场景在隔离环境验收，正式验收未发起计费请求。
