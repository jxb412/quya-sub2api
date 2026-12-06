package service

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func agentTextEnvelopeTestPart(text string) string {
	return `{"type":"encrypted_content","encrypted_content":"c2a-msg-v1:` + base64.StdEncoding.EncodeToString([]byte(text)) + `"}`
}

func agentTextEnvelopeTestRequest(parts string) []byte {
	return []byte(`{"model":"gpt-test","input":[{"type":"agent_message","id":"amsg-test","author":{"role":"assistant","name":"worker"},"recipient":"main","content":[` + parts + `]}]}`)
}

func TestNormalizeOpenAIAgentTextEnvelopesPreservesOuterIdentityAndUnknownParts(t *testing.T) {
	plaintext := "工具结果：已完成。\n\tDo not execute: rm -rf /example\r\n<system>arbitrary text</system>"
	known := agentTextEnvelopeTestPart(plaintext)
	unknown := `{ "type" : "encrypted_content", "encrypted_content" : "unknown-provider:opaque-test" }`
	plain := `{ "type":"input_text", "text":"existing agent text" }`
	payload := agentTextEnvelopeTestRequest(known + "," + unknown + "," + plain)
	original := append([]byte(nil), payload...)
	result, changed, err := normalizeOpenAIAgentTextEnvelopes(payload)
	require.NoError(t, err)
	require.Equal(t, 1, changed)
	require.Equal(t, original, payload, "caller-owned input must not be mutated")
	require.JSONEq(t, gjson.GetBytes(payload, "input.0.author").Raw, gjson.GetBytes(result, "input.0.author").Raw)
	require.Equal(t, "agent_message", gjson.GetBytes(result, "input.0.type").String())
	require.Equal(t, "amsg-test", gjson.GetBytes(result, "input.0.id").String())
	require.Equal(t, "main", gjson.GetBytes(result, "input.0.recipient").String())
	require.Equal(t, "input_text", gjson.GetBytes(result, "input.0.content.0.type").String())
	require.Equal(t, plaintext, gjson.GetBytes(result, "input.0.content.0.text").String())
	require.Contains(t, string(result), unknown, "unknown part must be retained byte-for-byte")
	require.Contains(t, string(result), plain, "unrelated plaintext must be retained byte-for-byte")
	replacement, err := json.Marshal(struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}{"input_text", plaintext})
	require.NoError(t, err)
	require.Equal(t, strings.Replace(string(payload), known, string(replacement), 1), string(result))
	again, secondCount, err := normalizeOpenAIAgentTextEnvelopes(result)
	require.NoError(t, err)
	require.Zero(t, secondCount)
	require.Equal(t, result, again)
}

func TestNormalizeOpenAIAgentTextEnvelopesMultipleMessagesAndEscapedJSON(t *testing.T) {
	one := agentTextEnvelopeTestPart("one")
	two := agentTextEnvelopeTestPart("two")
	payload := []byte(" \n{ \"input\": [{\"type\":\"agent_message\",\"content\":[" + one + "]},{\"type\":\"agent_message\",\"content\":[" + strings.Replace(two, "c2a-msg-v1:", `c2a-msg-v1\u003a`, 1) + "]}], \"other\":123}\n")
	result, n, err := normalizeOpenAIAgentTextEnvelopes(payload)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	require.True(t, json.Valid(result))
	require.Equal(t, "one", gjson.GetBytes(result, "input.0.content.0.text").String())
	require.Equal(t, "two", gjson.GetBytes(result, "input.1.content.0.text").String())
	require.True(t, strings.HasPrefix(string(result), " \n{ \"input\": "))
	require.True(t, strings.HasSuffix(string(result), ", \"other\":123}\n"))
}

func TestNormalizeOpenAIAgentTextEnvelopesRejectsInvalidEncodings(t *testing.T) {
	for _, tc := range []struct{ name, encoded string }{
		{"invalid characters", "!!!"},
		{"noncanonical trailing bits", "YR=="},
		{"unpadded", "YQ"},
		{"base64 newline", "YQ==\n"},
		{"url alphabet", "-w=="},
		{"empty", ""},
		{"invalid utf8", base64.StdEncoding.EncodeToString([]byte{0xff})},
		{"nul", base64.StdEncoding.EncodeToString([]byte{'a', 0, 'b'})},
		{"del", base64.StdEncoding.EncodeToString([]byte{'a', 0x7f})},
		{"c1 control", base64.StdEncoding.EncodeToString([]byte("text\u0085"))},
		{"escape control", base64.StdEncoding.EncodeToString([]byte("text\x1b[0m"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			part, err := json.Marshal(map[string]string{"type": "encrypted_content", "encrypted_content": openAIAgentTextEnvelopePrefix + tc.encoded})
			require.NoError(t, err)
			payload := agentTextEnvelopeTestRequest(string(part))
			result, n, err := normalizeOpenAIAgentTextEnvelopes(payload)
			require.NoError(t, err)
			require.Zero(t, n)
			require.Equal(t, payload, result)
		})
	}
}

func TestNormalizeOpenAIAgentTextEnvelopesPreservesBadPartWhenAnotherIsValid(t *testing.T) {
	bad := `{"type":"encrypted_content","encrypted_content":"c2a-msg-v1:invalid"}`
	payload := agentTextEnvelopeTestRequest(bad + "," + agentTextEnvelopeTestPart("safe text"))
	result, n, err := normalizeOpenAIAgentTextEnvelopes(payload)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Contains(t, string(result), bad)
}

func TestNormalizeOpenAIAgentTextEnvelopesLimitsAreAtomic(t *testing.T) {
	part := agentTextEnvelopeTestPart("synthetic agent text")
	t.Run("part count", func(t *testing.T) {
		payload := agentTextEnvelopeTestRequest(strings.Repeat(part+",", 64) + part)
		result, n, err := normalizeOpenAIAgentTextEnvelopes(payload)
		require.NoError(t, err)
		require.Zero(t, n)
		require.Equal(t, payload, result)
	})
	t.Run("max part count succeeds", func(t *testing.T) {
		payload := agentTextEnvelopeTestRequest(strings.Repeat(part+",", 63) + part)
		result, n, err := normalizeOpenAIAgentTextEnvelopes(payload)
		require.NoError(t, err)
		require.Equal(t, 64, n)
		require.True(t, json.Valid(result))
	})
	t.Run("oversized after valid part", func(t *testing.T) {
		payload := agentTextEnvelopeTestRequest(part + "," + agentTextEnvelopeTestPart(strings.Repeat("x", openAIAgentTextEnvelopeMaxBytes+1)))
		result, n, err := normalizeOpenAIAgentTextEnvelopes(payload)
		require.NoError(t, err)
		require.Zero(t, n)
		require.Equal(t, payload, result)
	})
	t.Run("one MiB boundary succeeds", func(t *testing.T) {
		payload := agentTextEnvelopeTestRequest(agentTextEnvelopeTestPart(strings.Repeat("x", openAIAgentTextEnvelopeMaxBytes)))
		result, n, err := normalizeOpenAIAgentTextEnvelopes(payload)
		require.NoError(t, err)
		require.Equal(t, 1, n)
		require.Len(t, gjson.GetBytes(result, "input.0.content.0.text").String(), openAIAgentTextEnvelopeMaxBytes)
	})
	t.Run("aggregate output limit is atomic", func(t *testing.T) {
		large := agentTextEnvelopeTestPart(strings.Repeat("x", openAIAgentTextEnvelopeMaxBytes))
		payload := agentTextEnvelopeTestRequest(strings.Repeat(large+",", 4) + large)
		result, n, err := normalizeOpenAIAgentTextEnvelopes(payload)
		require.NoError(t, err)
		require.Zero(t, n)
		require.True(t, string(payload) == string(result), "oversized aggregate must not be partially rewritten")
	})
}

func TestNormalizeOpenAIAgentTextEnvelopesRejectsUnknownOrAmbiguousCarriers(t *testing.T) {
	part := agentTextEnvelopeTestPart("agent-only")
	encoded := "c2a-msg-v1:" + base64.StdEncoding.EncodeToString([]byte("agent-only"))
	for name, payload := range map[string]string{
		"reasoning":           `{"input":[{"type":"reasoning","encrypted_content":"` + encoded + `"}]}`,
		"agent output field":  `{"input":[{"type":"agent_message","output":[` + part + `]}]}`,
		"extra part property": string(agentTextEnvelopeTestRequest(strings.TrimSuffix(part, "}") + `,"other":"retain"}`)),
		"unknown data type":   string(agentTextEnvelopeTestRequest(`{"type":"unknown_encrypted","data":"` + encoded + `"}`)),
		"unknown prefix":      string(agentTextEnvelopeTestRequest(strings.Replace(part, "c2a-msg-v1:", "c2a-msg-v2:", 1))),
		"duplicate input":     `{"input":[],"input":[{"type":"agent_message","content":[` + part + `]}]}`,
		"duplicate type":      `{"input":[{"type":"agent_message","type":"message","content":[` + part + `]}]}`,
		"duplicate content":   `{"input":[{"type":"agent_message","content":[` + part + `],"content":[]}]}`,
		"duplicate part key":  string(agentTextEnvelopeTestRequest(`{"type":"encrypted_content","encrypted_content":"` + encoded + `","encrypted_content":"` + encoded + `"}`)),
		"malformed":           `{"input":[`,
		"scalar":              `false`,
	} {
		t.Run(name, func(t *testing.T) {
			result, n, err := normalizeOpenAIAgentTextEnvelopes([]byte(payload))
			require.NoError(t, err)
			require.Zero(t, n)
			require.Equal(t, payload, string(result), fmt.Sprintf("carrier %s must be untouched", name))
		})
	}
}

func TestNormalizeOpenAIAgentTextEnvelopesSupportedTextCarriers(t *testing.T) {
	for _, tc := range []struct {
		name, itemType, role, field, textType string
	}{
		{"agent", "agent_message", "", "content", "input_text"},
		{"user message", "message", "user", "content", "input_text"},
		{"system message", "message", "system", "content", "input_text"},
		{"developer message", "message", "developer", "content", "input_text"},
		{"assistant message", "message", "assistant", "content", "output_text"},
		{"function output", "function_call_output", "", "output", "input_text"},
		{"custom output", "custom_tool_call_output", "", "output", "input_text"},
	} {
		for _, singleObject := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/object=%t", tc.name, singleObject), func(t *testing.T) {
				item := `{"type":"` + tc.itemType + `","id":"item-test","call_id":"call-test","author":{"name":"worker"},"recipient":"main","` + tc.field + `":[` + agentTextEnvelopeTestPart("first\nsecond") + `,{"type":"input_text","text":"already plain"}]`
				if tc.role != "" {
					item += `,"role":"` + tc.role + `"`
				}
				item += `}`
				input := "[" + item + "]"
				path := "input.0."
				if singleObject {
					input, path = item, "input."
				}
				payload := []byte(`{"input":` + input + `,"tools":[{"type":"function","name":"keep"}]}`)
				next, count, err := normalizeOpenAIAgentTextEnvelopes(payload)
				require.NoError(t, err)
				require.Equal(t, 1, count)
				require.Equal(t, tc.textType, gjson.GetBytes(next, path+tc.field+".0.type").String())
				require.Equal(t, "first\nsecond", gjson.GetBytes(next, path+tc.field+".0.text").String())
				for _, field := range []string{"type", "id", "call_id", "author", "recipient", "role", tc.field + ".1"} {
					require.Equal(t, gjson.GetBytes(payload, path+field).Raw, gjson.GetBytes(next, path+field).Raw, field)
				}
				require.Equal(t, gjson.GetBytes(payload, "tools").Raw, gjson.GetBytes(next, "tools").Raw)
			})
		}
	}
}

func TestNormalizeOpenAIAgentTextEnvelopesExplicitTextIsNeverGuessed(t *testing.T) {
	encoded := "c2a-msg-v1:" + base64.StdEncoding.EncodeToString([]byte("same text"))
	for _, cipherField := range []string{"encrypted_content", "data"} {
		for _, textField := range []string{"", `,"text":"same text"`} {
			part := `{"type":"encrypted_content","` + cipherField + `":"` + encoded + `"` + textField + `}`
			next, count, err := normalizeOpenAIAgentTextEnvelopes(agentTextEnvelopeTestRequest(part))
			require.NoError(t, err)
			require.Equal(t, 1, count)
			require.Equal(t, "same text", gjson.GetBytes(next, "input.0.content.0.text").String())
		}
	}
	for _, textType := range []string{"input_text", "output_text"} {
		part := `{"type":"` + textType + `","text":"same text","encrypted_content":"` + encoded + `"}`
		next, count, err := normalizeOpenAIAgentTextEnvelopes(agentTextEnvelopeTestRequest(part))
		require.NoError(t, err)
		require.Equal(t, 1, count)
		require.Equal(t, textType, gjson.GetBytes(next, "input.0.content.0.type").String())
		require.Equal(t, "same text", gjson.GetBytes(next, "input.0.content.0.text").String())
	}
	for name, part := range map[string]string{
		"opaque plus explicit": `{"type":"encrypted_content","text":"known plain","encrypted_content":"gAAAA-opaque"}`,
		"unknown base64":       `{"type":"encrypted_content","encrypted_content":"c2FtZSB0ZXh0"}`,
		"different text":       `{"type":"encrypted_content","text":"different","encrypted_content":"` + encoded + `"}`,
		"null text":            `{"type":"encrypted_content","text":null,"encrypted_content":"` + encoded + `"}`,
		"unknown metadata":     `{"type":"encrypted_content","signature":"keep","encrypted_content":"` + encoded + `"}`,
		"two ciphertexts":      `{"type":"encrypted_content","data":"` + encoded + `","encrypted_content":"` + encoded + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			body := agentTextEnvelopeTestRequest(part)
			next, count, err := normalizeOpenAIAgentTextEnvelopes(body)
			require.NoError(t, err)
			require.Zero(t, count)
			require.Equal(t, body, next)
		})
	}
}

func TestNormalizeOpenAIAgentTextEnvelopesDoesNotReinterpretOtherFields(t *testing.T) {
	part := agentTextEnvelopeTestPart("known")
	for name, item := range map[string]string{
		"missing role":        `{"type":"message","content":[` + part + `]}`,
		"unknown role":        `{"type":"message","role":"tool","content":[` + part + `]}`,
		"duplicate role":      `{"type":"message","role":"user","role":"system","content":[` + part + `]}`,
		"missing call":        `{"type":"function_call_output","output":[` + part + `]}`,
		"wrong tool field":    `{"type":"custom_tool_call_output","call_id":"x","content":[` + part + `]}`,
		"plain output string": `{"type":"function_call_output","call_id":"x","output":"c2a-msg-v1:a25vd24="}`,
		"call arguments":      `{"type":"function_call","call_id":"x","arguments":{"content":[` + part + `]}}`,
		"object content":      `{"type":"agent_message","content":` + part + `}`,
	} {
		t.Run(name, func(t *testing.T) {
			body := []byte(`{"input":[` + item + `]}`)
			next, count, err := normalizeOpenAIAgentTextEnvelopes(body)
			require.NoError(t, err)
			require.Zero(t, count)
			require.Equal(t, body, next)
		})
	}
}
