# 2026-12-11 OpenAI OAuth 账号对话代理池

Q23 让同一上游账号下的不同设备或对话可以分配不同代理，同时保持后续交互的出口稳定。改动基于 Quya `3e6f08c081f5586842a389533418780eab3c9145`，其官方合并基线为 v0.2.28（`aa5d53fe81509314f371d53e3b3aa6495ac88b00`）。记录时位于本地分支 `feat/quya-account-proxy-pool-20261211`，未发布镜像或部署。

## 账号设置

- 仅在 OpenAI 平台、类型为 `oauth`、无父账号的创建和编辑界面提供代理池。开关默认关闭。开启后，账号的对话请求使用池内代理，后台 OAuth 刷新继续使用原单代理配置。关闭池可恢复原对话出口。
- 管理员每行填写一个带端口的代理地址。支持 `http://`、`https://`、`socks5://`、`socks5h://`，每个账号最多 128 条。两种 SOCKS5 写法沿用现有网关的远端 DNS 解析行为。
- 配置保存在既有 `accounts.credentials.quya_proxy_pool`，无 SQL 迁移。普通管理详情显示开关、范围、分配方式及已保存数量。编辑时留空保留原地址，填写新列表会整体替换；关闭时可选择同时删除地址。完整地址可能带认证信息，禁止写入普通账号 DTO 或插件账号目录。

## 分配和续聊

| 场景 | 行为 |
| --- | --- |
| 新设备或新对话 | 首次请求按当前配置随机分配或按列表顺序轮询。默认范围为设备，方式为随机。设备和对话是两个独立范围。 |
| 识别客户端 | 可发送 `X-Quya-Device-ID` 或 `X-Quya-Conversation-ID`，也支持对应的原生稳定标识。两个 Quya 头仅供网关选择代理。未识别设备或对话时，同一客户端 API Key 在该上游账号和范围内共用绑定。 |
| 重复请求或多实例并发 | Redis 原子分配使同一身份获得同一代理。每次命中将绑定有效期延长至 30 天；过期后再请求会重新分配。绑定记录使用摘要，轮询游标由实例共享。 |
| 改顺序、增删地址或切换分配方式 | 原绑定的地址仍在列表中就继续使用；移除该地址后，下一次分配从当前池中选择。改用另一绑定范围会查询对应范围的绑定。 |
| HTTP Responses 续聊 | 对网关原本就接受的 `previous_response_id` 续聊，若仅提供父响应而没有显式对话标识，则从相同账号及客户端 API Key 的缓存映射恢复绑定。映射缺失或无法验证时返回错误；沿用已有的历史准入检查。 |
| WebSocket 多轮 | 建连时固定出口，只有增量内容的后续帧沿用该绑定。显式改用另一标识需要新建连接。连接池复用时须匹配代理出口。 |
| Live 创建与重连 | 创建记录保存绑定范围、身份摘要与出口摘要。观察者及重连请求根据记录恢复绑定并验证出口；无法验证原出口时返回错误。 |

代理池已启用但配置、绑定缓存或出口不可用时，对话应报告错误，避免通过原单代理或直连发出请求。影响范围是对话代理选择，合并时还需复验 Q06、Q07 的续聊和防重放，以及 Q09、Q22 的客户端标识和插件传输。

## 代码和本地验证

- 管理配置和脱敏涉及[账号配置](../../../backend/internal/service/quya_proxy_pool_config.go)、[账号凭据](../../../backend/internal/service/account_credentials_redact.go)、[管理 DTO](../../../backend/internal/handler/dto/credentials_redact.go)、[前端表单](../../../frontend/src/components/account/AccountProxyPoolField.vue)。
- 分配和传输涉及[身份提取](../../../backend/internal/service/quya_proxy_pool_binding.go)、[Redis 绑定](../../../backend/internal/repository/quya_proxy_pool_binding.go)、[对话请求绑定](../../../backend/internal/service/quya_conversation_proxy.go)、[HTTP 与 WS 分流](../../../backend/internal/service/openai_http_ws_policy.go)、[WS 入口](../../../backend/internal/service/openai_ws_forwarder_ingress.go)、[Live 重连](../../../backend/internal/service/openai_live.go)。
- 本地 Redis 三客户端回归覆盖并发首次分配、跨实例复用、顺序轮询、列表修改及过期续期。本地回环代理测试覆盖四种协议及连接缓存隔离，另有 IPv6 地址用例。见[绑定分配回归](../../../backend/internal/repository/quya_proxy_pool_binding_test.go)及[代理传输回归](../../../backend/internal/repository/http_upstream_test.go)。
- 前端在本地运行 `vue-tsc --noEmit`、创建／编辑弹窗与中英文词条回归（共 182 项），并以 `vite build` 生成生产静态文件。覆盖启用范围、四种地址写法、拒绝无效协议、已有池留空保留、更换列表及关闭保留原代理。

本次验收使用本地测试数据和代理，生产账号、客户线路及真实上游尚未经本次变更验证。

## 2026-12-12 修复旧账号关闭代理池后的保存

基于 `8f5dd033c0e5`。旧数据或旧客户端可能在公开字段 `extra` 留下一个关闭且没有地址的占位。保存原先会拒绝这个字段，连只修改账号名称也会失败。现在，普通账号保存会剔除占位，只提交占位等同于未修改其他设置。已有的单代理和凭据中的有效池继续生效。备份导出也会过滤错误位置的字段，防止它再次进入导入数据。

本地已验证管理端和账号服务的创建、编辑、原有代理保留、错误位置带地址拒写，以及账号备份两种导出选项。前端创建与编辑弹窗共 180 项测试通过。本修复无 SQL 迁移。
