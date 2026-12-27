//go:build unit

package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestGPT63AstraCharges(t *testing.T) {
	bundled := gpt62CatalogForTest(t)
	require.NotNil(t, bundled.GetIdentifiedModelPricing("gpt-6.3-astra"))
	stale := &PricingService{pricingData: map[string]*LiteLLMModelPricing{
		"gpt-6.3": {InputCostPerToken: 1}, "gpt-6.2-astra": {OutputCostPerToken: 1},
	}}
	for source, catalog := range map[string]*PricingService{"bundled": bundled, "stale": stale, "no_catalog": nil} {
		t.Run(source, func(t *testing.T) {
			billing := NewBillingService(&config.Config{}, catalog)
			require.True(t, billing.HasIdentifiedPositiveTokenPricing("gpt-6.3-astra"))
			require.False(t, billing.HasIdentifiedTokenPricing("gpt-6.3-astra-preview"))
			for _, input := range []int{270_000, 270_001} {
				long := input > 270_000 // Including the 1,000 cached and 1,000 written tokens.
				inputScale, outputScale := 1.0, 1.0
				if long {
					inputScale, outputScale = 2, 1.5
				}
				for tier, scale := range map[string]float64{"default": 1, "priority": 2} {
					cost, err := billing.CalculateCostWithServiceTier("gpt-6.3-astra", UsageTokens{
						InputTokens: input, OutputTokens: 500, CacheReadTokens: 1000,
						CacheCreationTokens: 1000, CacheCreation30mTokens: 250, CacheCreation12hTokens: 750,
					}, 1, tier)
					require.NoError(t, err)
					require.Equal(t, long, cost.LongContextBillingApplied)
					require.InDelta(t, float64(input)*8e-6*inputScale*scale, cost.InputCost, 1e-12)
					require.InDelta(t, 500*40e-6*outputScale*scale, cost.OutputCost, 1e-12)
					require.InDelta(t, 1000*.4e-6*inputScale*scale, cost.CacheReadCost, 1e-12)
					require.InDelta(t, (250*10e-6+750*20e-6)*inputScale*scale, cost.CacheCreationCost, 1e-12)
				}
			}
		})
	}
}

func TestGPT63AstraUsesExactRemoteAndCustomPrices(t *testing.T) {
	// Deliberately different from the bundled card, including a 12h priority
	// rate that cannot be derived from the short-write multiplier.
	body := []byte(`{"deployment":{"alias_of":"astra-latest"},"astra-latest":{"alias_of":"gpt-6.3-astra"},"gpt-6.3-astra":{
		"input_cost_per_token":0.000009, "input_cost_per_token_priority":0.000012,
		"output_cost_per_token":0.000045, "cache_read_input_token_cost":0.000001,
		"cache_creation_input_token_cost":0.00001, "cache_creation_input_token_cost_priority":0.00002,
		"cache_creation_input_token_cost_above_12hr":0.000023, "cache_creation_input_token_cost_above_12hr_priority":0.000051
	}}`)
	cfg := &config.Config{}
	cfg.Pricing.FallbackFile = filepath.Join("..", "..", "resources", "model-pricing", "model_prices_and_context_window.json")
	cfg.Pricing.OverrideFile = filepath.Join(t.TempDir(), "prices.json")
	require.NoError(t, os.WriteFile(cfg.Pricing.OverrideFile, []byte(`{"gpt-6.3-astra":{"cache_read_input_token_cost":0}}`), 0600))
	s := &PricingService{cfg: cfg}
	var err error
	s.pricingData, _, err = s.buildPricingData(body)
	require.NoError(t, err)
	billing := NewBillingService(cfg, s)
	usage := UsageTokens{InputTokens: 1000, OutputTokens: 100, CacheReadTokens: 250, CacheCreationTokens: 1000, CacheCreation12hTokens: 1000}
	for _, model := range []string{"gpt-6.3-astra", "gpt-6.3-astra-high", "gpt-6.3-astra-2026-12-11", "deployment"} {
		cost, err := billing.CalculateCost(model, usage, 1)
		require.NoError(t, err)
		require.InDelta(t, .009, cost.InputCost, 1e-12)
		require.InDelta(t, .023, cost.CacheCreationCost, 1e-12)
		// Official Fast policy enforces 2x input, even with a stale priority input rate.
		cost, err = billing.CalculateCostWithServiceTier(model, usage, 1, "priority")
		require.NoError(t, err)
		require.InDelta(t, .018, cost.InputCost, 1e-12)
		require.InDelta(t, .051, cost.CacheCreationCost, 1e-12)
		require.Zero(t, cost.CacheReadCost)
		// An explicit operator rate owns the 12h price, including zero.
		cost, err = billing.calculateCostInternal(model, usage, 1, "priority", &ChannelModelPricing{CacheWrite12hPrice: new(0.0)})
		require.NoError(t, err)
		require.Zero(t, cost.CacheCreationCost)

		base, err := billing.GetModelPricing(model)
		require.NoError(t, err)
		scaled := intervalToModelPricing(&PricingInterval{CacheWriteMultiplier: new(0.5)}, base, nil)
		require.InDelta(t, .0255, billing.computeTokenBreakdown(scaled, usage, 1, "priority", false).CacheCreationCost, 1e-12)
		free := intervalToModelPricing(&PricingInterval{CacheWritePrice: new(0.0)}, base, nil)
		require.Zero(t, billing.computeTokenBreakdown(free, usage, 1, "priority", false).CacheCreationCost)
	}
}
