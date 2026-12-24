package service

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestQuyaGPTUsageTextRequestMediaCannotInflatePrompt(t *testing.T) {
	const output = `[{"type":"message","content":"a reply"}]`
	for _, tc := range []struct {
		name, request string
	}{
		{"responses tool output", `{"model":"gpt-6-luna","input":[{"type":"function_call_output","call_id":"call_1","output":[{"type":"input_text","text":"keep text"},{"type":"input_image","image_url":"data:image/png;base64,BINARY"},{"type":"input_file","file_data":"BINARY"},{"type":"image","source":{"type":"base64","data":"BINARY"}}]}]}`},
		{"chat parts", `{"model":"gpt-6-luna","messages":[{"role":"user","content":[{"type":"text","text":"keep text"},{"type":"image_url","image_url":{"url":"data:image/jpeg;base64,BINARY"}},{"type":"input_audio","input_audio":{"data":"BINARY","format":"wav"}},{"type":"file","file":{"file_data":"BINARY"}}]}]}`},
		{"encoded tool output", `{"model":"gpt-6-luna","messages":[{"role":"tool","tool_call_id":"call_2","content":"[{\"type\":\"text\",\"text\":\"keep text\"},{\"type\":\"image\",\"data\":\"BINARY\",\"mimeType\":\"image/png\"}]"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := []byte(strings.ReplaceAll(tc.request, "BINARY", strings.Repeat("BINARY", 8192)))
			before := bytes.Clone(request)
			clean := gptUsageTextRequest(request)
			require.Equal(t, before, request)
			require.True(t, gjson.ValidBytes(clean))
			require.NotContains(t, string(clean), "BINARY")
			require.Contains(t, string(clean), "keep text")
			require.Equal(t, gptUsageTextRequest([]byte(tc.request)), clean)
			if tc.name == "responses tool output" {
				usage, err := estimateOpenAINonStreamingRecoveredUsage(clean, []byte(output), "gpt-6-luna")
				require.NoError(t, err)
				require.Positive(t, usage.InputTokens)
				require.Less(t, usage.InputTokens, 128)
			}
		})
	}
}

func TestQuyaGPTUsageTextRequestPreservesPlainTextAndSchemas(t *testing.T) {
	for _, input := range []string{
		`{"input":"hello world"}`,
		`{"instructions":"data:image/png;base64,ordinary","input":[{"type":"message","content":[{"type":"input_text","text":"data:image/png;base64,ordinary"}]}],"tools":[{"type":"function","parameters":{"file_data":"text"}}]}`,
		`{"messages":[{"role":"user","content":"{\"file_data\":\"example\"}"},{"role":"tool","content":[{"type":"text","text":"data:image/png;base64,ordinary"}]}]}`,
		`{"input":[{"type":"function_call_output","output":[{"type":"text","text":"file_data","data":"normal text"},{"type":"input_image","image_url":"https://example.com/1.png"}]}]}`,
	} {
		require.Equal(t, input, string(gptUsageTextRequest([]byte(input))))
	}
}
