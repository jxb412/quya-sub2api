package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestQuyaEmptyResponseStream(t *testing.T) {
	const model = "gpt-6.2-sol"
	const prefix = "data: {\"type\":\"codex.rate_limits\"}\n\ndata: {\"type\":\"response.metadata\"}\n\n"
	const done = "event: response.completed\n" + `data: {"type":"response.completed","response":{"status":"completed","id":"resp_end","output":%s,"usage":{"input_tokens":102000,"output_tokens":4}}}` + "\n\n"
	for _, tc := range []struct {
		name, preceding, output string
		valid                   bool
	}{
		{"empty", "", "[]", false},
		{"reasoning", `{"type":"response.reasoning_summary_text.delta","delta":"` + strings.Repeat("p", 10021) + `"}`, `[{"type":"reasoning","summary":[]}]`, false},
		{"blank", "", "[{\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"  \"}]}]", false},
		{"short answer", "", `[{"type":"message","content":[{"type":"output_text","text":"OK"}]}]`, true},
		{"delta", `{"type":"response.output_text.delta","delta":"好"}`, "[]", true},
		{"tool", `{"type":"response.output_item.done","item":{"type":"function_call","name":"run","arguments":"{}"}}`, "[]", true},
		{"search", "", `[{"type":"web_search_call","status":"completed"}]`, true},
		{"refusal", "", `[{"type":"message","content":[{"type":"refusal","refusal":"no"}]}]`, true},
		{"image", "", `[{"type":"image_generation_call","result":"YQ=="}]`, true},
	} {
		for _, pass := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/pass=%t", tc.name, pass), func(t *testing.T) {
				svc := &OpenAIGatewayService{cfg: &config.Config{}}
				c, w := newOpenAIImageGenerationControlTestContext(true, "")
				account := newOpenAIImageGenerationControlTestAccount()
				body := prefix
				if tc.preceding != "" {
					body += "data: " + tc.preceding + "\n\n"
				}
				body += fmt.Sprintf(done, tc.output)
				resp := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}
				var err error
				var u *OpenAIUsage
				if pass {
					r, e := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, time.Now(), model, model)
					err, u = e, r.usage
				} else {
					r, e := svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), model, model)
					err, u = e, r.usage
				}
				require.Equal(t, 102000, u.InputTokens)
				require.Equal(t, 4, u.OutputTokens)
				out := w.Body.String()
				if tc.valid {
					require.NoError(t, err)
					require.Contains(t, out, "event: response.completed\ndata: ")
					require.NotContains(t, out, "empty_response")
				} else {
					var failure *openAIEmptyResponseError
					require.ErrorAs(t, err, &failure)
					require.True(t, failure.free)
					require.NotContains(t, out, "response.completed")
					if w.Code == 502 {
						require.Equal(t, "empty_response", gjson.Get(out, "error.code").Str)
					} else {
						require.Equal(t, 1, strings.Count(out, "event: response.failed"))
						require.Contains(t, out, `"code":"empty_response"`)
						require.Contains(t, out, "\n\nevent: response.failed")
						if tc.name == "reasoning" {
							require.Contains(t, out, strings.Repeat("p", 10021))
						}
					}
				}
			})
		}
	}
}

func TestQuyaEmptyResponsePolicyBoundaries(t *testing.T) {
	for _, kind := range []string{"disabled", "zero", "off", "previous", "ws", "charge", "cancelled", "compact"} {
		t.Run(kind, func(t *testing.T) {
			resetGatewayForwardingSettingsCacheForTest(t)
			c, w := newOpenAIImageGenerationControlTestContext(true, "")
			repo := &emptyResponseSettingsRepo{}
			repo.data = map[string]string{}
			ctx := context.Background()
			body := "{}"
			switch kind {
			case "disabled":
				repo.data[SettingKeyOpenAIEmptyResponseEnabled] = "false"
			case "zero":
				repo.data[SettingKeyOpenAIEmptyResponseMaxRetries] = "0"
			case "off":
				repo.data[SettingKeyOpenAIEmptyResponseRetryEnabled] = "false"
			case "previous":
				body = `{"previous_response_id":"resp_parent"}`
			case "ws":
				a := &openAIHTTPWSAttempt{}
				a.sent.Store(true)
				ctx = context.WithValue(ctx, openAIHTTPWSAttemptContextKey{}, a)
			case "charge":
				repo.data[SettingKeyOpenAIEmptyResponseFree] = "false"
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "compact":
				c.Request.URL.Path += "/compact"
			}
			svc := &OpenAIGatewayService{settingService: NewSettingService(repo, &config.Config{})}
			d := svc.newOpenAIEmptyDetector(ctx, c, newOpenAIImageGenerationControlTestAccount(), &http.Response{StatusCode: 200}, "gpt-6.3-astra", "", []byte(body))
			if kind == "disabled" || kind == "compact" {
				require.Nil(t, d)
				return
			}
			u := &OpenAIUsage{}
			if kind == "charge" {
				u.InputTokens = 1
			}
			err := d.check("[DONE]", nil, u, false)
			if kind == "cancelled" {
				require.ErrorIs(t, err, context.Canceled)
				require.Empty(t, w.Body.String())
				return
			}
			var failure *openAIEmptyResponseError
			require.ErrorAs(t, err, &failure)
			require.Equal(t, kind != "charge", failure.free)
			require.Equal(t, 502, w.Code)
		})
	}
}
