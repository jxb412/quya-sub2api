package service

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIEncryptedDiagnosticsSameCiphertextDifferentHistory(t *testing.T) {
	input := make([]any, 0, 29)
	for i := 0; i < 28; i++ {
		input = append(input, map[string]any{
			"type": "function_call_output", "call_id": fmt.Sprintf("call-%d", i),
			"output": []any{map[string]any{"type": "encrypted_content", "data": fmt.Sprintf("c2a-msg-v1:synthetic-%d", i)}},
		})
	}
	encode := func() []byte {
		b, err := json.Marshal(map[string]any{"input": input})
		require.NoError(t, err)
		return b
	}
	before := summarizeOpenAIEncryptedRequest(encode())
	require.True(t, before.ValidJSON)
	require.True(t, before.CountComplete)
	require.False(t, before.Truncated)
	require.Equal(t, 28, before.CiphertextCount)
	require.Len(t, before.Entries, 28)
	require.Equal(t, "input[0].output[0].data", before.Entries[0].Path)
	require.Equal(t, "function_call_output", before.Entries[0].ItemType)

	input[0].(map[string]any)["call_id"] = "different-call"
	afterOwnerChange := summarizeOpenAIEncryptedRequest(encode())
	require.Equal(t, before.CiphertextSetSHA256, afterOwnerChange.CiphertextSetSHA256)
	require.NotEqual(t, before.StructureSHA256, afterOwnerChange.StructureSHA256)
	require.NotEqual(t, before.Entries[0].OwnerSHA256, afterOwnerChange.Entries[0].OwnerSHA256)

	input = append(input, map[string]any{"type": "function_call", "id": "fc-new", "call_id": "call-new", "name": "run", "arguments": `{}`})
	afterHistoryChange := summarizeOpenAIEncryptedRequest(encode())
	require.Equal(t, afterOwnerChange.CiphertextSetSHA256, afterHistoryChange.CiphertextSetSHA256)
	require.NotEqual(t, afterOwnerChange.StructureSHA256, afterHistoryChange.StructureSHA256)
}

func TestOpenAIEncryptedDiagnosticsAllCarriers(t *testing.T) {
	payload := []byte(`{"input":[
		{"type":"reasoning","encrypted_content":"synthetic-r"},
		{"type":"function_call","encrypted_function_args":["synthetic-a","synthetic-b"]},
		{"type":"function_call","encrypted_function_args":"synthetic-c"},
		{"type":"agent_message","id":"amsg-test","content":[{"type":"encrypted_content","encrypted_content":"synthetic-d"}]},
		{"type":"function_call_output","call_id":"call-test","output":[{"type":"encrypted_content","data":"synthetic-e"}]},
		{"type":"message","content":[{"type":"input_text","text":"plain"}]}
	]}`)
	summary := summarizeOpenAIEncryptedRequest(payload)
	require.Equal(t, 6, summary.CiphertextCount)
	require.True(t, summary.CountComplete)
	require.False(t, summary.Truncated)
	require.Equal(t, "input[1].encrypted_function_args[0]", summary.Entries[1].Path)
	require.Equal(t, "input[3].content[0].encrypted_content", summary.Entries[4].Path)
	require.Equal(t, "agent_message", summary.Entries[4].ItemType)
	require.Equal(t, "input[4].output[0].data", summary.Entries[5].Path)
}

func TestOpenAIEncryptedDiagnosticsDoesNotExposeSensitiveValues(t *testing.T) {
	payload := []byte(`{"input":[{
		"type":"private-type-secret","id":"private-id-secret","call_id":"private-call-secret","namespace":"private-namespace-secret",
		"private-field-secret":{"type":"encrypted_content","data":"c2a-msg-v1:private-cipher-secret"},
		"output":"private-tool-result-secret","text":"private-prompt-secret","api_key":"sk-private-test-secret"
	}]}`)
	summary := summarizeOpenAIEncryptedRequest(payload)
	require.Equal(t, 1, summary.CiphertextCount)
	require.Equal(t, "unknown", summary.Entries[0].ItemType)
	require.Equal(t, "input[0].fields[5].data", summary.Entries[0].Path)
	encoded, err := json.Marshal(summary)
	require.NoError(t, err)
	for _, secret := range []string{"private-type-secret", "private-id-secret", "private-call-secret", "private-namespace-secret", "private-field-secret", "private-cipher-secret", "private-tool-result-secret", "private-prompt-secret", "sk-private-test-secret", "c2a-msg-v1:"} {
		require.NotContains(t, string(encoded), secret)
	}
	require.Len(t, summary.Entries[0].CiphertextSHA256, 64)
	require.Len(t, summary.Entries[0].OwnerSHA256, 64)
}

func TestOpenAIEncryptedDiagnosticsBounds(t *testing.T) {
	t.Run("entry cap retains exact scanned count but no complete fingerprint", func(t *testing.T) {
		items := make([]string, 65)
		for i := range items {
			items[i] = fmt.Sprintf(`{"type":"reasoning","encrypted_content":"synthetic-%d"}`, i)
		}
		summary := summarizeOpenAIEncryptedRequest([]byte(`{"input":[` + strings.Join(items, ",") + `]}`))
		require.Equal(t, 65, summary.CiphertextCount)
		require.Len(t, summary.Entries, 64)
		require.True(t, summary.Truncated)
		require.True(t, summary.CountComplete)
		require.Empty(t, summary.StructureSHA256)
		require.Empty(t, summary.CiphertextSetSHA256)
	})
	t.Run("depth cap", func(t *testing.T) {
		payload := []byte(`{"input":` + strings.Repeat(`{"content":`, 15) + `{"encrypted_content":"hidden"}` + strings.Repeat(`}`, 15) + `}`)
		summary := summarizeOpenAIEncryptedRequest(payload)
		require.True(t, summary.ValidJSON)
		require.True(t, summary.Truncated)
		require.False(t, summary.CountComplete)
		require.Empty(t, summary.StructureSHA256)
	})
	t.Run("node cap", func(t *testing.T) {
		payload := []byte(`{"input":[` + strings.Repeat(`null,`, 5000) + `null]}`)
		summary := summarizeOpenAIEncryptedRequest(payload)
		require.True(t, summary.ValidJSON)
		require.Equal(t, openAIEncryptedDiagnosticMaxNodes, summary.NodesVisited)
		require.True(t, summary.Truncated)
		require.False(t, summary.CountComplete)
		require.Empty(t, summary.CiphertextSetSHA256)
	})
}

func TestOpenAIEncryptedDiagnosticsMalformedAndMissingInput(t *testing.T) {
	for _, body := range []string{"", `{"input":[`, `{"input":true} trailing`} {
		summary := summarizeOpenAIEncryptedRequest([]byte(body))
		require.False(t, summary.ValidJSON)
		require.False(t, summary.CountComplete)
		require.Empty(t, summary.Entries)
		require.Empty(t, summary.StructureSHA256)
	}
	for _, body := range []string{`{}`, `[]`, `null`} {
		summary := summarizeOpenAIEncryptedRequest([]byte(body))
		require.True(t, summary.ValidJSON)
		require.False(t, summary.InputPresent)
		require.Empty(t, summary.Entries)
	}
}

func TestOpenAIEncryptedDiagnosticsMemberOrderAndEscapes(t *testing.T) {
	a := summarizeOpenAIEncryptedRequest([]byte(`{"input":[{"type":"function_call_output","call_id":"call-a","output":[{"type":"encrypted_content","data":"opaque-a"}]}]}`))
	b := summarizeOpenAIEncryptedRequest([]byte(`{"input":[{"output":[{"data":"opaque-a","type":"encrypted_content"}],"call_id":"call-\u0061","type":"function_call_output"}]}`))
	require.Equal(t, a.StructureSHA256, b.StructureSHA256)
	require.Equal(t, a.CiphertextSetSHA256, b.CiphertextSetSHA256)
	require.Equal(t, a.Entries, b.Entries)
}

func TestOpenAIEncryptedDiagnosticsDuplicateMembersAreIncomplete(t *testing.T) {
	for _, body := range []string{
		`{"input":[],"input":[{"encrypted_content":"opaque"}]}`,
		`{"input":[{"type":"reasoning","encrypted_content":"opaque-a","encrypted_content":"opaque-b"}]}`,
	} {
		summary := summarizeOpenAIEncryptedRequest([]byte(body))
		require.True(t, summary.ValidJSON)
		require.True(t, summary.Truncated)
		require.False(t, summary.CountComplete)
		require.Empty(t, summary.StructureSHA256)
		require.Empty(t, summary.CiphertextSetSHA256)
	}
}
