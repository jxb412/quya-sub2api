package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func quyaEncryptedFailedEvent(usage string) string {
	if usage != "" {
		usage = `,"usage":` + usage
	}
	return "event: response.failed\ndata: " + `{"type":"response.failed","response":{"id":"resp_encrypted","status":"failed","error":{"code":"invalid_encrypted_content","type":"invalid_request_error","message":"Encrypted function output content could not be decrypted or decoded."}` + usage + "}}\n\n"
}

// 2026-12-04: real encrypted tool results are not interchangeable with reasoning.
// Synthetic fixtures exercise the carrier without retaining customer history.
func TestQuyaEncryptedToolOnlyOutputIsPreservedAndNotReplayed(t *testing.T) {
	for _, ciphertext := range []string{"c2a-msg-v1:synthetic-opaque", "gAAAA-synthetic"} {
		t.Run(ciphertext[:5], func(t *testing.T) {
			body := []byte(`{"model":"gpt-5","stream":true,"input":[{"type":"function_call","call_id":"call_exec","name":"exec","arguments":"{}"},{"type":"function_call_output","call_id":"call_exec","output":[{"type":"encrypted_content","data":"` + ciphertext + `"}]}]}`)
			svc, upstream := openAIStreamEncryptedRecoveryService(openAIStreamEncryptedRecoveryResponse(quyaEncryptedFailedEvent("")))
			c, recorder := openAIStreamEncryptedRecoveryContext()
			_, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), body)
			require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
			require.Len(t, upstream.bodies, 1)
			require.Equal(t, ciphertext, gjson.GetBytes(upstream.bodies[0], "input.1.output.0.data").String())
			require.Equal(t, "call_exec", gjson.GetBytes(upstream.bodies[0], "input.1.call_id").String())
			require.Contains(t, recorder.Body.String(), "invalid_encrypted_content")
			require.False(t, openAIStreamFailedEventShouldFailover([]byte(`{"response":{"error":{"code":"invalid_encrypted_content","message":"please retry"}}}`), "please retry"))
		})
	}
}

func TestQuyaEncryptedFailureKeepsUsageWithoutReplay(t *testing.T) {
	svc, upstream := openAIStreamEncryptedRecoveryService(openAIStreamEncryptedRecoveryResponse(quyaEncryptedFailedEvent(`{"input_tokens":20,"output_tokens":2,"input_tokens_details":{"cached_tokens":8}}`)))
	c, recorder := openAIStreamEncryptedRecoveryContext()
	result, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), openAIStreamEncryptedRecoveryBody())
	require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
	require.NotNil(t, result)
	require.Equal(t, 20, result.Usage.InputTokens)
	require.Equal(t, 8, result.Usage.CacheReadInputTokens)
	require.Equal(t, 2, result.Usage.OutputTokens)
	require.Len(t, upstream.bodies, 1)
	require.Contains(t, recorder.Body.String(), "response.failed")
}

func TestQuyaEncryptedRecoverySharesHTTPAndSSEBudget(t *testing.T) {
	svc, upstream := openAIStreamEncryptedRecoveryService(
		&http.Response{StatusCode: 400, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"invalid_encrypted_content","message":"bad ciphertext"}}`))},
		openAIStreamEncryptedRecoveryResponse(quyaEncryptedFailedEvent("")),
	)
	c, recorder := openAIStreamEncryptedRecoveryContext()
	_, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), openAIStreamEncryptedRecoveryBody())
	require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
	require.Len(t, upstream.bodies, 2)
	require.Contains(t, recorder.Body.String(), "response.failed")
}

func TestQuyaEncryptedFailureAfterOutputDoesNotReplay(t *testing.T) {
	svc, upstream := openAIStreamEncryptedRecoveryService(openAIStreamEncryptedRecoveryResponse(
		openAIStreamEncryptedRecoveryCreatedEvent(),
		"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"already delivered\"}\n\n",
		quyaEncryptedFailedEvent(""),
	))
	c, recorder := openAIStreamEncryptedRecoveryContext()
	_, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), openAIStreamEncryptedRecoveryBody())
	require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
	require.Len(t, upstream.bodies, 1)
	require.Contains(t, recorder.Body.String(), "already delivered")
	require.Equal(t, 1, strings.Count(recorder.Body.String(), "event: response.failed"))
}

func TestQuyaEncryptedHTTPFailureHasRequestScope(t *testing.T) {
	svc, upstream := openAIStreamEncryptedRecoveryService(&http.Response{StatusCode: 400, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"invalid_encrypted_content","type":"invalid_request_error","message":"Encrypted function output content could not be decrypted or decoded."}}`))})
	c, recorder := openAIStreamEncryptedRecoveryContext()
	_, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), []byte(`{"model":"gpt-5","stream":true,"input":[{"role":"user","content":"test"}]}`))
	require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
	require.Len(t, upstream.bodies, 1)
	require.Equal(t, 400, recorder.Code)
}

func TestQuyaEncryptedAgentEnvelopeRecoveryPreservesMixedHistory(t *testing.T) {
	text := "tool execution result, preserved verbatim"
	body := []byte(`{"model":"gpt-5","stream":true,"input":[{"type":"reasoning","encrypted_content":"valid-reasoning","summary":[]},{"type":"agent_message","id":"amsg_test","author":"agent-a","recipient":"agent-b","content":[{"type":"input_text","text":"envelope"},{"type":"encrypted_content","encrypted_content":"c2a-msg-v1:` + base64.StdEncoding.EncodeToString([]byte(text)) + `"},{"type":"encrypted_content","encrypted_content":"gAAAA-opaque-preserve"}]},{"type":"custom_tool_call","call_id":"call_exec","name":"exec","input":"opaque tool input"},{"type":"custom_tool_call_output","call_id":"call_exec","output":[{"type":"input_text","text":"one"},{"type":"input_text","text":"two"},{"type":"input_text","text":"three"}]}]}`)
	svc, upstream := openAIStreamEncryptedRecoveryService(
		openAIStreamEncryptedRecoveryResponse(quyaEncryptedFailedEvent("")),
		openAIStreamEncryptedRecoveryResponse(openAIStreamEncryptedRecoveryCompletedEvent()),
	)
	c, recorder := openAIStreamEncryptedRecoveryContext()
	_, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), body)
	require.NoError(t, err)
	require.Len(t, upstream.bodies, 2)
	retry := upstream.bodies[1]
	agent := gjson.GetBytes(retry, `input.#(type=="agent_message")`)
	require.Equal(t, text, agent.Get("content.1.text").String())
	require.Equal(t, "input_text", agent.Get("content.1.type").String())
	require.Equal(t, "agent-a", agent.Get("author").String())
	require.Equal(t, int64(2), agent.Get("content.#").Int())
	require.Equal(t, 0, summarizeOpenAIEncryptedRequest(retry).CiphertextCount)
	output := gjson.GetBytes(retry, `input.#(type=="custom_tool_call_output")`)
	require.Equal(t, "call_exec", output.Get("call_id").String())
	require.Equal(t, int64(3), output.Get("output.#").Int())
	require.NotContains(t, recorder.Body.String(), "response.failed")
}

func TestQuyaEncryptedToolRejectionDoesNotInvalidateUnrelatedReasoning(t *testing.T) {
	body := []byte(`{"model":"gpt-5","stream":true,"input":[{"type":"reasoning","encrypted_content":"valid-reasoning"},{"type":"function_call_output","call_id":"call_unrecoverable","output":[{"type":"encrypted_content","encrypted_content":"gAAAA-opaque"}]}]}`)
	svc, upstream := openAIStreamEncryptedRecoveryService(openAIStreamEncryptedRecoveryResponse(quyaEncryptedFailedEvent("")))
	c, _ := openAIStreamEncryptedRecoveryContext()
	_, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), body)
	require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
	require.Len(t, upstream.bodies, 1)
	require.Equal(t, "valid-reasoning", gjson.GetBytes(upstream.bodies[0], "input.0.encrypted_content").String())
}

func TestQuyaEncryptedHTTPMeasuredFailureDoesNotReplay(t *testing.T) {
	svc, upstream := openAIStreamEncryptedRecoveryService(&http.Response{StatusCode: 400, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"invalid_encrypted_content","message":"bad ciphertext"},"usage":{"input_tokens":10}}`))})
	c, recorder := openAIStreamEncryptedRecoveryContext()
	_, err := svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), openAIStreamEncryptedRecoveryBody())
	require.ErrorIs(t, err, ErrOpenAIInvalidEncryptedContent)
	require.Len(t, upstream.bodies, 1)
	require.Equal(t, 400, recorder.Code)
}

func TestQuyaEncryptedHTTPDoesNotBecomeAccountFailover(t *testing.T) {
	svc, _ := openAIStreamEncryptedRecoveryService()
	account := openAIStreamEncryptedRecoveryAccount()
	account.Extra["failover_on_400"] = true
	payload := []byte(`{"error":{"code":"invalid_encrypted_content","message":"temporary; please retry"}}`)
	require.False(t, svc.shouldFailoverOpenAIUpstreamResponse(account, 400, "temporary; please retry", payload))
}

// Optional offline fixture check: request JSON stays outside Git; the recorder
// never sends it to a network service. Assert only digests/booleans so a failure
// cannot print customer content. This proves transformation, not vendor success.
func TestQuyaEncryptedExternalFixtureOffline(t *testing.T) {
	path := os.Getenv("QUYA_ENCRYPTED_REQUEST_FIXTURE")
	if path == "" {
		t.Skip("private local fixture not supplied")
	}
	body, err := os.ReadFile(path)
	require.NoError(t, err)
	var original map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &original))
	next, count, err := normalizeOpenAIAgentTextEnvelopes(body)
	require.NoError(t, err)
	require.Equal(t, 2, count)
	var restored map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(next, &restored))
	for key, raw := range original {
		if key != "input" {
			require.True(t, string(raw) == string(restored[key]), "top-level value changed")
		}
	}
	var before, after []json.RawMessage
	require.NoError(t, json.Unmarshal(original["input"], &before))
	require.NoError(t, json.Unmarshal(restored["input"], &after))
	require.Equal(t, len(before), len(after))
	modified := 0
	for i := range before {
		if string(before[i]) == string(after[i]) {
			continue
		}
		modified++
		var b, a map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(before[i], &b))
		require.NoError(t, json.Unmarshal(after[i], &a))
		require.True(t, string(b["type"]) == `"agent_message"`)
		for key, raw := range b {
			if key != "content" {
				require.True(t, string(raw) == string(a[key]), "agent metadata changed")
			}
		}
	}
	require.Equal(t, 2, modified)
	svc, upstream := openAIStreamEncryptedRecoveryService(
		openAIStreamEncryptedRecoveryResponse(quyaEncryptedFailedEvent("")),
		openAIStreamEncryptedRecoveryResponse(openAIStreamEncryptedRecoveryCompletedEvent()),
	)
	c, _ := openAIStreamEncryptedRecoveryContext()
	_, err = svc.Forward(context.Background(), c, openAIStreamEncryptedRecoveryAccount(), body)
	require.NoError(t, err)
	require.Len(t, upstream.bodies, 2)
	require.Equal(t, 28, summarizeOpenAIEncryptedRequest(upstream.bodies[0]).CiphertextCount)
	require.Equal(t, 0, summarizeOpenAIEncryptedRequest(upstream.bodies[1]).CiphertextCount)
	// Check unaffected history independently of the planner. Compare booleans so
	// even a failed assertion cannot print private prompts, tool results or IDs.
	stableItems := func(payload []byte) []string {
		var stable []string
		gjson.GetBytes(payload, "input").ForEach(func(_, item gjson.Result) bool {
			switch item.Get("type").String() {
			case "reasoning", "compaction", "compaction_summary", "agent_message":
			default:
				stable = append(stable, item.Raw)
			}
			return true
		})
		return stable
	}
	stableBefore, stableAfter := stableItems(upstream.bodies[0]), stableItems(upstream.bodies[1])
	require.Equal(t, len(stableBefore), len(stableAfter))
	for i := range stableBefore {
		require.True(t, stableBefore[i] == stableAfter[i], "ordinary history or tool result changed")
	}
	// Each surviving Agent must contain the exact decoded text and original
	// metadata; opaque-only Agent messages may be removed by the degraded plan.
	var expectedAgents []gjson.Result
	gjson.GetBytes(next, "input").ForEach(func(_, item gjson.Result) bool {
		if item.Get("type").String() == "agent_message" {
			hasPlain := false
			item.Get("content").ForEach(func(_, part gjson.Result) bool {
				hasPlain = hasPlain || part.Get("type").String() != "encrypted_content"
				return true
			})
			if hasPlain {
				expectedAgents = append(expectedAgents, item)
			}
		}
		return true
	})
	actualAgents := gjson.GetBytes(upstream.bodies[1], `input.#(type=="agent_message")#`).Array()
	require.Equal(t, len(expectedAgents), len(actualAgents))
	for i, expected := range expectedAgents {
		actual := actualAgents[i]
		expected.ForEach(func(key, value gjson.Result) bool {
			if key.String() != "content" {
				require.True(t, value.Raw == actual.Get(key.String()).Raw, "Agent metadata changed")
			}
			return true
		})
		var expectedParts []string
		expected.Get("content").ForEach(func(_, part gjson.Result) bool {
			if part.Get("type").String() != "encrypted_content" {
				expectedParts = append(expectedParts, part.Raw)
			}
			return true
		})
		actualParts := actual.Get("content").Array()
		require.Equal(t, len(expectedParts), len(actualParts))
		for j := range expectedParts {
			require.True(t, expectedParts[j] == actualParts[j].Raw, "Agent plaintext changed")
		}
	}
	t.Logf("offline recovery verified: input_items=%d restored_agent_parts=%d retained_ordinary_items=%d remaining_ciphertexts=0 upstream_calls=%d (mock)", len(before), count, len(stableAfter), len(upstream.bodies))
	// The same private history must also recover with only an API Key account
	// available and a synchronous client. No OAuth account or scheduler is used.
	syncBody, err := sjson.SetBytes(body, "stream", false)
	require.NoError(t, err)
	syncCompleted := "event: response.completed\ndata: " + `{"type":"response.completed","response":{"id":"resp_sync_recovered","status":"completed","output":[{"type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"synthetic recovered result","annotations":[]}]}],"usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}}` + "\n\n"
	syncService, syncUpstream := openAIStreamEncryptedRecoveryService(
		openAIStreamEncryptedRecoveryResponse(quyaEncryptedFailedEvent("")),
		openAIStreamEncryptedRecoveryResponse(syncCompleted),
	)
	syncContext, syncRecorder := openAIStreamEncryptedRecoveryContext()
	syncAccount := openAIStreamEncryptedRecoveryAccount()
	require.Equal(t, AccountTypeAPIKey, syncAccount.Type)
	_, err = syncService.Forward(context.Background(), syncContext, syncAccount, syncBody)
	require.NoError(t, err)
	require.Len(t, syncUpstream.bodies, 2)
	require.True(t, gjson.Valid(syncRecorder.Body.String()), "synchronous client must receive JSON")
	require.Equal(t, "completed", gjson.Get(syncRecorder.Body.String(), "status").String())
	require.Equal(t, "synthetic recovered result", gjson.Get(syncRecorder.Body.String(), "output.0.content.0.text").String())
	stableSync := stableItems(syncUpstream.bodies[1])
	require.Equal(t, len(stableAfter), len(stableSync))
	for i := range stableSync {
		require.True(t, stableAfter[i] == stableSync[i], "sync recovery changed ordinary history or tool results")
	}
	t.Log("synchronous API-only recovery verified with the same private history (mock)")
}
