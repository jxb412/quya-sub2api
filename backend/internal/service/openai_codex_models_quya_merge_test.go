package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// 2026-12-02: v0.2.27 adds an independent hidden-auto-mode policy. Its boolean
// must not replace Quya's zero-added-prompt switch when composing the catalog.
func TestQuyaCodexManifestHiddenAutoModesAndZeroPromptAreIndependent(t *testing.T) {
	for _, keepHidden := range []bool{false, true} {
		for _, zeroPrompt := range []bool{false, true} {
			t.Run(fmt.Sprintf("hidden_%t_zero_%t", keepHidden, zeroPrompt), func(t *testing.T) {
				group := &Group{
					ID: 181, Platform: PlatformOpenAI,
					OpenAIZeroPromptInjection: zeroPrompt,
					CodexModelsManifestConfig: GroupCodexModelsManifestConfig{KeepHiddenAutoModes: keepHidden},
				}
				repo := codexModelsVisibilityAccountRepo{byGroup: map[int64][]Account{
					group.ID: {{
						ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth,
						Status: StatusActive, Schedulable: true,
						Credentials: map[string]any{"model_mapping": map[string]any{"gpt-6.2-sol": "gpt-6.2-sol"}},
					}},
				}}
				svc := &OpenAIGatewayService{accountRepo: repo}
				const source = `{"models":[{"slug":"codex-auto-review","visibility":"hide","model_messages":{"instructions_template":"upstream supplied"}}]}`
				manifest := &OpenAIModelsResponse{Body: []byte(source), ETag: `W/"upstream"`}

				require.NoError(t, svc.MergeGroupConfiguredCodexModels(context.Background(), group, manifest, ""))
				models := gjson.GetBytes(manifest.Body, "models").Array()
				var hidden, generated gjson.Result
				for _, model := range models {
					switch model.Get("slug").String() {
					case "codex-auto-review":
						hidden = model
					case "gpt-6.2-sol":
						generated = model
					}
				}
				require.Equal(t, keepHidden, hidden.Exists())
				if keepHidden {
					require.Equal(t, "hide", hidden.Get("visibility").String())
					require.Equal(t, "upstream supplied", hidden.Get("model_messages.instructions_template").String())
				}
				require.True(t, generated.Exists())
				instructions := generated.Get("model_messages.instructions_template").String()
				if zeroPrompt {
					require.Empty(t, instructions)
					require.Empty(t, generated.Get("base_instructions").String())
				} else {
					require.NotEmpty(t, instructions)
				}
				require.Equal(t, codexModelsManifestBodyETag(manifest.Body), manifest.ETag)
				require.NotEqual(t, `W/"upstream"`, manifest.ETag)
			})
		}
	}
}
