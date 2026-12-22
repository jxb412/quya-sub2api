package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAPIKeyAuthSnapshotZeroPromptInjectionRoundtrip(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		groupID := int64(57)
		free8K := 0.0
		apiKey := &APIKey{
			ID: 83, UserID: 40, GroupID: &groupID, Key: "sk-zero-prompt-roundtrip", Status: StatusActive,
			User: &User{ID: 40, Status: StatusActive},
			Group: &Group{
				ID: groupID, Name: "zero-prompt", Platform: PlatformOpenAI, Status: StatusActive,
				Hydrated: true, OpenAIZeroPromptInjection: enabled, ImagePrice8K: &free8K,
			},
		}
		svc := &APIKeyService{}
		payload, err := json.Marshal(&APIKeyAuthCacheEntry{Snapshot: svc.snapshotFromAPIKey(context.Background(), apiKey)})
		require.NoError(t, err)
		var cached APIKeyAuthCacheEntry
		require.NoError(t, json.Unmarshal(payload, &cached))
		materialized, used, err := svc.applyAuthCacheEntry(apiKey.Key, &cached)
		require.NoError(t, err)
		require.True(t, used)
		require.True(t, materialized.Group.Hydrated)
		require.Equal(t, enabled, materialized.Group.OpenAIZeroPromptInjection)
		require.Equal(t, &free8K, materialized.Group.ImagePrice8K, "an explicit zero price must survive alongside the prompt policy")
	}
}

func TestAPIKeyAuthSnapshotRejectsVersionWithoutZeroPromptInjection(t *testing.T) {
	svc := &APIKeyService{}
	for _, version := range []int{28, 29} {
		apiKey, used, err := svc.applyAuthCacheEntry("sk-legacy-prompt-policy", &APIKeyAuthCacheEntry{
			Snapshot: &APIKeyAuthSnapshot{Version: version},
		})
		require.NoError(t, err)
		require.False(t, used, "refetch v%d snapshots missing the prompt policy or 8K price", version)
		require.Nil(t, apiKey)
	}
}
