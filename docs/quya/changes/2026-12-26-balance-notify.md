# Q33 个人余额提醒

2026-12-26 · 目标版本 `0.4.51-quya.1` · 本地候选，待验证和发布。基于 Quya `7fadbe15ea6f18d159a82fdf87d66db2e2781d9c`，官方基线为 [v0.2.32](2026-12-22-upstream-v0.2.32.md)。

## 用户设置

系统开启 `balance_low_notify_enabled` 后，用户可在「个人资料 → 余额不足提醒」查看当前余额、设置提醒金额并选择收件邮箱。页面显示系统 SMTP 发件地址，提示将该地址加入邮箱白名单。没有可用发件地址时不能新开提醒。

- 金额为 0.01–999999999999.99，最多两位小数。未设个人金额时显示系统默认值。展开表单不订阅，保存时须有至少一个有效收件地址。
- 主邮箱须由用户明确选择，并与当前已验证的邮箱身份匹配。原有额外邮箱继续独立管理，只发送给已验证且未停用的地址。两类收件地址合并后忽略首尾空格和大小写去重。
- 关闭个人提醒后停止发信，保留金额。系统总开关优先，用户设置不能绕过。个人页标出已通过邮件退订的地址，不能直接在此取消退订。更换账号邮箱后须重新选择主邮箱，保留独立验证过的额外邮箱；修改地址列表在用户行锁内更新，不得因首次验证或重新添加地址而自动开启。

## 何时提醒

仅在网关实际扣减用户余额，且满足 `扣前余额 >= 阈值`、`扣后余额 < 阈值` 时发送。以阈值 10 为例：

| 余额变化 | 结果 |
| --- | --- |
| 12 → 10 | 刚好等于阈值，不发 |
| 10 → 9 | 跌破阈值，发送提醒 |
| 9 → 8 | 已低于阈值，不重复提醒 |
| 充值至 12，随后扣至 9 | 充值不发；再次跌破时可再发 |

保存时余额已偏低不会补发。只扣订阅额度、零费用请求不触发。沿用原余额不足邮件模板和扣款去重规则，同一扣款重放不重复提醒。不能改成按每次低余额请求发送，也不能把同一天内两次独立跌破合并成一次。

## 维护与兼容

- [个人资料页](../../../frontend/src/views/user/ProfileView.vue)、[提醒卡片](../../../frontend/src/components/user/profile/ProfileBalanceNotifyCard.vue)及[用户接口](../../../frontend/src/api/user.ts)：从 `GET /api/v1/user/profile` 读取设置和发件地址；通过 `PUT /api/v1/user` 保存个人开关、金额及 `balance_notify_primary` 选择。额外邮箱沿用原验证、停用和移除流程。
- [用户处理器](../../../backend/internal/handler/user_handler.go)、[收件规则](../../../backend/internal/service/balance_notify_profile.go)和[用户存储](../../../backend/internal/repository/user_repo.go)：旧字段 `balance_notify_enabled` 默认值为 `true`，不能据此给全部用户的主邮箱发信。仅在用户主动选择主邮箱时，将现有 `balance_notify_threshold_type` 写为 `fixed_main`；对外仍显示 `fixed`。标记不保存邮箱地址，不改写旧额外邮箱列表。复用[已有用户字段](../../../backend/ent/schema/user.go)，无需新增表、列或迁移。
- [用户服务](../../../backend/internal/service/user_service.go)与[鉴权缓存](../../../backend/internal/service/api_key_auth_cache_impl.go)：保存提醒设置或变更额外邮箱后，使该用户的 API Key 鉴权缓存失效。内部鉴权快照须保留主邮箱选择标记，不能套用外部展示值。
- [用量结算](../../../backend/internal/service/gateway_usage_billing.go)与[通知服务](../../../backend/internal/service/balance_notify_service.go)：沿用结算结果和扣款标识，通知不改变计费。发送前复核用户状态、当前开关、有效阈值和收件资格，不能只依赖请求开始时的缓存。主邮箱资格无法确认时，仍按原规则筛选额外邮箱。

- [单笔扣款](../../../backend/internal/repository/usage_billing_repo.go)和[批量扣款](../../../backend/internal/repository/usage_billing_batch_repo.go)在原有 SQL 的 RETURNING 里返回提醒候选状态及固定阈值。[异步通知](../../../backend/internal/service/billing_notification_worker.go)据此决定是否入队，避免长请求期间变更设置后错过首次跌破。不额外查询每笔扣费的用户资料，不解析 JSON 参与扣款，不改费用、扣款条件或事务。
- 回退旧版本时主邮箱不再收信，旧版仍能识别固定金额、已验证的额外地址与原开关。历史未主动订阅的账号没有主邮箱标记。部署时先确认 SMTP 和系统开关，系统阈值可保留为 0。

## 待验证

用合成用户和隔离邮件环境核对金额边界、收件人去重、旧账号兼容、缓存刷新、关闭后不发、扣款重放和充值后再次跌破。回归入口：[个人资料](../../../frontend/src/views/user/__tests__/ProfileView.spec.ts)、[提醒卡片](../../../frontend/src/components/user/profile/__tests__/ProfileBalanceNotifyCard.spec.ts)、[余额变化](../../../backend/internal/service/balance_notify_transition_test.go)、[通知去重](../../../backend/internal/service/balance_notify_dedup_test.go)。实际测试、提交和发布结果待补。
