//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOpenAISelectAccountForModelWithExclusions_ChannelMappedRestrictionRejectsEarly(t *testing.T) {
	t.Parallel()

	channelSvc := newTestChannelService(makeStandardRepo(Channel{
		ID:                 1,
		Status:             StatusActive,
		GroupIDs:           []int64{10},
		RestrictModels:     true,
		BillingModelSource: BillingModelSourceChannelMapped,
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformOpenAI, Models: []string{"gpt-4o"}},
		},
		ModelMapping: map[string]map[string]string{
			PlatformOpenAI: {"gpt-4.1": "o3-mini"},
		},
	}, map[int64]string{10: PlatformOpenAI}))

	svc := &OpenAIGatewayService{
		accountRepo: stubOpenAIAccountRepo{accounts: []Account{
			{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true},
		}},
		channelService: channelSvc,
	}

	groupID := int64(10)
	_, err := svc.SelectAccountForModelWithExclusions(context.Background(), &groupID, "", "gpt-4.1", nil)
	require.ErrorIs(t, err, ErrNoAvailableAccounts)
	require.ErrorIs(t, err, ErrChannelModelRestricted)
	require.Contains(t, err.Error(), "channel pricing restriction")
}

func TestOpenAISelectAccountForModelWithExclusions_UpstreamRestrictionSkipsDisallowedAccount(t *testing.T) {
	t.Parallel()

	channelSvc := newTestChannelService(makeStandardRepo(Channel{
		ID:                 1,
		Status:             StatusActive,
		GroupIDs:           []int64{10},
		RestrictModels:     true,
		BillingModelSource: BillingModelSourceUpstream,
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformOpenAI, Models: []string{"o3-mini"}},
		},
	}, map[int64]string{10: PlatformOpenAI}))

	svc := &OpenAIGatewayService{
		accountRepo: stubOpenAIAccountRepo{accounts: []Account{
			{
				ID:          1,
				Platform:    PlatformOpenAI,
				Status:      StatusActive,
				Schedulable: true,
				Priority:    10,
				Credentials: map[string]any{
					"model_mapping": map[string]any{"gpt-4.1": "gpt-4o"},
				},
			},
			{
				ID:          2,
				Platform:    PlatformOpenAI,
				Status:      StatusActive,
				Schedulable: true,
				Priority:    20,
				Credentials: map[string]any{
					"model_mapping": map[string]any{"gpt-4.1": "o3-mini"},
				},
			},
		}},
		channelService: channelSvc,
	}

	groupID := int64(10)
	account, err := svc.SelectAccountForModelWithExclusions(context.Background(), &groupID, "", "gpt-4.1", nil)
	require.NoError(t, err)
	require.NotNil(t, account)
	require.Equal(t, int64(2), account.ID)
}

func TestIsUpstreamModelRestrictedByChannel_CompactMappingMatchesForwardPath(t *testing.T) {
	t.Parallel()

	account := &Account{
		Platform: PlatformOpenAI,
		Credentials: map[string]any{
			"model_mapping":         map[string]any{"gpt-5.4-channel": "gpt-5.4-account"},
			"compact_model_mapping": map[string]any{"gpt-5.4-account": "gpt-5.4-compact"},
		},
	}
	tests := []struct {
		name                   string
		allowedUpstreamModel   string
		useCompactModelMapping bool
	}{
		{
			name:                   "legacy compact applies compact mapping after channel and account mapping",
			allowedUpstreamModel:   "gpt-5.4-compact",
			useCompactModelMapping: true,
		},
		{
			name:                   "native v2 stops after channel and account mapping",
			allowedUpstreamModel:   "gpt-5.4-account",
			useCompactModelMapping: false,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			channelSvc := newTestChannelService(makeStandardRepo(Channel{
				ID:                 1,
				Status:             StatusActive,
				GroupIDs:           []int64{10},
				RestrictModels:     true,
				BillingModelSource: BillingModelSourceUpstream,
				ModelPricing: []ChannelModelPricing{
					{Platform: PlatformOpenAI, Models: []string{tt.allowedUpstreamModel}},
				},
				ModelMapping: map[string]map[string]string{
					PlatformOpenAI: {"gpt-5.4": "gpt-5.4-channel"},
				},
			}, map[int64]string{10: PlatformOpenAI}))
			svc := &OpenAIGatewayService{channelService: channelSvc}
			mapping := channelSvc.ResolveChannelMapping(context.Background(), 10, "gpt-5.4")
			require.True(t, mapping.Mapped)
			require.Equal(t, "gpt-5.4-channel", mapping.MappedModel)

			ctx := WithOpenAIForwardModel(
				context.Background(),
				mapping.MappedModel,
				tt.useCompactModelMapping,
			)
			require.False(t, svc.isUpstreamModelRestrictedByChannel(
				ctx, 10, account, "gpt-5.4", true,
			))
			require.True(t, svc.isUpstreamModelRestrictedByChannel(
				context.Background(), 10, account, "gpt-5.4", true,
			), "without the forward-model context the restriction check follows a different chain")
		})
	}
}

func TestIsUpstreamModelRestrictedByChannel_PassthroughMatchesForwardPath(t *testing.T) {
	t.Parallel()

	account := &Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"model_mapping": map[string]any{"gpt-5.4-channel": "gpt-5.4-account"},
			"compact_model_mapping": map[string]any{
				"gpt-5.4-channel": "gpt-5.4-compact",
			},
		},
		Extra: map[string]any{"openai_passthrough": true},
	}
	tests := []struct {
		name                   string
		allowedUpstreamModel   string
		useCompactModelMapping bool
	}{
		{
			name:                   "native v2 keeps channel-mapped model and ignores normal account mapping",
			allowedUpstreamModel:   "gpt-5.4-channel",
			useCompactModelMapping: false,
		},
		{
			name:                   "legacy compact applies compact mapping to channel-mapped model",
			allowedUpstreamModel:   "gpt-5.4-compact",
			useCompactModelMapping: true,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			channelSvc := newTestChannelService(makeStandardRepo(Channel{
				ID:                 1,
				Status:             StatusActive,
				GroupIDs:           []int64{10},
				RestrictModels:     true,
				BillingModelSource: BillingModelSourceUpstream,
				ModelPricing: []ChannelModelPricing{
					{Platform: PlatformOpenAI, Models: []string{tt.allowedUpstreamModel}},
				},
				ModelMapping: map[string]map[string]string{
					PlatformOpenAI: {"gpt-5.4": "gpt-5.4-channel"},
				},
			}, map[int64]string{10: PlatformOpenAI}))
			svc := &OpenAIGatewayService{channelService: channelSvc}
			mapping := channelSvc.ResolveChannelMapping(context.Background(), 10, "gpt-5.4")
			require.True(t, mapping.Mapped)
			require.Equal(t, "gpt-5.4-channel", mapping.MappedModel)

			ctx := WithOpenAIForwardModel(
				context.Background(),
				mapping.MappedModel,
				tt.useCompactModelMapping,
			)
			require.False(t, svc.isUpstreamModelRestrictedByChannel(
				ctx, 10, account, "gpt-5.4", true,
			))
		})
	}
}

func TestIsUpstreamModelRestrictedByChannel_PassthroughFlagWithRawChatFallbackMatchesForwardPath(t *testing.T) {
	t.Parallel()

	account := &Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"model_mapping": map[string]any{"gpt-5.4-channel": "gpt-5.4-account"},
			"compact_model_mapping": map[string]any{
				"gpt-5.4-account": "gpt-5.4-compact",
			},
		},
		Extra: map[string]any{
			"openai_passthrough":         true,
			"openai_responses_supported": false,
		},
	}

	for _, useCompactModelMapping := range []bool{false, true} {
		useCompactModelMapping := useCompactModelMapping
		name := "native v2"
		if useCompactModelMapping {
			name = "legacy compact"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			channelSvc := newTestChannelService(makeStandardRepo(Channel{
				ID:                 1,
				Status:             StatusActive,
				GroupIDs:           []int64{10},
				RestrictModels:     true,
				BillingModelSource: BillingModelSourceUpstream,
				ModelPricing: []ChannelModelPricing{
					{Platform: PlatformOpenAI, Models: []string{"gpt-5.4-account"}},
				},
				ModelMapping: map[string]map[string]string{
					PlatformOpenAI: {"gpt-5.4": "gpt-5.4-channel"},
				},
			}, map[int64]string{10: PlatformOpenAI}))
			svc := &OpenAIGatewayService{channelService: channelSvc}
			ctx := WithOpenAIForwardModel(
				context.Background(),
				"gpt-5.4-channel",
				useCompactModelMapping,
			)

			require.False(t, svc.isUpstreamModelRestrictedByChannel(
				ctx, 10, account, "gpt-5.4", true,
			))
		})
	}
}

func TestIsUpstreamModelRestrictedByChannel_ForwardModelContextMatchesNormalForwardPath(t *testing.T) {
	t.Parallel()

	account := &Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"model_mapping": map[string]any{"gpt-5.4-channel": "gpt-5.4-account"},
		},
		Extra: map[string]any{
			"openai_passthrough":         true,
			"openai_responses_supported": false,
		},
	}
	channelSvc := newTestChannelService(makeStandardRepo(Channel{
		ID:                 1,
		Status:             StatusActive,
		GroupIDs:           []int64{10},
		RestrictModels:     true,
		BillingModelSource: BillingModelSourceUpstream,
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformOpenAI, Models: []string{"gpt-5.4-account"}},
		},
		ModelMapping: map[string]map[string]string{
			PlatformOpenAI: {"gpt-5.4": "gpt-5.4-channel"},
		},
	}, map[int64]string{10: PlatformOpenAI}))
	svc := &OpenAIGatewayService{channelService: channelSvc}
	ctx := WithOpenAIForwardModel(context.Background(), "gpt-5.4-channel", false)

	require.False(t, svc.isUpstreamModelRestrictedByChannel(
		ctx, 10, account, "gpt-5.4", false,
	))
}

func TestOpenAISelectAccountForModelWithExclusions_StickyRestrictedUpstreamFallsBack(t *testing.T) {
	t.Parallel()

	channelSvc := newTestChannelService(makeStandardRepo(Channel{
		ID:                 1,
		Status:             StatusActive,
		GroupIDs:           []int64{10},
		RestrictModels:     true,
		BillingModelSource: BillingModelSourceUpstream,
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformOpenAI, Models: []string{"o3-mini"}},
		},
	}, map[int64]string{10: PlatformOpenAI}))

	cache := &stubGatewayCache{
		sessionBindings: map[string]int64{"openai:sticky-session": 1},
	}
	svc := &OpenAIGatewayService{
		accountRepo: stubOpenAIAccountRepo{accounts: []Account{
			{
				ID:          1,
				Platform:    PlatformOpenAI,
				Status:      StatusActive,
				Schedulable: true,
				Priority:    10,
				Credentials: map[string]any{
					"model_mapping": map[string]any{"gpt-4.1": "gpt-4o"},
				},
			},
			{
				ID:          2,
				Platform:    PlatformOpenAI,
				Status:      StatusActive,
				Schedulable: true,
				Priority:    20,
				Credentials: map[string]any{
					"model_mapping": map[string]any{"gpt-4.1": "o3-mini"},
				},
			},
		}},
		channelService: channelSvc,
		cache:          cache,
	}

	groupID := int64(10)
	account, err := svc.SelectAccountForModelWithExclusions(context.Background(), &groupID, "sticky-session", "gpt-4.1", nil)
	require.NoError(t, err)
	require.NotNil(t, account)
	require.Equal(t, int64(2), account.ID)
	require.Equal(t, 1, cache.deletedSessions["openai:sticky-session"])
	require.Equal(t, int64(2), cache.sessionBindings["openai:sticky-session"])
}

func TestOpenAISelectAccount_UpstreamRestrictionSentinelOnlyWhenAllCapableRestricted(t *testing.T) {
	t.Parallel()

	channelSvc := newTestChannelService(makeStandardRepo(Channel{
		ID:                 1,
		Status:             StatusActive,
		GroupIDs:           []int64{10},
		RestrictModels:     true,
		BillingModelSource: BillingModelSourceUpstream,
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformOpenAI, Models: []string{"o3-mini"}},
		},
	}, map[int64]string{10: PlatformOpenAI}))

	groupID := int64(10)

	t.Run("pricing_requires_an_otherwise_capable_account", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			capability OpenAIEndpointCapability
			transport  OpenAIUpstreamTransport
			video      bool
			compact    bool
			imageTier  string
			upstream   string
			restricted bool
		}{
			{name: "video_disabled", capability: OpenAIEndpointCapabilityCodexVideoRead, upstream: "gpt-4o"},
			{name: "video_spark", capability: OpenAIEndpointCapabilityCodexVideoRead, video: true, upstream: "gpt-5.3-codex-spark"},
			{name: "http_only", transport: OpenAIUpstreamTransportResponsesWebsocketV2Ingress, upstream: "gpt-4o"},
			{name: "compact_disabled", compact: true, upstream: "gpt-4o"},
			{name: "image_size_unsupported", imageTier: ImageBillingSize4K, upstream: "gpt-4o"},
			{name: "image_size_supported_but_restricted", imageTier: ImageBillingSize1K, upstream: "gpt-4o", restricted: true},
			{name: "video_capable_but_restricted", capability: OpenAIEndpointCapabilityCodexVideoRead, video: true, upstream: "gpt-4o", restricted: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				svc := &OpenAIGatewayService{
					accountRepo: stubOpenAIAccountRepo{accounts: []Account{{
						ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
						GroupIDs:    []int64{groupID},
						Credentials: map[string]any{"model_mapping": map[string]any{"gpt-4.1": tc.upstream}},
						Extra: map[string]any{
							featureKeyCodexVideoReadBridge:   tc.video,
							"openai_compact_supported":       false,
							AccountExtraOpenAIImageSizeTiers: []string{ImageBillingSize1K},
						},
					}}},
					channelService: channelSvc,
				}
				scheduler := &defaultOpenAIAccountScheduler{service: svc}
				ctx := svc.withOpenAIVideoSchedulingChannelContext(context.Background(), &groupID)
				if tc.imageTier != "" {
					ctx = context.WithValue(ctx, openAIImageSizePassCtxKey{}, &openAIImageSizePass{tier: tc.imageTier})
				}
				_, _, _, _, err := scheduler.selectByLoadBalance(ctx, OpenAIAccountScheduleRequest{
					GroupID: &groupID, Platform: PlatformOpenAI, RequestedModel: "gpt-4.1",
					RequiredCapability: tc.capability, RequiredTransport: tc.transport, RequireCompact: tc.compact,
				})
				require.ErrorIs(t, err, ErrNoAvailableAccounts)
				if tc.restricted {
					require.ErrorIs(t, err, ErrChannelModelRestricted)
				} else {
					require.NotErrorIs(t, err, ErrChannelModelRestricted)
				}
			})
		}
	})

	t.Run("all_capable_accounts_restricted_returns_channel_restricted_sentinel", func(t *testing.T) {
		svc := &OpenAIGatewayService{
			accountRepo: stubOpenAIAccountRepo{accounts: []Account{
				{
					ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true,
					Credentials: map[string]any{"model_mapping": map[string]any{"gpt-4.1": "gpt-4o"}},
				},
			}},
			channelService: channelSvc,
		}
		_, err := svc.SelectAccountForModelWithExclusions(context.Background(), &groupID, "", "gpt-4.1", nil)
		require.ErrorIs(t, err, ErrNoAvailableAccounts)
		require.ErrorIs(t, err, ErrChannelModelRestricted)
	})

	t.Run("unrestricted_account_excluded_does_not_return_channel_restricted_sentinel", func(t *testing.T) {
		svc := &OpenAIGatewayService{
			accountRepo: stubOpenAIAccountRepo{accounts: []Account{
				{
					ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Priority: 10,
					Credentials: map[string]any{"model_mapping": map[string]any{"gpt-4.1": "gpt-4o"}},
				},
				{
					ID: 2, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Priority: 20,
					Credentials: map[string]any{"model_mapping": map[string]any{"gpt-4.1": "o3-mini"}},
				},
			}},
			channelService: channelSvc,
		}
		_, err := svc.SelectAccountForModelWithExclusions(context.Background(), &groupID, "", "gpt-4.1", map[int64]struct{}{2: {}})
		require.ErrorIs(t, err, ErrNoAvailableAccounts)
		require.NotErrorIs(t, err, ErrChannelModelRestricted)
	})

	t.Run("unrestricted_account_rate_limited_does_not_return_channel_restricted_sentinel", func(t *testing.T) {
		resetAt := time.Now().Add(5 * time.Minute)
		repo := &mockAccountRepoForPlatform{
			accounts: []Account{
				{
					ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Priority: 10,
					AccountGroups: []AccountGroup{{GroupID: groupID}},
					Credentials:   map[string]any{"model_mapping": map[string]any{"gpt-4.1": "gpt-4o"}},
				},
				{
					ID: 2, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Priority: 20,
					RateLimitResetAt: &resetAt,
					AccountGroups:    []AccountGroup{{GroupID: groupID}},
					Credentials:      map[string]any{"model_mapping": map[string]any{"gpt-4.1": "o3-mini"}},
				},
			},
			accountsByID: map[int64]*Account{},
		}
		svc := &OpenAIGatewayService{
			accountRepo:    repo,
			channelService: channelSvc,
			cfg:            testConfig(),
		}
		_, err := svc.SelectAccountForModelWithExclusions(context.Background(), &groupID, "", "gpt-4.1", nil)
		require.ErrorIs(t, err, ErrNoAvailableAccounts)
		require.NotErrorIs(t, err, ErrChannelModelRestricted, "transiently rate-limited unrestricted account must prevent false 404")
	})

	t.Run("unrestricted_peer_must_accept_the_current_request", func(t *testing.T) {
		svc := &OpenAIGatewayService{
			accountRepo: stubOpenAIAccountRepo{accounts: []Account{
				{
					ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
					GroupIDs:    []int64{groupID},
					Credentials: map[string]any{"model_mapping": map[string]any{"gpt-4.1": "gpt-4o"}},
				},
				{
					ID: 2, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true,
					GroupIDs:    []int64{groupID},
					Credentials: map[string]any{"model_mapping": map[string]any{"gpt-4.1": "o3-mini"}},
					Extra:       map[string]any{"openai_disable_sync": true, "openai_responses_only": true},
				},
			}},
			channelService: channelSvc,
		}
		stream := WithOpenAIInboundRequestPolicy(context.Background(), OpenAIInboundProtocolResponses, nil, RequestTypeStream)
		for name, ctx := range map[string]context.Context{
			"sync":             WithOpenAIInboundRequestPolicy(context.Background(), OpenAIInboundProtocolResponses, nil, RequestTypeSync),
			"chat":             WithOpenAIInboundRequestPolicy(context.Background(), OpenAIInboundProtocolChatCompletions, nil, RequestTypeStream),
			"api_key_fallback": WithOpenAIOAuth429FallbackGroup(stream, &groupID),
		} {
			t.Run(name, func(t *testing.T) {
				_, err := svc.SelectAccountForModelWithExclusions(ctx, &groupID, "", "gpt-4.1", nil)
				require.ErrorIs(t, err, ErrChannelModelRestricted)
			})
		}

		account, err := svc.SelectAccountForModelWithExclusions(stream, &groupID, "", "gpt-4.1", nil)
		require.NoError(t, err)
		require.Equal(t, int64(2), account.ID)
	})

	t.Run("unrestricted_account_disabled_returns_channel_restricted_sentinel", func(t *testing.T) {
		repo := &mockAccountRepoForPlatform{
			accounts: []Account{
				{
					ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Priority: 10,
					AccountGroups: []AccountGroup{{GroupID: groupID}},
					Credentials:   map[string]any{"model_mapping": map[string]any{"gpt-4.1": "gpt-4o"}},
				},
				{
					ID: 2, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: false, Priority: 20,
					AccountGroups: []AccountGroup{{GroupID: groupID}},
					Credentials:   map[string]any{"model_mapping": map[string]any{"gpt-4.1": "o3-mini"}},
				},
			},
			accountsByID: map[int64]*Account{},
		}
		svc := &OpenAIGatewayService{
			accountRepo:    repo,
			channelService: channelSvc,
			cfg:            testConfig(),
		}
		_, err := svc.SelectAccountForModelWithExclusions(context.Background(), &groupID, "", "gpt-4.1", nil)
		require.ErrorIs(t, err, ErrNoAvailableAccounts)
		require.ErrorIs(t, err, ErrChannelModelRestricted)
	})

	t.Run("non_composite_allow_all_unrestricted_peer_with_custom_model_does_not_false_404", func(t *testing.T) {
		customChannelSvc := newTestChannelService(makeStandardRepo(Channel{
			ID:                 2,
			Status:             StatusActive,
			GroupIDs:           []int64{10},
			RestrictModels:     true,
			BillingModelSource: BillingModelSourceUpstream,
			ModelPricing: []ChannelModelPricing{
				{Platform: PlatformOpenAI, Models: []string{"claude-custom-alias"}},
			},
		}, map[int64]string{10: PlatformOpenAI}))

		resetAt := time.Now().Add(5 * time.Minute)
		repo := &mockAccountRepoForPlatform{
			accounts: []Account{
				{
					ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 10,
					AccountGroups: []AccountGroup{{GroupID: groupID}},
					Credentials:   map[string]any{"model_mapping": map[string]any{"claude-custom-alias": "gpt-4o"}},
				},
				{
					// Allow-all API key account (no model_mapping) transiently rate-limited:
					// maps claude-custom-alias -> claude-custom-alias (allowed by channel pricing).
					ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 20,
					RateLimitResetAt: &resetAt,
					AccountGroups:    []AccountGroup{{GroupID: groupID}},
				},
			},
			accountsByID: map[int64]*Account{},
		}
		svc := &OpenAIGatewayService{
			accountRepo:    repo,
			channelService: customChannelSvc,
			cfg:            testConfig(),
		}
		_, err := svc.SelectAccountForModelWithExclusions(context.Background(), &groupID, "", "claude-custom-alias", nil)
		require.ErrorIs(t, err, ErrNoAvailableAccounts)
		require.NotErrorIs(t, err, ErrChannelModelRestricted, "non-composite allow-all peer with non-OpenAI-prefixed model name must not trigger false 404")
	})
}
