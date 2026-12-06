package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPrepareOpenAIEncryptedRecoveryRejectsUnsupportedHistory(t *testing.T) {
	for _, other := range []string{
		`{"type":"function_call_output","call_id":"x","output":[{"type":"encrypted_content","data":"opaque"}]}`,
		`{"type":"custom_tool_call","call_id":"x","encrypted_function_args":"opaque"}`,
		`{"type":"reasoning","content":[{"type":"encrypted_content","encrypted_content":"nested-opaque"}]}`,
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"keep"},{"type":"encrypted_content","encrypted_content":"unknown"}]}`,
		`{"type":"message","role":"developer","content":[{"type":"encrypted_content","encrypted_content":"unknown"}]}`,
		`{"type":"message","role":"system","content":[{"type":"encrypted_content","encrypted_content":"unknown"}]}`,
		`{"type":"message","role":"assistant","content":[{"type":"encrypted_content","encrypted_content":"unknown"}]}`,
	} {
		body := []byte(`{"input":[{"type":"reasoning","encrypted_content":"keep-unattributed","summary":[{"type":"summary_text","text":"keep"}]},` + other + `]}`)
		next, strategy, err := prepareOpenAIEncryptedContentRecovery(context.Background(), body)
		require.NoError(t, err)
		require.Nil(t, next)
		require.Empty(t, strategy)
	}
}

func TestPrepareOpenAIEncryptedRecoveryPreservesOfficialReasoningScope(t *testing.T) {
	for _, object := range []bool{false, true} {
		item := `{"type":"reasoning","id":"rs-test","encrypted_content":"opaque","summary":[{"type":"summary_text","text":"keep me"}]}`
		input, path := "["+item+"]", "input.0"
		if object {
			input, path = item, "input"
		}
		body := []byte(`{"input":` + input + `}`)
		next, strategy, err := prepareOpenAIEncryptedContentRecovery(context.Background(), body)
		require.NoError(t, err)
		require.Equal(t, "reasoning", strategy)
		require.False(t, gjson.GetBytes(next, path+".encrypted_content").Exists())
		require.Equal(t, "keep me", gjson.GetBytes(next, path+".summary.0.text").String())
	}
}

func TestPrepareOpenAIEncryptedRecoveryReasoningScopeIgnoresDiagnosticLimits(t *testing.T) {
	for _, tc := range []struct {
		name           string
		reasoningItems int
		plainItems     int
	}{
		{"over_ciphertext_sample_limit", 65, 1},
		{"over_diagnostic_node_limit", 1, 1300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := make([]string, 0, tc.reasoningItems+tc.plainItems+1)
			for i := 0; i < tc.plainItems; i++ {
				items = append(items, `{"type":"message","role":"user","content":"continue"}`)
			}
			for i := 0; i < tc.reasoningItems; i++ {
				items = append(items, fmt.Sprintf(`{"type":"reasoning","id":"rs-%d","encrypted_content":"opaque-%d","summary":[]}`, i, i))
			}
			body := []byte(`{"previous_response_id":"resp_previous","input":[` + strings.Join(items, ",") + `]}`)
			require.True(t, summarizeOpenAIEncryptedRequest(body).Truncated)
			require.True(t, openAIEncryptedRecoveryIsReasoningOnly(body))
			plan, err := planOpenAIEncryptedHistoryRecovery(body)
			require.NoError(t, err)
			require.Equal(t, "reasoning", plan.Strategy)
			require.Equal(t, tc.reasoningItems, plan.Stats.ReasoningFields)

			// An Agent beyond the diagnostic sampling boundary must still block
			// reasoning-only side effects; do not classify based on a prefix.
			items = append(items, `{"type":"agent_message","content":[{"type":"encrypted_content","data":"opaque-agent"}]}`)
			mixed := []byte(`{"input":[` + strings.Join(items, ",") + `]}`)
			require.False(t, openAIEncryptedRecoveryIsReasoningOnly(mixed))
			plan, err = planOpenAIEncryptedHistoryRecovery(mixed)
			require.NoError(t, err)
			require.Equal(t, "encrypted_history_degraded", plan.Strategy)
		})
	}
}

// Synthetic reproduction: 23 reasoning fields, five Agent parts (two reversible,
// three opaque), followed by exec and three text results. No private text used.
func TestPrepareOpenAIEncryptedRecoveryMixedExecFixtureShape(t *testing.T) {
	items := make([]string, 0, 30)
	for i := 0; i < 23; i++ {
		items = append(items, fmt.Sprintf(`{"type":"reasoning","id":"rs-%d","encrypted_content":"reasoning-%d","summary":[]}`, i, i))
	}
	for i := 0; i < 5; i++ {
		cipher := fmt.Sprintf("gAAAA-synthetic-%d", i)
		if i >= 3 {
			cipher = "c2a-msg-v1:" + base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("synthetic agent result %d", i)))
		}
		items = append(items, fmt.Sprintf(`{"type":"agent_message","id":"amsg-%d","author":{"role":"assistant","name":"worker"},"recipient":"main","content":[{"type":"input_text","text":"agent wrapper"},{"type":"encrypted_content","encrypted_content":"%s"}]}`, i, cipher))
	}
	items = append(items, `{"type":"custom_tool_call","call_id":"exec-test","name":"exec","input":"synthetic tool input"}`,
		`{"type":"custom_tool_call_output","call_id":"exec-test","output":[{"type":"input_text","text":"one"},{"type":"input_text","text":"two"},{"type":"input_text","text":"three"}]}`)
	body := []byte(`{"model":"synthetic-model","input":[` + strings.Join(items, ",") + `],"stream":true}`)
	plan, err := planOpenAIEncryptedHistoryRecovery(body)
	require.NoError(t, err)
	require.Equal(t, "encrypted_history_degraded", plan.Strategy)
	require.Equal(t, 2, plan.Stats.RestoredTextParts)
	require.Equal(t, 3, plan.Stats.RemovedAgentParts)
	require.Equal(t, 23, plan.Stats.ReasoningFields)
	next := plan.Body
	require.Equal(t, int64(30), gjson.GetBytes(next, "input.#").Int())
	require.False(t, openAIEncryptedRecoveryHasCipher(gjson.GetBytes(next, "input")))
	for i := 0; i < 23; i++ {
		require.Equal(t, fmt.Sprintf("rs-%d", i), gjson.GetBytes(next, fmt.Sprintf("input.%d.id", i)).Str)
	}
	for i := 23; i < 28; i++ {
		path := fmt.Sprintf("input.%d", i)
		for _, field := range []string{"id", "author", "recipient", "content.0"} {
			require.Equal(t, gjson.GetBytes(body, path+"."+field).Raw, gjson.GetBytes(next, path+"."+field).Raw)
		}
		if i >= 26 {
			require.Equal(t, fmt.Sprintf("synthetic agent result %d", i-23), gjson.GetBytes(next, path+".content.1.text").String())
		}
	}
	for _, path := range []string{"input.28", "input.29"} {
		require.Equal(t, gjson.GetBytes(body, path).Raw, gjson.GetBytes(next, path).Raw)
	}
	again, secondStrategy, err := prepareOpenAIEncryptedContentRecovery(context.Background(), next)
	require.NoError(t, err)
	require.Nil(t, again)
	require.Empty(t, secondStrategy)
}

func TestPrepareOpenAIEncryptedRecoveryAgentCountIndependent(t *testing.T) {
	for _, count := range []int{0, 1, 3, 4, 20} {
		t.Run(fmt.Sprintf("agents_%d", count), func(t *testing.T) {
			items := []string{`{"type":"message","role":"user","content":"continue"}`}
			for i := 0; i < count; i++ {
				items = append(items, `{"type":"agent_message","content":[{"type":"encrypted_content","data":"opaque"}]}`)
			}
			body := []byte(`{"input":[` + strings.Join(items, ",") + `]}`)
			plan, err := planOpenAIEncryptedHistoryRecovery(body)
			require.NoError(t, err)
			if count == 0 {
				require.Nil(t, plan.Body)
				return
			}
			require.Equal(t, "encrypted_history_degraded", plan.Strategy)
			require.Equal(t, count, plan.Stats.RemovedAgentParts)
			require.Equal(t, count, plan.Stats.RemovedAgentItems)
			require.Equal(t, int64(1), gjson.GetBytes(plan.Body, "input.#").Int())
			require.Equal(t, items[0], gjson.GetBytes(plan.Body, "input.0").Raw)
		})
	}
}

func TestPrepareOpenAIEncryptedRecoveryToolPlaintextAndIdentity(t *testing.T) {
	for _, tool := range []string{"function_call_output", "custom_tool_call_output"} {
		for _, useful := range []string{
			`{"type":"input_text","text":"actual tool result"}`,
			`{"type":"input_image","image_url":"https://example.invalid/result.png"}`,
			`{"type":"input_file","file_id":"synthetic-file"}`,
		} {
			call := `{ "type":"custom_tool_call", "call_id":"call-keep", "name":"exec", "input":"keep exact", "unknown_number":9007199254740993 }`
			body := []byte(`{"input":[` + call + `,{"type":"` + tool + `","call_id":"call-keep","output":[` + useful + `,{"type":"encrypted_content","encrypted_content":"opaque"}]}]}`)
			plan, err := planOpenAIEncryptedHistoryRecovery(body)
			require.NoError(t, err)
			require.Equal(t, "encrypted_history_degraded", plan.Strategy)
			require.Equal(t, 1, plan.Stats.RemovedToolParts)
			require.Equal(t, call, gjson.GetBytes(plan.Body, "input.0").Raw)
			require.Equal(t, "call-keep", gjson.GetBytes(plan.Body, "input.1.call_id").Str)
			require.Equal(t, useful, gjson.GetBytes(plan.Body, "input.1.output.0").Raw)
			require.Equal(t, int64(1), gjson.GetBytes(plan.Body, "input.1.output.#").Int())
		}
	}
}

func TestPrepareOpenAIEncryptedRecoveryRejectsEmptyOrAmbiguousToolResultAtomically(t *testing.T) {
	known := "c2a-msg-v1:" + base64.StdEncoding.EncodeToString([]byte("recoverable earlier agent text"))
	for _, tool := range []string{
		`{"type":"function_call_output","call_id":"x","output":[{"type":"encrypted_content","data":"opaque"}]}`,
		`{"type":"custom_tool_call_output","call_id":"x","output":[{"type":"input_text","text":"  \n\t"},{"type":"encrypted_content","data":"opaque"}]}`,
		`{"type":"function_call_output","call_id":"x","output":[{"type":"input_text","text":""},{"type":"encrypted_content","data":"opaque"}]}`,
		`{"type":"function_call_output","output":[{"type":"input_text","text":"result"},{"type":"encrypted_content","data":"opaque"}]}`,
		`{"type":"function_call_output","call_id":"x","output":[{"type":"input_text","text":"result"},{"type":"encrypted_content","data":"opaque","text":"must preserve"}]}`,
		`{"type":"function_call_output","call_id":"x","output":{"type":"encrypted_content","data":"opaque"}}`,
	} {
		body := []byte(`{"input":[{"type":"agent_message","content":[{"type":"encrypted_content","encrypted_content":"` + known + `"}]},` + tool + `]}`)
		plan, err := planOpenAIEncryptedHistoryRecovery(body)
		require.NoError(t, err)
		require.Nil(t, plan.Body)
		require.Empty(t, plan.Strategy)
		require.Zero(t, plan.Stats.RestoredTextParts)
	}
}

func TestPrepareOpenAIEncryptedRecoveryAmbiguousAndMalformedHistoryIsPreserved(t *testing.T) {
	for _, body := range []string{
		`{"input":[{"type":"reasoning","encrypted_content":"a","encrypted_content":"b"}]}`,
		`{"input":[{"type":"reasoning","encrypted_content":"a"}],"input":[]}`,
		`{"input":[{"type":"reasoning","encrypted_content":"a","encrypted_function_args":"extra"}]}`,
		`{"input":[{"type":"agent_message","content":[{"type":"encrypted_content","encrypted_content":"opaque","data":"also opaque"}]}]}`,
		`{"input":[{"type":"agent_message","content":[{"type":"input_text","text":"a","text":"b"},{"type":"encrypted_content","data":"opaque"}]}]}`,
		`{"input":[{"type":"agent_message","content":[{"type":"encrypted_content","data":null}]}]}`,
		`{"input":[{"type":"agent_message","content":[{"type":"encrypted_content","data":"opaque"}]}]}`,
		`{"input":[{"type":"agent_message","content":[{"type":"encrypted_content","data":"opaque"}]}]`,
	} {
		next, strategy, err := prepareOpenAIEncryptedContentRecovery(context.Background(), []byte(body))
		require.NoError(t, err)
		require.Nil(t, next)
		require.Empty(t, strategy)
	}
}

func TestPrepareOpenAIEncryptedRecoveryMixedCleanupDoesNotPoisonReasoningLineage(t *testing.T) {
	known := "c2a-msg-v1:" + base64.StdEncoding.EncodeToString([]byte("known agent text"))
	body := []byte(`{"input":[{"type":"reasoning","id":"rs-test","encrypted_content":"opaque","summary":[]},{"type":"agent_message","content":[{"type":"encrypted_content","encrypted_content":"` + known + `"}]}]}`)
	plan, err := planOpenAIEncryptedHistoryRecovery(body)
	require.NoError(t, err)
	require.Equal(t, "encrypted_history_degraded", plan.Strategy)
	require.Equal(t, 1, plan.Stats.RestoredTextParts)
	require.Equal(t, 1, plan.Stats.ReasoningFields)
	require.False(t, openAIEncryptedRecoveryIsReasoningOnly(body))
}

func TestPrepareOpenAIEncryptedRecoveryNeverDropsOuterPlaintext(t *testing.T) {
	for _, item := range []string{
		`{"type":"agent_message","text":"must keep","content":[{"type":"encrypted_content","data":"opaque"}]}`,
		`{"type":"agent_message","metadata":{"note":"must keep"},"content":[{"type":"encrypted_content","data":"opaque"}]}`,
		`{"type":"compaction","encrypted_content":"opaque","summary":[{"type":"summary_text","text":"must keep"}]}`,
		`{"type":"compaction_summary","encrypted_content":"opaque","content":[{"type":"input_text","text":"must keep"}]}`,
		`{"type":"compaction","encrypted_content":"opaque","text":"must keep"}`,
	} {
		plan, err := planOpenAIEncryptedHistoryRecovery([]byte(`{"input":[{"type":"message","role":"user","content":"continue"},` + item + `]}`))
		require.NoError(t, err)
		require.Nil(t, plan.Body)
	}
	for _, kind := range []string{"compaction", "compaction_summary"} {
		plan, err := planOpenAIEncryptedHistoryRecovery([]byte(`{"input":[{"type":"message","role":"user","content":"continue"},{"type":"` + kind + `","id":"cmp-test","encrypted_content":"opaque","summary":[]}]}`))
		require.NoError(t, err)
		require.Equal(t, "reasoning", plan.Strategy)
		require.Equal(t, 1, plan.Stats.RemovedCompactionItems)
		require.Equal(t, int64(1), gjson.GetBytes(plan.Body, "input.#").Int())
	}
}

func TestPrepareOpenAIEncryptedRecoveryNeverDropsNestedAuthorPayload(t *testing.T) {
	for _, author := range []string{
		`{"role":"assistant","content":"original Agent detail"}`,
		`{"name":"worker","metadata":{"note":"original Agent detail"}}`,
		`{"role":{"text":"original Agent detail"}}`,
		`{"name":["original Agent detail"]}`,
	} {
		body := []byte(`{"input":[{"type":"message","role":"user","content":"continue"},{"type":"agent_message","author":` + author + `,"content":[{"type":"encrypted_content","data":"opaque"}]}]}`)
		plan, err := planOpenAIEncryptedHistoryRecovery(body)
		require.NoError(t, err)
		require.Nil(t, plan.Body, "unknown author payload must not disappear with an empty Agent item")

		// Unknown metadata is preserved unchanged when the Agent retains text;
		// restrict only whole-item deletion, not otherwise lossless forwarding.
		retained := []byte(strings.Replace(string(body), `"content":[{"type":"encrypted_content"`, `"content":[{"type":"input_text","text":"keep me"},{"type":"encrypted_content"`, 1))
		plan, err = planOpenAIEncryptedHistoryRecovery(retained)
		require.NoError(t, err)
		require.NotNil(t, plan.Body)
		require.Equal(t, author, gjson.GetBytes(plan.Body, "input.1.author").Raw)
	}
	for _, author := range []string{`"worker"`, `{"role":"assistant","name":"worker"}`, `{"name":"worker"}`} {
		body := []byte(`{"input":[{"type":"message","role":"user","content":"continue"},{"type":"agent_message","author":` + author + `,"content":[{"type":"encrypted_content","data":"opaque"}]}]}`)
		plan, err := planOpenAIEncryptedHistoryRecovery(body)
		require.NoError(t, err)
		require.Equal(t, 1, plan.Stats.RemovedAgentItems)
		require.Equal(t, int64(1), gjson.GetBytes(plan.Body, "input.#").Int())
	}
}

func TestPrepareOpenAIEncryptedRecoveryDoesNotConfusePrefixWithTextFormat(t *testing.T) {
	body := []byte(`{"input":[{"type":"message","role":"user","content":"continue"},{"type":"agent_message","content":[{"type":"encrypted_content","data":"c2a-msg-v1:opaque-format-not-base64"}]}]}`)
	plan, err := planOpenAIEncryptedHistoryRecovery(body)
	require.NoError(t, err)
	require.Equal(t, "encrypted_history_degraded", plan.Strategy)
	require.Equal(t, 1, plan.Stats.RemovedAgentParts)
	require.Zero(t, plan.Stats.RestoredTextParts)
}

func TestOpenAIEncryptedErrorHasReportedUsageNestedEnvelopes(t *testing.T) {
	for _, body := range []string{
		`{"usage":{"input_tokens":1}}`,
		`{"response":{"usage":{"output_tokens":1}}}`,
		`{"error":{"usage":{"total_tokens":1}}}`,
		`{"data":{"usage":{"input_tokens":1}}}`,
		`{"data":{"response":{"usage":{"output_tokens_details":{"reasoning_tokens":1}}}}}`,
	} {
		require.True(t, openAIEncryptedErrorHasReportedUsage([]byte(body)), body)
	}
	for _, body := range []string{`{}`, `{"usage":{"input_tokens":0}}`, `{"data":{"response":{"usage":null}}}`} {
		require.False(t, openAIEncryptedErrorHasReportedUsage([]byte(body)), body)
	}
}
