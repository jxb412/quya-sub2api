//go:build unit

package service

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGPT63AstraCatalogAndDiscovery(t *testing.T) {
	const model = openai.GPT63AstraModel
	require.Contains(t, openai.DefaultModelIDs(), model)
	descriptor := newConfiguredCodexModelDescriptor(model)
	require.Equal(t, "low", *descriptor.DefaultReasoningLevel)
	require.EqualValues(t, 272000, descriptor.ContextWindow)
	require.EqualValues(t, 872000, descriptor.MaxContextWindow)
	require.Equal(t, openai.CodexBaseInstructionsForModel(model), descriptor.ModelMessages.InstructionsTemplate)
	require.NotEmpty(t, descriptor.ModelMessages.InstructionsTemplate)
	body, err := json.Marshal(descriptor)
	require.NoError(t, err)
	require.Equal(t, `["low","medium","high","xhigh","max","ultra","persistent"]`, gjson.GetBytes(body, "supported_reasoning_levels.#.effort").Raw)
	require.Equal(t, `["priority"]`, gjson.GetBytes(body, "service_tiers.#.id").Raw)
	require.False(t, openAIModelSupportsUltrafast(model))
	require.Empty(t, normalizeKnownOpenAICodexModel(model+"-preview"))
	restricted := Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{"model_mapping": map[string]any{model: model, model + "-high": "manual-alias"}}}
	require.True(t, restricted.IsModelSupported(model+"-max"))
	require.Equal(t, model, restricted.GetMappedModel(model+"-max"))
	require.Equal(t, "manual-alias", restricted.GetMappedModel(model+"-high"))
	require.False(t, restricted.IsModelSupported(model+"-preview"))

	key := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	live := []byte(`{"models":[{"slug":"gpt-6.3-astra","context_window":123456,"supported_reasoning_levels":[{"effort":"high","description":"live"}],"input_modalities":["text"]}]}`)
	body, err = completeAPIKeyCodexModelsManifestMetadata(live, true, key)
	require.NoError(t, err)
	require.EqualValues(t, 123456, gjson.GetBytes(body, "models.0.context_window").Int())
	require.Equal(t, `["high"]`, gjson.GetBytes(body, "models.0.supported_reasoning_levels.#.effort").Raw)
	require.Equal(t, `["text"]`, gjson.GetBytes(body, "models.0.input_modalities").Raw)
}

func TestGPT63AstraForwardReasoning(t *testing.T) {
	const model = openai.GPT63AstraModel
	for _, mode := range []string{"low", "medium", "high", "xhigh", "max"} {
		require.NoError(t, openai.ValidateGPT63ReasoningEffort(model, mode))
		require.Equal(t, model, normalizeKnownOpenAICodexModel("openai/"+model+"-"+mode))
	}
	for _, invalid := range []string{"minimal", "none", "ultra", "persistent"} {
		require.Error(t, openai.ValidateGPT63ReasoningEffort(model, invalid))
	}
	for _, path := range []string{"/v1/responses", "/v1/chat/completions", "/v1/messages"} {
		t.Run(path, func(t *testing.T) {
			body := `{"model":"gpt-6.3-astra-max","messages":[{"role":"user","content":"hi"}]}`
			if path == "/v1/responses" {
				body = `{"model":"gpt-6.3-astra-max","input":"hello"}`
			}
			payload := forwardStableInstructionsPayload(t, model, "http", path, body, "")
			require.Equal(t, "max", payload["reasoning"].(map[string]any)["effort"])
		})
	}
	body := []byte(`{"model":"gpt-6.3-astra-max","messages":[{"role":"user","content":"hi"}]}`)
	capped, _, err := ApplyOpenAIReasoningEffortPolicy(body, "medium", nil, ReasoningEffortOverLimitDowngrade)
	require.NoError(t, err)
	require.Equal(t, "medium", gjson.GetBytes(capped, "reasoning_effort").String())
	_, _, err = ApplyOpenAIReasoningEffortPolicy(body, "medium", nil, ReasoningEffortOverLimitDeny)
	require.Error(t, err)

	persistent := `{"model":"gpt-6.3-astra","input":"hello","reasoning":{"experimental":{"persistent":{"deadline":"24h"}}},"tools":[{"type":"clock"}]}`
	payload := forwardStableInstructionsPayload(t, model, "http", "/v1/responses", persistent, "", func(_ *OpenAIGatewayService, a *Account, _ *gin.Context) {
		a.Type = AccountTypeAPIKey
		a.Credentials = map[string]any{"api_key": "local-test", "base_url": "https://unused.example", "api_protocol": APIProtocolResponses}
	})
	require.Equal(t, map[string]any{"experimental": map[string]any{"persistent": map[string]any{"deadline": "24h"}}}, payload["reasoning"])
	require.Contains(t, payload["tools"], map[string]any{"type": "clock"})
	require.Error(t, validateGPT61RawEffort([]byte(`{"reasoning":{"effort":"high","experimental":{"persistent":{"deadline":"24h"}}}}`), model))
}
