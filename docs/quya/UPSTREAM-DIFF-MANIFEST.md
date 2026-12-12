# 相对官方的完整净差异路径

生成日期为 2026-12-12。源码合并点为 `aa664a0d06e06389c4af511ecb7a81c7fdf678e9`，官方 v0.2.29 为 `b0d97176144fddc6e860a011bb43e10397650165`。本次清单文档后续提交不计入该快照。

共 556 个路径，A 210、M 346。其中 8 个路径忽略行尾空白后没有有效行差异。文件级差异不代表功能归属，合并策略见[功能台账](REGISTER.md)。

## 路径数量

| 分区 | 数量 |
| --- | ---: |
| 后端实现、测试与生成文件 | 396 |
| 前端实现与测试 | 58 |
| 独立插件与侧车 | 41 |
| 部署与发行 | 21 |
| 文档 | 38 |
| 仓库根文件及其他 | 2 |

## 重生成方式

```sh
git -c core.quotepath=false diff --no-renames --name-status b0d97176144fddc6e860a011bb43e10397650165 aa664a0d06e06389c4af511ecb7a81c7fdf678e9
git -c core.quotepath=false diff --no-renames --numstat --ignore-space-at-eol b0d97176144fddc6e860a011bb43e10397650165 aa664a0d06e06389c4af511ecb7a81c7fdf678e9
```

A 表示新增，M 表示修改，D 表示删除。

## 后端实现、测试与生成文件

| 状态 | 路径 | 说明 |
| --- | --- | --- |
| M | [backend/cmd/server/VERSION](../../backend/cmd/server/VERSION) |  |
| M | [backend/cmd/server/main.go](../../backend/cmd/server/main.go) |  |
| M | [backend/cmd/server/wire_gen.go](../../backend/cmd/server/wire_gen.go) |  |
| M | [backend/ent/group.go](../../backend/ent/group.go) |  |
| M | [backend/ent/group/group.go](../../backend/ent/group/group.go) |  |
| M | [backend/ent/group/where.go](../../backend/ent/group/where.go) |  |
| M | [backend/ent/group_create.go](../../backend/ent/group_create.go) |  |
| M | [backend/ent/group_update.go](../../backend/ent/group_update.go) |  |
| M | [backend/ent/migrate/schema.go](../../backend/ent/migrate/schema.go) |  |
| M | [backend/ent/mutation.go](../../backend/ent/mutation.go) |  |
| M | [backend/ent/runtime/runtime.go](../../backend/ent/runtime/runtime.go) |  |
| M | [backend/ent/schema/group.go](../../backend/ent/schema/group.go) |  |
| M | [backend/go.sum](../../backend/go.sum) |  |
| M | [backend/internal/config/config.go](../../backend/internal/config/config.go) |  |
| M | [backend/internal/domain/constants.go](../../backend/internal/domain/constants.go) |  |
| M | [backend/internal/domain/constants_test.go](../../backend/internal/domain/constants_test.go) |  |
| M | [backend/internal/handler/admin/account_data.go](../../backend/internal/handler/admin/account_data.go) |  |
| M | [backend/internal/handler/admin/account_data_handler_test.go](../../backend/internal/handler/admin/account_data_handler_test.go) |  |
| M | [backend/internal/handler/admin/account_handler.go](../../backend/internal/handler/admin/account_handler.go) |  |
| M | [backend/internal/handler/admin/content_moderation_accounts_handler_test.go](../../backend/internal/handler/admin/content_moderation_accounts_handler_test.go) |  |
| M | [backend/internal/handler/admin/content_moderation_handler.go](../../backend/internal/handler/admin/content_moderation_handler.go) |  |
| M | [backend/internal/handler/admin/group_handler.go](../../backend/internal/handler/admin/group_handler.go) |  |
| A | [backend/internal/handler/admin/group_handler_zero_prompt_injection_test.go](../../backend/internal/handler/admin/group_handler_zero_prompt_injection_test.go) |  |
| M | [backend/internal/handler/admin/redeem_handler.go](../../backend/internal/handler/admin/redeem_handler.go) |  |
| A | [backend/internal/handler/admin/setting_gateway_write_timeout_test.go](../../backend/internal/handler/admin/setting_gateway_write_timeout_test.go) |  |
| M | [backend/internal/handler/admin/setting_handler.go](../../backend/internal/handler/admin/setting_handler.go) |  |
| M | [backend/internal/handler/admin/setting_handler_audit.go](../../backend/internal/handler/admin/setting_handler_audit.go) |  |
| M | [backend/internal/handler/admin/setting_handler_update.go](../../backend/internal/handler/admin/setting_handler_update.go) |  |
| A | [backend/internal/handler/admin/setting_subscription_reset_test.go](../../backend/internal/handler/admin/setting_subscription_reset_test.go) |  |
| A | [backend/internal/handler/admin/subscription_renewal_activation.go](../../backend/internal/handler/admin/subscription_renewal_activation.go) |  |
| A | [backend/internal/handler/admin/subscription_renewal_activation_test.go](../../backend/internal/handler/admin/subscription_renewal_activation_test.go) |  |
| M | [backend/internal/handler/admin/usage_query_cache.go](../../backend/internal/handler/admin/usage_query_cache.go) |  |
| M | [backend/internal/handler/admin/usage_query_cache_test.go](../../backend/internal/handler/admin/usage_query_cache_test.go) |  |
| M | [backend/internal/handler/batch_image_handler.go](../../backend/internal/handler/batch_image_handler.go) |  |
| M | [backend/internal/handler/composite_pool_attempt_policy.go](../../backend/internal/handler/composite_pool_attempt_policy.go) |  |
| M | [backend/internal/handler/content_moderation_account_gate.go](../../backend/internal/handler/content_moderation_account_gate.go) |  |
| M | [backend/internal/handler/content_moderation_helper.go](../../backend/internal/handler/content_moderation_helper.go) |  |
| A | [backend/internal/handler/content_moderation_quya_exclusion_scope_test.go](../../backend/internal/handler/content_moderation_quya_exclusion_scope_test.go) |  |
| M | [backend/internal/handler/dto/credentials_redact.go](../../backend/internal/handler/dto/credentials_redact.go) |  |
| M | [backend/internal/handler/dto/credentials_redact_test.go](../../backend/internal/handler/dto/credentials_redact_test.go) |  |
| A | [backend/internal/handler/dto/group_mapper_zero_prompt_injection_test.go](../../backend/internal/handler/dto/group_mapper_zero_prompt_injection_test.go) |  |
| M | [backend/internal/handler/dto/mappers.go](../../backend/internal/handler/dto/mappers.go) |  |
| M | [backend/internal/handler/dto/settings.go](../../backend/internal/handler/dto/settings.go) |  |
| M | [backend/internal/handler/dto/types.go](../../backend/internal/handler/dto/types.go) |  |
| M | [backend/internal/handler/failover_loop.go](../../backend/internal/handler/failover_loop.go) |  |
| M | [backend/internal/handler/gateway_handler.go](../../backend/internal/handler/gateway_handler.go) |  |
| M | [backend/internal/handler/gateway_handler_chat_completions.go](../../backend/internal/handler/gateway_handler_chat_completions.go) |  |
| M | [backend/internal/handler/gateway_handler_responses.go](../../backend/internal/handler/gateway_handler_responses.go) |  |
| M | [backend/internal/handler/gateway_systemone.go](../../backend/internal/handler/gateway_systemone.go) |  |
| M | [backend/internal/handler/gateway_web_search.go](../../backend/internal/handler/gateway_web_search.go) |  |
| M | [backend/internal/handler/gemini_cached_contents_billing_test.go](../../backend/internal/handler/gemini_cached_contents_billing_test.go) |  |
| M | [backend/internal/handler/gemini_cached_contents_handler.go](../../backend/internal/handler/gemini_cached_contents_handler.go) |  |
| M | [backend/internal/handler/gemini_v1beta_handler.go](../../backend/internal/handler/gemini_v1beta_handler.go) |  |
| M | [backend/internal/handler/grok_audio.go](../../backend/internal/handler/grok_audio.go) |  |
| M | [backend/internal/handler/grok_media.go](../../backend/internal/handler/grok_media.go) |  |
| M | [backend/internal/handler/openai_alpha_search.go](../../backend/internal/handler/openai_alpha_search.go) |  |
| M | [backend/internal/handler/openai_chat_completions.go](../../backend/internal/handler/openai_chat_completions.go) |  |
| A | [backend/internal/handler/openai_disable_sync_test.go](../../backend/internal/handler/openai_disable_sync_test.go) |  |
| M | [backend/internal/handler/openai_embeddings.go](../../backend/internal/handler/openai_embeddings.go) |  |
| M | [backend/internal/handler/openai_gateway_count_tokens.go](../../backend/internal/handler/openai_gateway_count_tokens.go) |  |
| A | [backend/internal/handler/openai_gateway_encrypted_content_test.go](../../backend/internal/handler/openai_gateway_encrypted_content_test.go) |  |
| M | [backend/internal/handler/openai_gateway_handler.go](../../backend/internal/handler/openai_gateway_handler.go) |  |
| M | [backend/internal/handler/openai_images.go](../../backend/internal/handler/openai_images.go) |  |
| M | [backend/internal/handler/openai_live.go](../../backend/internal/handler/openai_live.go) |  |
| A | [backend/internal/handler/openai_oauth429_concurrency_test.go](../../backend/internal/handler/openai_oauth429_concurrency_test.go) |  |
| A | [backend/internal/handler/openai_oauth429_retry.go](../../backend/internal/handler/openai_oauth429_retry.go) |  |
| A | [backend/internal/handler/openai_oauth429_retry_test.go](../../backend/internal/handler/openai_oauth429_retry_test.go) |  |
| M | [backend/internal/handler/openai_page_context.go](../../backend/internal/handler/openai_page_context.go) |  |
| A | [backend/internal/handler/openai_quya_merge_metered_replay_test.go](../../backend/internal/handler/openai_quya_merge_metered_replay_test.go) |  |
| A | [backend/internal/handler/openai_standalone_context_test.go](../../backend/internal/handler/openai_standalone_context_test.go) |  |
| A | [backend/internal/handler/openai_up027_policy_merge_test.go](../../backend/internal/handler/openai_up027_policy_merge_test.go) |  |
| M | [backend/internal/handler/openai_ws_current_turn_replay_failover_test.go](../../backend/internal/handler/openai_ws_current_turn_replay_failover_test.go) |  |
| M | [backend/internal/handler/security_audit_helper.go](../../backend/internal/handler/security_audit_helper.go) |  |
| M | [backend/internal/handler/setting_handler.go](../../backend/internal/handler/setting_handler.go) |  |
| A | [backend/internal/handler/subscription_reset.go](../../backend/internal/handler/subscription_reset.go) |  |
| A | [backend/internal/handler/subscription_reset_test.go](../../backend/internal/handler/subscription_reset_test.go) |  |
| M | [backend/internal/handler/usage_handler.go](../../backend/internal/handler/usage_handler.go) |  |
| A | [backend/internal/handler/usage_handler_datetime_test.go](../../backend/internal/handler/usage_handler_datetime_test.go) |  |
| M | [backend/internal/handler/usage_handler_request_type_test.go](../../backend/internal/handler/usage_handler_request_type_test.go) |  |
| M | [backend/internal/pkg/antigravity/carbon_thinking_test.go](../../backend/internal/pkg/antigravity/carbon_thinking_test.go) |  |
| M | [backend/internal/pkg/antigravity/claude_types.go](../../backend/internal/pkg/antigravity/claude_types.go) |  |
| M | [backend/internal/pkg/antigravity/claude_types_test.go](../../backend/internal/pkg/antigravity/claude_types_test.go) |  |
| M | [backend/internal/pkg/antigravity/request_transformer.go](../../backend/internal/pkg/antigravity/request_transformer.go) |  |
| M | [backend/internal/pkg/apicompat/anthropic_to_responses.go](../../backend/internal/pkg/apicompat/anthropic_to_responses.go) |  |
| M | [backend/internal/pkg/apicompat/anthropic_tool_search.go](../../backend/internal/pkg/apicompat/anthropic_tool_search.go) |  |
| M | [backend/internal/pkg/apicompat/chatcompletions_anthropic_bridge.go](../../backend/internal/pkg/apicompat/chatcompletions_anthropic_bridge.go) |  |
| M | [backend/internal/pkg/apicompat/chatcompletions_responses_bridge.go](../../backend/internal/pkg/apicompat/chatcompletions_responses_bridge.go) |  |
| M | [backend/internal/pkg/apicompat/chatcompletions_responses_test.go](../../backend/internal/pkg/apicompat/chatcompletions_responses_test.go) |  |
| M | [backend/internal/pkg/apicompat/chatcompletions_to_responses.go](../../backend/internal/pkg/apicompat/chatcompletions_to_responses.go) |  |
| M | [backend/internal/pkg/apicompat/responses_client_tools.go](../../backend/internal/pkg/apicompat/responses_client_tools.go) |  |
| M | [backend/internal/pkg/apicompat/responses_to_anthropic_request.go](../../backend/internal/pkg/apicompat/responses_to_anthropic_request.go) |  |
| M | [backend/internal/pkg/apicompat/responses_to_chatcompletions.go](../../backend/internal/pkg/apicompat/responses_to_chatcompletions.go) |  |
| M | [backend/internal/pkg/apicompat/responses_tool_output_media.go](../../backend/internal/pkg/apicompat/responses_tool_output_media.go) |  |
| M | [backend/internal/pkg/apicompat/responses_tool_search_discoveries.go](../../backend/internal/pkg/apicompat/responses_tool_search_discoveries.go) |  |
| M | [backend/internal/pkg/apicompat/types.go](../../backend/internal/pkg/apicompat/types.go) |  |
| A | [backend/internal/pkg/apicompat/zero_prompt_injection_test.go](../../backend/internal/pkg/apicompat/zero_prompt_injection_test.go) |  |
| M | [backend/internal/pkg/ctxkey/ctxkey.go](../../backend/internal/pkg/ctxkey/ctxkey.go) |  |
| M | [backend/internal/pkg/gemini/models.go](../../backend/internal/pkg/gemini/models.go) |  |
| M | [backend/internal/pkg/gemini/models_test.go](../../backend/internal/pkg/gemini/models_test.go) |  |
| M | [backend/internal/pkg/geminicli/models.go](../../backend/internal/pkg/geminicli/models.go) |  |
| M | [backend/internal/pkg/geminicli/models_test.go](../../backend/internal/pkg/geminicli/models_test.go) |  |
| M | [backend/internal/pkg/proxyurl/parse.go](../../backend/internal/pkg/proxyurl/parse.go) |  |
| M | [backend/internal/pkg/proxyurl/parse_test.go](../../backend/internal/pkg/proxyurl/parse_test.go) |  |
| A | [backend/internal/pkg/timezone/datetime.go](../../backend/internal/pkg/timezone/datetime.go) |  |
| A | [backend/internal/pkg/timezone/datetime_test.go](../../backend/internal/pkg/timezone/datetime_test.go) |  |
| M | [backend/internal/pkg/usagestats/usage_log_types.go](../../backend/internal/pkg/usagestats/usage_log_types.go) |  |
| M | [backend/internal/repository/account_repo.go](../../backend/internal/repository/account_repo.go) |  |
| M | [backend/internal/repository/account_repo_integration_test.go](../../backend/internal/repository/account_repo_integration_test.go) |  |
| M | [backend/internal/repository/api_key_repo.go](../../backend/internal/repository/api_key_repo.go) |  |
| M | [backend/internal/repository/billing_cache.go](../../backend/internal/repository/billing_cache.go) |  |
| M | [backend/internal/repository/billing_cache_integration_test.go](../../backend/internal/repository/billing_cache_integration_test.go) |  |
| A | [backend/internal/repository/billing_cache_renewal_test.go](../../backend/internal/repository/billing_cache_renewal_test.go) |  |
| M | [backend/internal/repository/concurrency_cache.go](../../backend/internal/repository/concurrency_cache.go) |  |
| M | [backend/internal/repository/concurrency_cache_integration_test.go](../../backend/internal/repository/concurrency_cache_integration_test.go) |  |
| A | [backend/internal/repository/concurrency_cache_startup_test.go](../../backend/internal/repository/concurrency_cache_startup_test.go) |  |
| M | [backend/internal/repository/ent.go](../../backend/internal/repository/ent.go) |  |
| M | [backend/internal/repository/gateway_cache.go](../../backend/internal/repository/gateway_cache.go) |  |
| M | [backend/internal/repository/gateway_cache_live_test.go](../../backend/internal/repository/gateway_cache_live_test.go) |  |
| M | [backend/internal/repository/group_repo.go](../../backend/internal/repository/group_repo.go) |  |
| A | [backend/internal/repository/group_zero_prompt_injection_integration_test.go](../../backend/internal/repository/group_zero_prompt_injection_integration_test.go) |  |
| M | [backend/internal/repository/http_upstream.go](../../backend/internal/repository/http_upstream.go) |  |
| M | [backend/internal/repository/http_upstream_body_lifecycle_test.go](../../backend/internal/repository/http_upstream_body_lifecycle_test.go) |  |
| M | [backend/internal/repository/http_upstream_test.go](../../backend/internal/repository/http_upstream_test.go) |  |
| A | [backend/internal/repository/quya_proxy_pool_binding.go](../../backend/internal/repository/quya_proxy_pool_binding.go) |  |
| A | [backend/internal/repository/quya_proxy_pool_binding_test.go](../../backend/internal/repository/quya_proxy_pool_binding_test.go) |  |
| M | [backend/internal/repository/redeem_code_repo.go](../../backend/internal/repository/redeem_code_repo.go) |  |
| M | [backend/internal/repository/scheduler_cache.go](../../backend/internal/repository/scheduler_cache.go) |  |
| A | [backend/internal/repository/scheduler_cache_quya_policy_unit_test.go](../../backend/internal/repository/scheduler_cache_quya_policy_unit_test.go) |  |
| M | [backend/internal/repository/scheduler_cache_test.go](../../backend/internal/repository/scheduler_cache_test.go) |  |
| A | [backend/internal/repository/subscription_native_reset_postgres_test.go](../../backend/internal/repository/subscription_native_reset_postgres_test.go) |  |
| A | [backend/internal/repository/subscription_renewal_activation_postgres_test.go](../../backend/internal/repository/subscription_renewal_activation_postgres_test.go) |  |
| A | [backend/internal/repository/subscription_store_legacy_postgres_test.go](../../backend/internal/repository/subscription_store_legacy_postgres_test.go) |  |
| M | [backend/internal/repository/usage_billing_repo.go](../../backend/internal/repository/usage_billing_repo.go) |  |
| M | [backend/internal/repository/usage_log_repo.go](../../backend/internal/repository/usage_log_repo.go) |  |
| A | [backend/internal/repository/usage_log_repo_multikey_test.go](../../backend/internal/repository/usage_log_repo_multikey_test.go) |  |
| M | [backend/internal/repository/usage_log_repo_query.go](../../backend/internal/repository/usage_log_repo_query.go) |  |
| M | [backend/internal/repository/usage_log_repo_request_type_test.go](../../backend/internal/repository/usage_log_repo_request_type_test.go) |  |
| M | [backend/internal/repository/usage_log_repo_stats.go](../../backend/internal/repository/usage_log_repo_stats.go) |  |
| M | [backend/internal/repository/usage_log_repo_trend.go](../../backend/internal/repository/usage_log_repo_trend.go) |  |
| M | [backend/internal/repository/user_subscription_repo.go](../../backend/internal/repository/user_subscription_repo.go) |  |
| M | [backend/internal/securityaudit/coordinator_legacy.go](../../backend/internal/securityaudit/coordinator_legacy.go) |  |
| M | [backend/internal/securityaudit/prompt_types.go](../../backend/internal/securityaudit/prompt_types.go) |  |
| M | [backend/internal/server/api_contract_test.go](../../backend/internal/server/api_contract_test.go) |  |
| A | [backend/internal/server/gateway_write_timeout_test.go](../../backend/internal/server/gateway_write_timeout_test.go) |  |
| M | [backend/internal/server/http.go](../../backend/internal/server/http.go) |  |
| M | [backend/internal/server/http_ingress_test.go](../../backend/internal/server/http_ingress_test.go) |  |
| M | [backend/internal/server/middleware/api_key_auth_test.go](../../backend/internal/server/middleware/api_key_auth_test.go) |  |
| A | [backend/internal/server/middleware/client_identity.go](../../backend/internal/server/middleware/client_identity.go) |  |
| M | [backend/internal/server/middleware/cors.go](../../backend/internal/server/middleware/cors.go) |  |
| M | [backend/internal/server/request_body_read_timeout_test.go](../../backend/internal/server/request_body_read_timeout_test.go) |  |
| M | [backend/internal/server/router.go](../../backend/internal/server/router.go) |  |
| M | [backend/internal/server/routes/admin.go](../../backend/internal/server/routes/admin.go) |  |
| M | [backend/internal/server/routes/gateway_composite_pool_continuation_test.go](../../backend/internal/server/routes/gateway_composite_pool_continuation_test.go) |  |
| M | [backend/internal/server/routes/gateway_composite_pool_policy_test.go](../../backend/internal/server/routes/gateway_composite_pool_policy_test.go) |  |
| A | [backend/internal/server/routes/subscription_reset_guard.go](../../backend/internal/server/routes/subscription_reset_guard.go) |  |
| A | [backend/internal/server/routes/subscription_reset_guard_test.go](../../backend/internal/server/routes/subscription_reset_guard_test.go) |  |
| M | [backend/internal/server/routes/user.go](../../backend/internal/server/routes/user.go) |  |
| M | [backend/internal/service/account.go](../../backend/internal/service/account.go) |  |
| M | [backend/internal/service/account_credentials_redact.go](../../backend/internal/service/account_credentials_redact.go) |  |
| M | [backend/internal/service/account_openai_passthrough_test.go](../../backend/internal/service/account_openai_passthrough_test.go) |  |
| M | [backend/internal/service/account_service.go](../../backend/internal/service/account_service.go) |  |
| M | [backend/internal/service/adaptive_api_protocol_test.go](../../backend/internal/service/adaptive_api_protocol_test.go) |  |
| M | [backend/internal/service/admin_account.go](../../backend/internal/service/admin_account.go) |  |
| M | [backend/internal/service/admin_compliance.go](../../backend/internal/service/admin_compliance.go) |  |
| M | [backend/internal/service/admin_group.go](../../backend/internal/service/admin_group.go) |  |
| M | [backend/internal/service/admin_group_duplicate.go](../../backend/internal/service/admin_group_duplicate.go) |  |
| A | [backend/internal/service/admin_group_zero_prompt_injection_test.go](../../backend/internal/service/admin_group_zero_prompt_injection_test.go) |  |
| M | [backend/internal/service/admin_service.go](../../backend/internal/service/admin_service.go) |  |
| M | [backend/internal/service/admin_service_credentials_merge_test.go](../../backend/internal/service/admin_service_credentials_merge_test.go) |  |
| M | [backend/internal/service/admin_service_delete_test.go](../../backend/internal/service/admin_service_delete_test.go) |  |
| M | [backend/internal/service/antigravity_gemini_thinking_variant.go](../../backend/internal/service/antigravity_gemini_thinking_variant.go) |  |
| M | [backend/internal/service/antigravity_gemini_thinking_variant_test.go](../../backend/internal/service/antigravity_gemini_thinking_variant_test.go) |  |
| M | [backend/internal/service/api_key_auth_cache.go](../../backend/internal/service/api_key_auth_cache.go) |  |
| M | [backend/internal/service/api_key_auth_cache_impl.go](../../backend/internal/service/api_key_auth_cache_impl.go) |  |
| A | [backend/internal/service/api_key_auth_cache_zero_prompt_injection_test.go](../../backend/internal/service/api_key_auth_cache_zero_prompt_injection_test.go) |  |
| M | [backend/internal/service/apicompat_config.go](../../backend/internal/service/apicompat_config.go) |  |
| M | [backend/internal/service/batch_image_public.go](../../backend/internal/service/batch_image_public.go) |  |
| M | [backend/internal/service/billing_cache_port.go](../../backend/internal/service/billing_cache_port.go) |  |
| A | [backend/internal/service/billing_cache_renewal_test.go](../../backend/internal/service/billing_cache_renewal_test.go) |  |
| M | [backend/internal/service/billing_cache_service.go](../../backend/internal/service/billing_cache_service.go) |  |
| M | [backend/internal/service/billing_cache_service_singleflight_test.go](../../backend/internal/service/billing_cache_service_singleflight_test.go) |  |
| M | [backend/internal/service/billing_cache_service_test.go](../../backend/internal/service/billing_cache_service_test.go) |  |
| M | [backend/internal/service/billing_cache_service_user_platform_quota_test.go](../../backend/internal/service/billing_cache_service_user_platform_quota_test.go) |  |
| M | [backend/internal/service/billing_service.go](../../backend/internal/service/billing_service.go) |  |
| M | [backend/internal/service/cn_providers_test.go](../../backend/internal/service/cn_providers_test.go) |  |
| A | [backend/internal/service/codex_antigravity_tiers.go](../../backend/internal/service/codex_antigravity_tiers.go) |  |
| A | [backend/internal/service/codex_antigravity_tiers_test.go](../../backend/internal/service/codex_antigravity_tiers_test.go) |  |
| M | [backend/internal/service/concurrency_service.go](../../backend/internal/service/concurrency_service.go) |  |
| M | [backend/internal/service/content_moderation.go](../../backend/internal/service/content_moderation.go) |  |
| M | [backend/internal/service/content_moderation_accounts.go](../../backend/internal/service/content_moderation_accounts.go) |  |
| A | [backend/internal/service/content_moderation_pro_plan_test.go](../../backend/internal/service/content_moderation_pro_plan_test.go) |  |
| A | [backend/internal/service/content_moderation_quya_exclusion_scope_test.go](../../backend/internal/service/content_moderation_quya_exclusion_scope_test.go) |  |
| M | [backend/internal/service/content_moderation_test.go](../../backend/internal/service/content_moderation_test.go) |  |
| M | [backend/internal/service/domain_constants.go](../../backend/internal/service/domain_constants.go) |  |
| M | [backend/internal/service/gateway_forward_as_responses.go](../../backend/internal/service/gateway_forward_as_responses.go) |  |
| M | [backend/internal/service/gateway_scheduling.go](../../backend/internal/service/gateway_scheduling.go) |  |
| M | [backend/internal/service/gateway_service.go](../../backend/internal/service/gateway_service.go) |  |
| M | [backend/internal/service/gateway_usage_billing.go](../../backend/internal/service/gateway_usage_billing.go) |  |
| M | [backend/internal/service/gateway_websearch_emulation.go](../../backend/internal/service/gateway_websearch_emulation.go) |  |
| A | [backend/internal/service/gemini4_pricing_regression_test.go](../../backend/internal/service/gemini4_pricing_regression_test.go) |  |
| M | [backend/internal/service/gemini_cached_content_hardening_test.go](../../backend/internal/service/gemini_cached_content_hardening_test.go) |  |
| M | [backend/internal/service/gemini_compat_thinking.go](../../backend/internal/service/gemini_compat_thinking.go) |  |
| M | [backend/internal/service/gemini_compat_thinking_test.go](../../backend/internal/service/gemini_compat_thinking_test.go) |  |
| A | [backend/internal/service/gemini_neon_pricing_test.go](../../backend/internal/service/gemini_neon_pricing_test.go) |  |
| A | [backend/internal/service/gpt62_pricing_regression_test.go](../../backend/internal/service/gpt62_pricing_regression_test.go) |  |
| A | [backend/internal/service/gpt63_astra_pricing_test.go](../../backend/internal/service/gpt63_astra_pricing_test.go) |  |
| M | [backend/internal/service/group.go](../../backend/internal/service/group.go) |  |
| M | [backend/internal/service/model_pricing_resolver.go](../../backend/internal/service/model_pricing_resolver.go) |  |
| M | [backend/internal/service/model_protocol_catalog_test.go](../../backend/internal/service/model_protocol_catalog_test.go) |  |
| M | [backend/internal/service/openai_access_state_failover_test.go](../../backend/internal/service/openai_access_state_failover_test.go) |  |
| M | [backend/internal/service/openai_account_runtime_block_fastpath.go](../../backend/internal/service/openai_account_runtime_block_fastpath.go) |  |
| M | [backend/internal/service/openai_account_runtime_block_fastpath_test.go](../../backend/internal/service/openai_account_runtime_block_fastpath_test.go) |  |
| M | [backend/internal/service/openai_account_scheduler.go](../../backend/internal/service/openai_account_scheduler.go) |  |
| M | [backend/internal/service/openai_agent_identity.go](../../backend/internal/service/openai_agent_identity.go) |  |
| A | [backend/internal/service/openai_agent_text_envelope.go](../../backend/internal/service/openai_agent_text_envelope.go) |  |
| A | [backend/internal/service/openai_agent_text_envelope_test.go](../../backend/internal/service/openai_agent_text_envelope_test.go) |  |
| M | [backend/internal/service/openai_alpha_search.go](../../backend/internal/service/openai_alpha_search.go) |  |
| M | [backend/internal/service/openai_alpha_search_test.go](../../backend/internal/service/openai_alpha_search_test.go) |  |
| M | [backend/internal/service/openai_cache_write_ttl_test.go](../../backend/internal/service/openai_cache_write_ttl_test.go) |  |
| M | [backend/internal/service/openai_client_restriction_detector.go](../../backend/internal/service/openai_client_restriction_detector.go) |  |
| M | [backend/internal/service/openai_codex_account_identity_test.go](../../backend/internal/service/openai_codex_account_identity_test.go) |  |
| M | [backend/internal/service/openai_codex_instructions_template.go](../../backend/internal/service/openai_codex_instructions_template.go) |  |
| M | [backend/internal/service/openai_codex_model_metadata.go](../../backend/internal/service/openai_codex_model_metadata.go) |  |
| A | [backend/internal/service/openai_codex_models_prompt_policy.go](../../backend/internal/service/openai_codex_models_prompt_policy.go) |  |
| A | [backend/internal/service/openai_codex_models_quya_merge_test.go](../../backend/internal/service/openai_codex_models_quya_merge_test.go) |  |
| M | [backend/internal/service/openai_codex_models_service.go](../../backend/internal/service/openai_codex_models_service.go) |  |
| A | [backend/internal/service/openai_codex_stable_instructions.go](../../backend/internal/service/openai_codex_stable_instructions.go) |  |
| A | [backend/internal/service/openai_codex_stable_instructions_forward_test.go](../../backend/internal/service/openai_codex_stable_instructions_forward_test.go) |  |
| A | [backend/internal/service/openai_codex_stable_instructions_test.go](../../backend/internal/service/openai_codex_stable_instructions_test.go) |  |
| M | [backend/internal/service/openai_codex_transform.go](../../backend/internal/service/openai_codex_transform.go) |  |
| A | [backend/internal/service/openai_concurrency_429.go](../../backend/internal/service/openai_concurrency_429.go) |  |
| A | [backend/internal/service/openai_concurrency_429_test.go](../../backend/internal/service/openai_concurrency_429_test.go) |  |
| A | [backend/internal/service/openai_concurrency_endpoint_test.go](../../backend/internal/service/openai_concurrency_endpoint_test.go) |  |
| A | [backend/internal/service/openai_concurrency_sse_test.go](../../backend/internal/service/openai_concurrency_sse_test.go) |  |
| A | [backend/internal/service/openai_disable_sync_test.go](../../backend/internal/service/openai_disable_sync_test.go) |  |
| M | [backend/internal/service/openai_embeddings.go](../../backend/internal/service/openai_embeddings.go) |  |
| A | [backend/internal/service/openai_encrypted_content_diagnostics.go](../../backend/internal/service/openai_encrypted_content_diagnostics.go) |  |
| A | [backend/internal/service/openai_encrypted_content_diagnostics_test.go](../../backend/internal/service/openai_encrypted_content_diagnostics_test.go) |  |
| M | [backend/internal/service/openai_encrypted_content_lineage.go](../../backend/internal/service/openai_encrypted_content_lineage.go) |  |
| A | [backend/internal/service/openai_encrypted_content_observation.go](../../backend/internal/service/openai_encrypted_content_observation.go) |  |
| A | [backend/internal/service/openai_encrypted_content_quya_test.go](../../backend/internal/service/openai_encrypted_content_quya_test.go) |  |
| A | [backend/internal/service/openai_encrypted_content_recovery.go](../../backend/internal/service/openai_encrypted_content_recovery.go) |  |
| A | [backend/internal/service/openai_encrypted_content_recovery_test.go](../../backend/internal/service/openai_encrypted_content_recovery_test.go) |  |
| A | [backend/internal/service/openai_encrypted_content_transport_test.go](../../backend/internal/service/openai_encrypted_content_transport_test.go) |  |
| A | [backend/internal/service/openai_encrypted_content_ws_quya_test.go](../../backend/internal/service/openai_encrypted_content_ws_quya_test.go) |  |
| A | [backend/internal/service/openai_encrypted_history_recovery.go](../../backend/internal/service/openai_encrypted_history_recovery.go) |  |
| A | [backend/internal/service/openai_encrypted_http_review_test.go](../../backend/internal/service/openai_encrypted_http_review_test.go) |  |
| A | [backend/internal/service/openai_encrypted_ws_review_test.go](../../backend/internal/service/openai_encrypted_ws_review_test.go) |  |
| M | [backend/internal/service/openai_failover_cached_body_test.go](../../backend/internal/service/openai_failover_cached_body_test.go) |  |
| M | [backend/internal/service/openai_gateway_cc_pipeline.go](../../backend/internal/service/openai_gateway_cc_pipeline.go) |  |
| M | [backend/internal/service/openai_gateway_chat_completions.go](../../backend/internal/service/openai_gateway_chat_completions.go) |  |
| M | [backend/internal/service/openai_gateway_chat_completions_anthropic_native.go](../../backend/internal/service/openai_gateway_chat_completions_anthropic_native.go) |  |
| M | [backend/internal/service/openai_gateway_chat_completions_raw.go](../../backend/internal/service/openai_gateway_chat_completions_raw.go) |  |
| M | [backend/internal/service/openai_gateway_count_tokens.go](../../backend/internal/service/openai_gateway_count_tokens.go) |  |
| M | [backend/internal/service/openai_gateway_forward.go](../../backend/internal/service/openai_gateway_forward.go) |  |
| M | [backend/internal/service/openai_gateway_grok.go](../../backend/internal/service/openai_gateway_grok.go) |  |
| M | [backend/internal/service/openai_gateway_grok_model_input_test.go](../../backend/internal/service/openai_gateway_grok_model_input_test.go) |  |
| M | [backend/internal/service/openai_gateway_grok_test.go](../../backend/internal/service/openai_gateway_grok_test.go) |  |
| M | [backend/internal/service/openai_gateway_grok_tool_protocol.go](../../backend/internal/service/openai_gateway_grok_tool_protocol.go) |  |
| M | [backend/internal/service/openai_gateway_messages.go](../../backend/internal/service/openai_gateway_messages.go) |  |
| M | [backend/internal/service/openai_gateway_messages_anthropic_native.go](../../backend/internal/service/openai_gateway_messages_anthropic_native.go) |  |
| M | [backend/internal/service/openai_gateway_messages_chat_fallback.go](../../backend/internal/service/openai_gateway_messages_chat_fallback.go) |  |
| M | [backend/internal/service/openai_gateway_passthrough.go](../../backend/internal/service/openai_gateway_passthrough.go) |  |
| M | [backend/internal/service/openai_gateway_request_body.go](../../backend/internal/service/openai_gateway_request_body.go) |  |
| M | [backend/internal/service/openai_gateway_response_handling.go](../../backend/internal/service/openai_gateway_response_handling.go) |  |
| M | [backend/internal/service/openai_gateway_responses_anthropic_native.go](../../backend/internal/service/openai_gateway_responses_anthropic_native.go) |  |
| M | [backend/internal/service/openai_gateway_responses_chat_fallback.go](../../backend/internal/service/openai_gateway_responses_chat_fallback.go) |  |
| M | [backend/internal/service/openai_gateway_responses_empty_completed_test.go](../../backend/internal/service/openai_gateway_responses_empty_completed_test.go) |  |
| M | [backend/internal/service/openai_gateway_scheduling.go](../../backend/internal/service/openai_gateway_scheduling.go) |  |
| M | [backend/internal/service/openai_gateway_service.go](../../backend/internal/service/openai_gateway_service.go) |  |
| M | [backend/internal/service/openai_gateway_service_test.go](../../backend/internal/service/openai_gateway_service_test.go) |  |
| A | [backend/internal/service/openai_gateway_stream_encrypted_content_recovery_test.go](../../backend/internal/service/openai_gateway_stream_encrypted_content_recovery_test.go) |  |
| M | [backend/internal/service/openai_gateway_upstream_errors.go](../../backend/internal/service/openai_gateway_upstream_errors.go) |  |
| A | [backend/internal/service/openai_http_ws_beta_test.go](../../backend/internal/service/openai_http_ws_beta_test.go) |  |
| A | [backend/internal/service/openai_http_ws_header_override_test.go](../../backend/internal/service/openai_http_ws_header_override_test.go) |  |
| A | [backend/internal/service/openai_http_ws_policy.go](../../backend/internal/service/openai_http_ws_policy.go) |  |
| A | [backend/internal/service/openai_http_ws_policy_test.go](../../backend/internal/service/openai_http_ws_policy_test.go) |  |
| A | [backend/internal/service/openai_http_ws_transport.go](../../backend/internal/service/openai_http_ws_transport.go) |  |
| A | [backend/internal/service/openai_http_ws_transport_test.go](../../backend/internal/service/openai_http_ws_transport_test.go) |  |
| M | [backend/internal/service/openai_images.go](../../backend/internal/service/openai_images.go) |  |
| M | [backend/internal/service/openai_images_b64_backfill.go](../../backend/internal/service/openai_images_b64_backfill.go) |  |
| M | [backend/internal/service/openai_images_responses.go](../../backend/internal/service/openai_images_responses.go) |  |
| M | [backend/internal/service/openai_images_test.go](../../backend/internal/service/openai_images_test.go) |  |
| A | [backend/internal/service/openai_inbound_routing.go](../../backend/internal/service/openai_inbound_routing.go) |  |
| A | [backend/internal/service/openai_inbound_routing_test.go](../../backend/internal/service/openai_inbound_routing_test.go) |  |
| M | [backend/internal/service/openai_live.go](../../backend/internal/service/openai_live.go) |  |
| M | [backend/internal/service/openai_live_lifecycle_test.go](../../backend/internal/service/openai_live_lifecycle_test.go) |  |
| M | [backend/internal/service/openai_live_test.go](../../backend/internal/service/openai_live_test.go) |  |
| M | [backend/internal/service/openai_live_types.go](../../backend/internal/service/openai_live_types.go) |  |
| M | [backend/internal/service/openai_models_list.go](../../backend/internal/service/openai_models_list.go) |  |
| M | [backend/internal/service/openai_non_streaming_sse_header_test.go](../../backend/internal/service/openai_non_streaming_sse_header_test.go) |  |
| A | [backend/internal/service/openai_nonstream_encrypted_recovery.go](../../backend/internal/service/openai_nonstream_encrypted_recovery.go) |  |
| A | [backend/internal/service/openai_nonstream_encrypted_recovery_test.go](../../backend/internal/service/openai_nonstream_encrypted_recovery_test.go) |  |
| A | [backend/internal/service/openai_nonstream_missing_terminal_test.go](../../backend/internal/service/openai_nonstream_missing_terminal_test.go) |  |
| A | [backend/internal/service/openai_nonstream_recovered_billing_test.go](../../backend/internal/service/openai_nonstream_recovered_billing_test.go) |  |
| A | [backend/internal/service/openai_nonstream_recovery.go](../../backend/internal/service/openai_nonstream_recovery.go) |  |
| A | [backend/internal/service/openai_nonstream_recovery_output.go](../../backend/internal/service/openai_nonstream_recovery_output.go) |  |
| A | [backend/internal/service/openai_nonstream_recovery_output_test.go](../../backend/internal/service/openai_nonstream_recovery_output_test.go) |  |
| A | [backend/internal/service/openai_nonstream_usage_estimate.go](../../backend/internal/service/openai_nonstream_usage_estimate.go) |  |
| A | [backend/internal/service/openai_nonstream_usage_estimate_test.go](../../backend/internal/service/openai_nonstream_usage_estimate_test.go) |  |
| A | [backend/internal/service/openai_oauth429_policy.go](../../backend/internal/service/openai_oauth429_policy.go) |  |
| A | [backend/internal/service/openai_oauth429_policy_test.go](../../backend/internal/service/openai_oauth429_policy_test.go) |  |
| A | [backend/internal/service/openai_oauth429_retry_admission.go](../../backend/internal/service/openai_oauth429_retry_admission.go) |  |
| A | [backend/internal/service/openai_oauth429_retry_admission_test.go](../../backend/internal/service/openai_oauth429_retry_admission_test.go) |  |
| M | [backend/internal/service/openai_oauth_passthrough_test.go](../../backend/internal/service/openai_oauth_passthrough_test.go) |  |
| M | [backend/internal/service/openai_plugin_account_directory.go](../../backend/internal/service/openai_plugin_account_directory.go) |  |
| M | [backend/internal/service/openai_plugin_account_directory_test.go](../../backend/internal/service/openai_plugin_account_directory_test.go) |  |
| M | [backend/internal/service/openai_plugin_transport.go](../../backend/internal/service/openai_plugin_transport.go) |  |
| A | [backend/internal/service/openai_prompt_policy.go](../../backend/internal/service/openai_prompt_policy.go) |  |
| A | [backend/internal/service/openai_prompt_policy_test.go](../../backend/internal/service/openai_prompt_policy_test.go) |  |
| A | [backend/internal/service/openai_prompt_policy_ws_test.go](../../backend/internal/service/openai_prompt_policy_ws_test.go) |  |
| M | [backend/internal/service/openai_proxy_stream_circuit.go](../../backend/internal/service/openai_proxy_stream_circuit.go) |  |
| A | [backend/internal/service/openai_responses_image_rejection_test.go](../../backend/internal/service/openai_responses_image_rejection_test.go) |  |
| M | [backend/internal/service/openai_responses_ingress_compat.go](../../backend/internal/service/openai_responses_ingress_compat.go) |  |
| M | [backend/internal/service/openai_responses_input_compat_test.go](../../backend/internal/service/openai_responses_input_compat_test.go) |  |
| M | [backend/internal/service/openai_responses_tools_failover_test.go](../../backend/internal/service/openai_responses_tools_failover_test.go) |  |
| M | [backend/internal/service/openai_setup_token_compat_test.go](../../backend/internal/service/openai_setup_token_compat_test.go) |  |
| A | [backend/internal/service/openai_sync_upstream_chat.go](../../backend/internal/service/openai_sync_upstream_chat.go) |  |
| A | [backend/internal/service/openai_sync_upstream_chat_test.go](../../backend/internal/service/openai_sync_upstream_chat_test.go) |  |
| A | [backend/internal/service/openai_sync_upstream_stream.go](../../backend/internal/service/openai_sync_upstream_stream.go) |  |
| A | [backend/internal/service/openai_sync_upstream_stream_test.go](../../backend/internal/service/openai_sync_upstream_stream_test.go) |  |
| M | [backend/internal/service/openai_upstream_connection_reset.go](../../backend/internal/service/openai_upstream_connection_reset.go) |  |
| A | [backend/internal/service/openai_upstream_connection_reset_quya_test.go](../../backend/internal/service/openai_upstream_connection_reset_quya_test.go) |  |
| M | [backend/internal/service/openai_upstream_transport_error.go](../../backend/internal/service/openai_upstream_transport_error.go) |  |
| M | [backend/internal/service/openai_ws_client.go](../../backend/internal/service/openai_ws_client.go) |  |
| A | [backend/internal/service/openai_ws_encrypted_sync_output.go](../../backend/internal/service/openai_ws_encrypted_sync_output.go) |  |
| M | [backend/internal/service/openai_ws_forwarder_ingress.go](../../backend/internal/service/openai_ws_forwarder_ingress.go) |  |
| M | [backend/internal/service/openai_ws_forwarder_logutil.go](../../backend/internal/service/openai_ws_forwarder_logutil.go) |  |
| M | [backend/internal/service/openai_ws_forwarder_payload.go](../../backend/internal/service/openai_ws_forwarder_payload.go) |  |
| M | [backend/internal/service/openai_ws_forwarder_support.go](../../backend/internal/service/openai_ws_forwarder_support.go) |  |
| M | [backend/internal/service/openai_ws_forwarder_v2.go](../../backend/internal/service/openai_ws_forwarder_v2.go) |  |
| A | [backend/internal/service/openai_ws_forwarder_v2_encrypted_test.go](../../backend/internal/service/openai_ws_forwarder_v2_encrypted_test.go) |  |
| M | [backend/internal/service/openai_ws_http_bridge.go](../../backend/internal/service/openai_ws_http_bridge.go) |  |
| A | [backend/internal/service/openai_ws_http_bridge_encrypted_test.go](../../backend/internal/service/openai_ws_http_bridge_encrypted_test.go) |  |
| M | [backend/internal/service/openai_ws_http_bridge_p2_test.go](../../backend/internal/service/openai_ws_http_bridge_p2_test.go) |  |
| M | [backend/internal/service/openai_ws_http_bridge_resume_test.go](../../backend/internal/service/openai_ws_http_bridge_resume_test.go) |  |
| M | [backend/internal/service/openai_ws_http_bridge_test.go](../../backend/internal/service/openai_ws_http_bridge_test.go) |  |
| M | [backend/internal/service/openai_ws_ingress_capacity_shed_test.go](../../backend/internal/service/openai_ws_ingress_capacity_shed_test.go) |  |
| M | [backend/internal/service/openai_ws_pool.go](../../backend/internal/service/openai_ws_pool.go) |  |
| M | [backend/internal/service/openai_ws_previous_response_fail_loud_test.go](../../backend/internal/service/openai_ws_previous_response_fail_loud_test.go) |  |
| M | [backend/internal/service/openai_ws_protocol_forward_test.go](../../backend/internal/service/openai_ws_protocol_forward_test.go) |  |
| M | [backend/internal/service/openai_ws_ratelimit_signal_test.go](../../backend/internal/service/openai_ws_ratelimit_signal_test.go) |  |
| M | [backend/internal/service/openai_ws_v2/passthrough_relay.go](../../backend/internal/service/openai_ws_v2/passthrough_relay.go) |  |
| M | [backend/internal/service/openai_ws_v2_passthrough_adapter.go](../../backend/internal/service/openai_ws_v2_passthrough_adapter.go) |  |
| M | [backend/internal/service/openai_ws_v2_passthrough_lifecycle_test.go](../../backend/internal/service/openai_ws_v2_passthrough_lifecycle_test.go) |  |
| A | [backend/internal/service/openai_zero_prompt_aux_test.go](../../backend/internal/service/openai_zero_prompt_aux_test.go) |  |
| M | [backend/internal/service/ops_upstream_context.go](../../backend/internal/service/ops_upstream_context.go) |  |
| A | [backend/internal/service/plugin_client_identity.go](../../backend/internal/service/plugin_client_identity.go) |  |
| A | [backend/internal/service/plugin_client_identity_test.go](../../backend/internal/service/plugin_client_identity_test.go) |  |
| M | [backend/internal/service/pricing_service.go](../../backend/internal/service/pricing_service.go) |  |
| A | [backend/internal/service/quya_conversation_dispatch_test.go](../../backend/internal/service/quya_conversation_dispatch_test.go) |  |
| A | [backend/internal/service/quya_conversation_proxy.go](../../backend/internal/service/quya_conversation_proxy.go) |  |
| A | [backend/internal/service/quya_proxy_pool_binding.go](../../backend/internal/service/quya_proxy_pool_binding.go) |  |
| A | [backend/internal/service/quya_proxy_pool_binding_test.go](../../backend/internal/service/quya_proxy_pool_binding_test.go) |  |
| A | [backend/internal/service/quya_proxy_pool_config.go](../../backend/internal/service/quya_proxy_pool_config.go) |  |
| A | [backend/internal/service/quya_proxy_pool_config_test.go](../../backend/internal/service/quya_proxy_pool_config_test.go) |  |
| M | [backend/internal/service/rate_limit_429_cooldown_test.go](../../backend/internal/service/rate_limit_429_cooldown_test.go) |  |
| M | [backend/internal/service/ratelimit_service.go](../../backend/internal/service/ratelimit_service.go) |  |
| M | [backend/internal/service/ratelimit_service_ollama_429_test.go](../../backend/internal/service/ratelimit_service_ollama_429_test.go) |  |
| M | [backend/internal/service/redeem_service.go](../../backend/internal/service/redeem_service.go) |  |
| A | [backend/internal/service/redeem_subscription_transaction_cache_test.go](../../backend/internal/service/redeem_subscription_transaction_cache_test.go) |  |
| A | [backend/internal/service/setting_gateway_write_timeout.go](../../backend/internal/service/setting_gateway_write_timeout.go) |  |
| A | [backend/internal/service/setting_gateway_write_timeout_test.go](../../backend/internal/service/setting_gateway_write_timeout_test.go) |  |
| M | [backend/internal/service/setting_parse.go](../../backend/internal/service/setting_parse.go) |  |
| M | [backend/internal/service/setting_public.go](../../backend/internal/service/setting_public.go) |  |
| M | [backend/internal/service/setting_service.go](../../backend/internal/service/setting_service.go) |  |
| A | [backend/internal/service/setting_subscription_reset.go](../../backend/internal/service/setting_subscription_reset.go) |  |
| A | [backend/internal/service/setting_subscription_reset_test.go](../../backend/internal/service/setting_subscription_reset_test.go) |  |
| M | [backend/internal/service/setting_update.go](../../backend/internal/service/setting_update.go) |  |
| M | [backend/internal/service/settings_view.go](../../backend/internal/service/settings_view.go) |  |
| A | [backend/internal/service/subscription_auto_reset_disabled_test.go](../../backend/internal/service/subscription_auto_reset_disabled_test.go) |  |
| M | [backend/internal/service/subscription_daily_midnight_reset_test.go](../../backend/internal/service/subscription_daily_midnight_reset_test.go) |  |
| M | [backend/internal/service/subscription_monthly_window_test.go](../../backend/internal/service/subscription_monthly_window_test.go) |  |
| A | [backend/internal/service/subscription_native_reset.go](../../backend/internal/service/subscription_native_reset.go) |  |
| A | [backend/internal/service/subscription_native_reset_test.go](../../backend/internal/service/subscription_native_reset_test.go) |  |
| A | [backend/internal/service/subscription_native_sources.go](../../backend/internal/service/subscription_native_sources.go) |  |
| A | [backend/internal/service/subscription_native_sources_test.go](../../backend/internal/service/subscription_native_sources_test.go) |  |
| A | [backend/internal/service/subscription_renewal_activation.go](../../backend/internal/service/subscription_renewal_activation.go) |  |
| A | [backend/internal/service/subscription_renewal_activation_test.go](../../backend/internal/service/subscription_renewal_activation_test.go) |  |
| M | [backend/internal/service/subscription_service.go](../../backend/internal/service/subscription_service.go) |  |
| A | [backend/internal/service/subscription_store_legacy.go](../../backend/internal/service/subscription_store_legacy.go) |  |
| A | [backend/internal/service/subscription_store_legacy_test.go](../../backend/internal/service/subscription_store_legacy_test.go) |  |
| M | [backend/internal/service/update_service.go](../../backend/internal/service/update_service.go) |  |
| M | [backend/internal/service/update_service_test.go](../../backend/internal/service/update_service_test.go) |  |
| M | [backend/internal/service/upstream_protocol_routing.go](../../backend/internal/service/upstream_protocol_routing.go) |  |
| M | [backend/internal/service/user_service_test.go](../../backend/internal/service/user_service_test.go) |  |
| M | [backend/internal/service/user_subscription_daily_quota_test.go](../../backend/internal/service/user_subscription_daily_quota_test.go) |  |
| M | [backend/internal/setup/setup.go](../../backend/internal/setup/setup.go) |  |
| M | [backend/internal/setup/setup_test.go](../../backend/internal/setup/setup_test.go) |  |
| A | [backend/migrations/253_quya_subscription_renewal_activations.sql](../../backend/migrations/253_quya_subscription_renewal_activations.sql) |  |
| A | [backend/migrations/254_group_openai_zero_prompt_injection.sql](../../backend/migrations/254_group_openai_zero_prompt_injection.sql) |  |
| M | [backend/pkg/pluginapi/docs/development.md](../../backend/pkg/pluginapi/docs/development.md) | 仅行尾格式 |
| M | [backend/pkg/pluginapi/docs/package-format.md](../../backend/pkg/pluginapi/docs/package-format.md) | 仅行尾格式 |
| M | [backend/pkg/pluginapi/docs/security.md](../../backend/pkg/pluginapi/docs/security.md) | 仅行尾格式 |
| M | [backend/pkg/pluginapi/v1/manifest.schema.json](../../backend/pkg/pluginapi/v1/manifest.schema.json) | 仅行尾格式 |
| M | [backend/resources/model-pricing/model_prices_and_context_window.json](../../backend/resources/model-pricing/model_prices_and_context_window.json) |  |

## 前端实现与测试

| 状态 | 路径 | 说明 |
| --- | --- | --- |
| M | [frontend/src/api/__tests__/admin.system.rollback.spec.ts](../../frontend/src/api/__tests__/admin.system.rollback.spec.ts) |  |
| M | [frontend/src/api/admin/riskControl.ts](../../frontend/src/api/admin/riskControl.ts) |  |
| M | [frontend/src/api/admin/settings.ts](../../frontend/src/api/admin/settings.ts) |  |
| M | [frontend/src/api/subscriptions.ts](../../frontend/src/api/subscriptions.ts) |  |
| M | [frontend/src/api/usage.ts](../../frontend/src/api/usage.ts) |  |
| A | [frontend/src/components/account/AccountProxyPoolField.vue](../../frontend/src/components/account/AccountProxyPoolField.vue) |  |
| M | [frontend/src/components/account/BulkEditAccountModal.vue](../../frontend/src/components/account/BulkEditAccountModal.vue) |  |
| M | [frontend/src/components/account/CreateAccountModal.vue](../../frontend/src/components/account/CreateAccountModal.vue) |  |
| M | [frontend/src/components/account/EditAccountModal.vue](../../frontend/src/components/account/EditAccountModal.vue) |  |
| A | [frontend/src/components/account/OpenAIOAuth429PolicyFields.vue](../../frontend/src/components/account/OpenAIOAuth429PolicyFields.vue) |  |
| M | [frontend/src/components/account/__tests__/BulkEditAccountModal.spec.ts](../../frontend/src/components/account/__tests__/BulkEditAccountModal.spec.ts) |  |
| M | [frontend/src/components/account/__tests__/CreateAccountModal.spec.ts](../../frontend/src/components/account/__tests__/CreateAccountModal.spec.ts) |  |
| M | [frontend/src/components/account/__tests__/EditAccountModal.spec.ts](../../frontend/src/components/account/__tests__/EditAccountModal.spec.ts) |  |
| A | [frontend/src/components/account/accountProxyPool.ts](../../frontend/src/components/account/accountProxyPool.ts) |  |
| M | [frontend/src/components/admin/AdminComplianceDialog.vue](../../frontend/src/components/admin/AdminComplianceDialog.vue) |  |
| A | [frontend/src/components/admin/usage/UsageBreakdownPanel.vue](../../frontend/src/components/admin/usage/UsageBreakdownPanel.vue) |  |
| A | [frontend/src/components/admin/usage/UsageKeyMultiSelect.vue](../../frontend/src/components/admin/usage/UsageKeyMultiSelect.vue) |  |
| M | [frontend/src/components/common/DateRangePicker.vue](../../frontend/src/components/common/DateRangePicker.vue) |  |
| M | [frontend/src/components/common/VersionBadge.vue](../../frontend/src/components/common/VersionBadge.vue) |  |
| M | [frontend/src/components/common/__tests__/DateRangePicker.spec.ts](../../frontend/src/components/common/__tests__/DateRangePicker.spec.ts) |  |
| M | [frontend/src/components/layout/AppHeader.vue](../../frontend/src/components/layout/AppHeader.vue) |  |
| M | [frontend/src/composables/__tests__/useModelWhitelist.spec.ts](../../frontend/src/composables/__tests__/useModelWhitelist.spec.ts) |  |
| M | [frontend/src/composables/useModelWhitelist.ts](../../frontend/src/composables/useModelWhitelist.ts) |  |
| M | [frontend/src/i18n/__tests__/wsModeLocaleDesc.spec.ts](../../frontend/src/i18n/__tests__/wsModeLocaleDesc.spec.ts) |  |
| M | [frontend/src/i18n/locales/en/admin/accounts.ts](../../frontend/src/i18n/locales/en/admin/accounts.ts) |  |
| M | [frontend/src/i18n/locales/en/admin/channels.ts](../../frontend/src/i18n/locales/en/admin/channels.ts) |  |
| M | [frontend/src/i18n/locales/en/admin/overview.ts](../../frontend/src/i18n/locales/en/admin/overview.ts) |  |
| M | [frontend/src/i18n/locales/en/admin/settings.ts](../../frontend/src/i18n/locales/en/admin/settings.ts) |  |
| M | [frontend/src/i18n/locales/en/dashboard.ts](../../frontend/src/i18n/locales/en/dashboard.ts) |  |
| M | [frontend/src/i18n/locales/en/misc.ts](../../frontend/src/i18n/locales/en/misc.ts) |  |
| M | [frontend/src/i18n/locales/zh/admin/accounts.ts](../../frontend/src/i18n/locales/zh/admin/accounts.ts) |  |
| M | [frontend/src/i18n/locales/zh/admin/channels.ts](../../frontend/src/i18n/locales/zh/admin/channels.ts) |  |
| M | [frontend/src/i18n/locales/zh/admin/overview.ts](../../frontend/src/i18n/locales/zh/admin/overview.ts) |  |
| M | [frontend/src/i18n/locales/zh/admin/settings.ts](../../frontend/src/i18n/locales/zh/admin/settings.ts) |  |
| M | [frontend/src/i18n/locales/zh/dashboard.ts](../../frontend/src/i18n/locales/zh/dashboard.ts) |  |
| M | [frontend/src/i18n/locales/zh/misc.ts](../../frontend/src/i18n/locales/zh/misc.ts) |  |
| M | [frontend/src/stores/adminCompliance.ts](../../frontend/src/stores/adminCompliance.ts) |  |
| M | [frontend/src/stores/app.ts](../../frontend/src/stores/app.ts) |  |
| M | [frontend/src/types/index.ts](../../frontend/src/types/index.ts) |  |
| A | [frontend/src/utils/__tests__/subscriptionReset.spec.ts](../../frontend/src/utils/__tests__/subscriptionReset.spec.ts) |  |
| A | [frontend/src/utils/openaiOAuth429Policy.ts](../../frontend/src/utils/openaiOAuth429Policy.ts) |  |
| A | [frontend/src/utils/subscriptionReset.ts](../../frontend/src/utils/subscriptionReset.ts) |  |
| M | [frontend/src/views/HomeView.vue](../../frontend/src/views/HomeView.vue) |  |
| M | [frontend/src/views/KeyUsageView.vue](../../frontend/src/views/KeyUsageView.vue) |  |
| M | [frontend/src/views/admin/GroupsView.vue](../../frontend/src/views/admin/GroupsView.vue) |  |
| M | [frontend/src/views/admin/RiskControlView.vue](../../frontend/src/views/admin/RiskControlView.vue) |  |
| M | [frontend/src/views/admin/SettingsView.vue](../../frontend/src/views/admin/SettingsView.vue) |  |
| M | [frontend/src/views/admin/__tests__/AccountsView.selectAllResults.spec.ts](../../frontend/src/views/admin/__tests__/AccountsView.selectAllResults.spec.ts) |  |
| M | [frontend/src/views/admin/__tests__/ChannelMonitorView.grok.spec.ts](../../frontend/src/views/admin/__tests__/ChannelMonitorView.grok.spec.ts) |  |
| M | [frontend/src/views/admin/__tests__/GroupsView.codexManifest.spec.ts](../../frontend/src/views/admin/__tests__/GroupsView.codexManifest.spec.ts) |  |
| M | [frontend/src/views/admin/__tests__/GroupsView.openaiForcedTier.spec.ts](../../frontend/src/views/admin/__tests__/GroupsView.openaiForcedTier.spec.ts) |  |
| M | [frontend/src/views/admin/__tests__/RiskControlView.spec.ts](../../frontend/src/views/admin/__tests__/RiskControlView.spec.ts) |  |
| M | [frontend/src/views/admin/__tests__/SettingsView.spec.ts](../../frontend/src/views/admin/__tests__/SettingsView.spec.ts) |  |
| M | [frontend/src/views/auth/__tests__/MCPOAuthAuthorizeView.spec.ts](../../frontend/src/views/auth/__tests__/MCPOAuthAuthorizeView.spec.ts) |  |
| M | [frontend/src/views/user/SubscriptionsView.vue](../../frontend/src/views/user/SubscriptionsView.vue) |  |
| M | [frontend/src/views/user/UsageView.vue](../../frontend/src/views/user/UsageView.vue) |  |
| A | [frontend/src/views/user/__tests__/SubscriptionsView.reset.spec.ts](../../frontend/src/views/user/__tests__/SubscriptionsView.reset.spec.ts) |  |
| M | [frontend/src/views/user/__tests__/UsageView.spec.ts](../../frontend/src/views/user/__tests__/UsageView.spec.ts) |  |

## 独立插件与侧车

| 状态 | 路径 | 说明 |
| --- | --- | --- |
| A | [contrib/bps-auth/.dockerignore](../../contrib/bps-auth/.dockerignore) |  |
| A | [contrib/bps-auth/.gitignore](../../contrib/bps-auth/.gitignore) |  |
| A | [contrib/bps-auth/Dockerfile](../../contrib/bps-auth/Dockerfile) |  |
| A | [contrib/bps-auth/install.sh](../../contrib/bps-auth/install.sh) |  |
| A | [contrib/bps-auth/run-container.sh](../../contrib/bps-auth/run-container.sh) |  |
| A | [contrib/bps-auth/src/excel_runtime.py](../../contrib/bps-auth/src/excel_runtime.py) |  |
| A | [contrib/bps-auth/src/login_runner.py](../../contrib/bps-auth/src/login_runner.py) |  |
| A | [contrib/bps-auth/src/openai_excel_password_flow.mjs](../../contrib/bps-auth/src/openai_excel_password_flow.mjs) |  |
| A | [contrib/bps-auth/src/server.py](../../contrib/bps-auth/src/server.py) |  |
| A | [contrib/codex-native-transport/Cargo.lock](../../contrib/codex-native-transport/Cargo.lock) |  |
| A | [contrib/codex-native-transport/Cargo.toml](../../contrib/codex-native-transport/Cargo.toml) |  |
| A | [contrib/codex-native-transport/README.md](../../contrib/codex-native-transport/README.md) |  |
| A | [contrib/codex-native-transport/build.rs](../../contrib/codex-native-transport/build.rs) |  |
| A | [contrib/codex-native-transport/harness/go.mod](../../contrib/codex-native-transport/harness/go.mod) |  |
| A | [contrib/codex-native-transport/harness/go.sum](../../contrib/codex-native-transport/harness/go.sum) |  |
| A | [contrib/codex-native-transport/harness/main.go](../../contrib/codex-native-transport/harness/main.go) |  |
| A | [contrib/codex-native-transport/proto/goplugin/grpc_broker.proto](../../contrib/codex-native-transport/proto/goplugin/grpc_broker.proto) |  |
| A | [contrib/codex-native-transport/proto/goplugin/grpc_controller.proto](../../contrib/codex-native-transport/proto/goplugin/grpc_controller.proto) |  |
| A | [contrib/codex-native-transport/proto/goplugin/grpc_stdio.proto](../../contrib/codex-native-transport/proto/goplugin/grpc_stdio.proto) |  |
| A | [contrib/codex-native-transport/proto/sub2api/plugin.proto](../../contrib/codex-native-transport/proto/sub2api/plugin.proto) |  |
| A | [contrib/codex-native-transport/src/admin.rs](../../contrib/codex-native-transport/src/admin.rs) |  |
| A | [contrib/codex-native-transport/src/bps.rs](../../contrib/codex-native-transport/src/bps.rs) |  |
| A | [contrib/codex-native-transport/src/bps_auth.rs](../../contrib/codex-native-transport/src/bps_auth.rs) |  |
| A | [contrib/codex-native-transport/src/config.rs](../../contrib/codex-native-transport/src/config.rs) |  |
| A | [contrib/codex-native-transport/src/donor.rs](../../contrib/codex-native-transport/src/donor.rs) |  |
| A | [contrib/codex-native-transport/src/goplugin.rs](../../contrib/codex-native-transport/src/goplugin.rs) |  |
| A | [contrib/codex-native-transport/src/identity.rs](../../contrib/codex-native-transport/src/identity.rs) |  |
| A | [contrib/codex-native-transport/src/intel.rs](../../contrib/codex-native-transport/src/intel.rs) |  |
| A | [contrib/codex-native-transport/src/main.rs](../../contrib/codex-native-transport/src/main.rs) |  |
| A | [contrib/codex-native-transport/src/model_drop.rs](../../contrib/codex-native-transport/src/model_drop.rs) |  |
| A | [contrib/codex-native-transport/src/panel.rs](../../contrib/codex-native-transport/src/panel.rs) |  |
| A | [contrib/codex-native-transport/src/resistor.rs](../../contrib/codex-native-transport/src/resistor.rs) |  |
| A | [contrib/codex-native-transport/src/service.rs](../../contrib/codex-native-transport/src/service.rs) |  |
| A | [contrib/codex-native-transport/src/sync.rs](../../contrib/codex-native-transport/src/sync.rs) |  |
| A | [contrib/codex-native-transport/src/transport.rs](../../contrib/codex-native-transport/src/transport.rs) |  |
| A | [contrib/codex-native-transport/src/version_sync.rs](../../contrib/codex-native-transport/src/version_sync.rs) |  |
| A | [contrib/codex-native-transport/tools/ed25519_tool.py](../../contrib/codex-native-transport/tools/ed25519_tool.py) |  |
| A | [contrib/codex-native-transport/tools/ja3_capture.py](../../contrib/codex-native-transport/tools/ja3_capture.py) |  |
| A | [contrib/codex-native-transport/tools/package.py](../../contrib/codex-native-transport/tools/package.py) |  |
| A | [contrib/codex-native-transport/tools/raw_capture.py](../../contrib/codex-native-transport/tools/raw_capture.py) |  |
| A | [contrib/codex-native-transport/ui/index.html](../../contrib/codex-native-transport/ui/index.html) |  |

## 部署与发行

| 状态 | 路径 | 说明 |
| --- | --- | --- |
| M | [.dockerignore](../../.dockerignore) |  |
| A | [.github/workflows/codex-native-transport.yml](../../.github/workflows/codex-native-transport.yml) |  |
| A | [.github/workflows/ctx-pool-test-image.yml](../../.github/workflows/ctx-pool-test-image.yml) |  |
| M | [.github/workflows/release.yml](../../.github/workflows/release.yml) |  |
| M | [Dockerfile](../../Dockerfile) |  |
| M | [Dockerfile.goreleaser](../../Dockerfile.goreleaser) |  |
| M | [deploy/.env.example](../../deploy/.env.example) |  |
| M | [deploy/APPLE_CONTAINER.md](../../deploy/APPLE_CONTAINER.md) |  |
| M | [deploy/DOCKER.md](../../deploy/DOCKER.md) |  |
| M | [deploy/Dockerfile](../../deploy/Dockerfile) |  |
| M | [deploy/README.md](../../deploy/README.md) |  |
| M | [deploy/apple-container.sh](../../deploy/apple-container.sh) |  |
| M | [deploy/config.example.yaml](../../deploy/config.example.yaml) |  |
| M | [deploy/docker-compose.dev.yml](../../deploy/docker-compose.dev.yml) |  |
| M | [deploy/docker-compose.local.yml](../../deploy/docker-compose.local.yml) |  |
| M | [deploy/docker-compose.standalone.yml](../../deploy/docker-compose.standalone.yml) |  |
| M | [deploy/docker-compose.yml](../../deploy/docker-compose.yml) |  |
| M | [deploy/docker-deploy.sh](../../deploy/docker-deploy.sh) |  |
| M | [deploy/install.sh](../../deploy/install.sh) |  |
| M | [deploy/sub2api.service](../../deploy/sub2api.service) |  |
| M | [deploy/tests/install-github-token-test.sh](../../deploy/tests/install-github-token-test.sh) |  |

## 文档

| 状态 | 路径 | 说明 |
| --- | --- | --- |
| A | [AGENTS.md](../../AGENTS.md) |  |
| M | [DEV_GUIDE.md](../../DEV_GUIDE.md) |  |
| M | [README.md](../../README.md) |  |
| M | [README_CN.md](../../README_CN.md) |  |
| M | [README_JA.md](../../README_JA.md) |  |
| M | [docs/ADMIN_PAYMENT_INTEGRATION_API.md](../../docs/ADMIN_PAYMENT_INTEGRATION_API.md) |  |
| M | [docs/BATCH_IMAGE_MVP.md](../../docs/BATCH_IMAGE_MVP.md) | 仅行尾格式 |
| A | [docs/GEMINI4-PRICING-20261116.md](../../docs/GEMINI4-PRICING-20261116.md) |  |
| A | [docs/GPT62-PRICING-20261118.md](../../docs/GPT62-PRICING-20261118.md) |  |
| M | [docs/PLUGIN_DEVELOPMENT.md](../../docs/PLUGIN_DEVELOPMENT.md) | 仅行尾格式 |
| A | [docs/PROJECT_HANDOFF_CN.md](../../docs/PROJECT_HANDOFF_CN.md) |  |
| A | [docs/QUYA-ACCOUNT-OAUTH429-POLICY-20261202.md](../../docs/QUYA-ACCOUNT-OAUTH429-POLICY-20261202.md) |  |
| A | [docs/QUYA-CODEX-CONTEXT-20261121.md](../../docs/QUYA-CODEX-CONTEXT-20261121.md) |  |
| A | [docs/QUYA-CTX-POOL-HTTP-WS.md](../../docs/QUYA-CTX-POOL-HTTP-WS.md) |  |
| A | [docs/QUYA-CUSTOMIZATIONS.md](../../docs/QUYA-CUSTOMIZATIONS.md) |  |
| A | [docs/QUYA-ENCRYPTED-CONTENT-20261206.md](../../docs/QUYA-ENCRYPTED-CONTENT-20261206.md) |  |
| A | [docs/QUYA-GEMINI-NEON-20261121.md](../../docs/QUYA-GEMINI-NEON-20261121.md) |  |
| A | [docs/QUYA-OAUTH429-BOUNDED-RETRY-20261201.md](../../docs/QUYA-OAUTH429-BOUNDED-RETRY-20261201.md) |  |
| A | [docs/QUYA-SHARED-REDIS-20261121.md](../../docs/QUYA-SHARED-REDIS-20261121.md) |  |
| A | [docs/QUYA-UPSTREAM-0.2.24-20261120.md](../../docs/QUYA-UPSTREAM-0.2.24-20261120.md) |  |
| A | [docs/QUYA-UPSTREAM-0.2.25-SUBSCRIPTION-RESET-20261124.md](../../docs/QUYA-UPSTREAM-0.2.25-SUBSCRIPTION-RESET-20261124.md) |  |
| A | [docs/QUYA-UPSTREAM-0.2.26-20261130.md](../../docs/QUYA-UPSTREAM-0.2.26-20261130.md) |  |
| A | [docs/QUYA-UPSTREAM-0.2.27-20261202.md](../../docs/QUYA-UPSTREAM-0.2.27-20261202.md) |  |
| A | [docs/UPSTREAM-0.2.23-MERGE-20261118.md](../../docs/UPSTREAM-0.2.23-MERGE-20261118.md) |  |
| M | [docs/channel-monitor-v2-safe-defaults.md](../../docs/channel-monitor-v2-safe-defaults.md) | 仅行尾格式 |
| A | [docs/quya-zero-added-prompts.md](../../docs/quya-zero-added-prompts.md) |  |
| A | [docs/quya/HISTORY.md](../../docs/quya/HISTORY.md) |  |
| A | [docs/quya/MERGE-GUIDE.md](../../docs/quya/MERGE-GUIDE.md) |  |
| A | [docs/quya/README.md](../../docs/quya/README.md) |  |
| A | [docs/quya/REGISTER.md](../../docs/quya/REGISTER.md) |  |
| A | [docs/quya/UPSTREAM-DIFF-MANIFEST.md](../../docs/quya/UPSTREAM-DIFF-MANIFEST.md) |  |
| A | [docs/quya/changes/2026-12-06-encrypted-recovery.md](../../docs/quya/changes/2026-12-06-encrypted-recovery.md) |  |
| A | [docs/quya/changes/2026-12-07-too-many.md](../../docs/quya/changes/2026-12-07-too-many.md) |  |
| A | [docs/quya/changes/2026-12-10-upstream-v0.2.28.md](../../docs/quya/changes/2026-12-10-upstream-v0.2.28.md) |  |
| A | [docs/quya/changes/2026-12-11-account-proxy-pool.md](../../docs/quya/changes/2026-12-11-account-proxy-pool.md) |  |
| A | [docs/quya/changes/2026-12-12-gateway-timeouts.md](../../docs/quya/changes/2026-12-12-gateway-timeouts.md) |  |
| A | [docs/quya/changes/2026-12-12-gpt63-astra.md](../../docs/quya/changes/2026-12-12-gpt63-astra.md) |  |
| A | [docs/quya/changes/TEMPLATE.md](../../docs/quya/changes/TEMPLATE.md) |  |

## 仓库根文件及其他

| 状态 | 路径 | 说明 |
| --- | --- | --- |
| M | [.gitignore](../../.gitignore) |  |
| M | [tools/check_pnpm_audit_exceptions.py](../../tools/check_pnpm_audit_exceptions.py) | 仅行尾格式 |
