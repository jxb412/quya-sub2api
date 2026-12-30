package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Successful protocol fixtures need a usable answer independently of usage.
const openAIWSTestTextOutput = `[{"type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"ok","annotations":[]}]}]`

func TestOpenAIWSClientEmptyResponsePerTurn(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const reasoning = `{"type":"response.reasoning_summary_text.delta","response_id":"resp_empty","delta":"thinking"}`
	const empty = `{"type":"response.completed","sequence_number":7,"response":{"id":"resp_empty","created_at":1820000010,"model":"gpt-5.1","status":"completed","output":[{"type":"reasoning","summary":[]}],"usage":{"input_tokens":9,"output_tokens":4,"output_tokens_details":{"reasoning_tokens":4}},"tool_usage":{"image_gen":{"input_tokens_details":{"image_tokens":3}}}}}`
	const tool = `{"type":"response.done","response":{"id":"resp_tool","model":"gpt-5.1","output":[{"type":"function_call","name":"ask","arguments":"{}","call_id":"call_1"}],"usage":{"input_tokens":2,"output_tokens":3}}}`
	turns := [][]string{{quyaWSUsageDelta, quyaWSUsageCompleted}, {reasoning, empty}, {tool}}
	for _, mode := range []string{"pool", "passthrough", "bridge"} {
		t.Run(mode, func(t *testing.T) {
			type outcome struct {
				result *OpenAIForwardResult
				err    error
			}
			results := make(chan outcome, 4)
			hooks := &OpenAIWSIngressHooks{AfterTurn: func(_ int, r *OpenAIForwardResult, err error) {
				results <- outcome{r, err}
			}}
			var server *httptest.Server
			var passthrough *stagedPassthroughConn
			var bridge *httpUpstreamRecorder
			if mode == "passthrough" {
				passthrough = newStagedPassthroughConn()
				svc := newPassthroughLifecycleService(passthroughLifecycleConfig(), passthrough)
				server, _ = startPassthroughLifecycleServerWithHooks(t, t.Context(), svc, passthroughLifecycleAccount(), func(*gin.Context) *OpenAIWSIngressHooks { return hooks })
				defer server.Close()
			} else {
				var frames []string
				for _, events := range turns {
					frames = append(frames, events...)
				}
				svc, account := newSafetyReviewForwardV2Service(t, frames...)
				defer svc.openaiWSPool.Close()
				if mode == "bridge" {
					svc.cfg.Gateway.OpenAIWS.HTTPBridgeEnabled = true
					svc.cfg.Gateway.OpenAIWS.HTTPBridgeThresholdBytes = 1
					bridge = &httpUpstreamRecorder{}
					for _, events := range turns {
						sse := "data: " + strings.Join(events, "\n\ndata: ") + "\n\n"
						bridge.responses = append(bridge.responses, &http.Response{
							StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(sse)),
						})
					}
					svc.httpUpstream = bridge
				}
				server, _ = startWSIngressTestServerWithHooks(t, svc, account, hooks)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			conn, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", nil)
			require.NoError(t, err)
			defer func() { _ = conn.CloseNow() }()
			for i, events := range turns {
				require.NoError(t, conn.Write(ctx, coderws.MessageText, []byte(quyaWSUsageCreate)))
				if passthrough != nil {
					requirePassthroughUpstreamWrite(t, passthrough, time.Second)
					for _, event := range events {
						passthrough.Send(event)
					}
				}
				var terminal []byte
				for j := range events {
					_, frame, err := conn.Read(ctx)
					require.NoError(t, err)
					if j < len(events)-1 {
						require.Equal(t, gjson.Get(events[j], "type").Str, gjson.GetBytes(frame, "type").Str)
					}
					terminal = frame
				}
				var got outcome
				select {
				case got = <-results:
				case <-ctx.Done():
					t.Fatal("missing turn result")
				}
				require.NotNil(t, got.result)
				require.Equal(t, got.result.UpstreamTerminalEvent, gjson.GetBytes(terminal, "type").Str)
				if i != 1 {
					require.NoError(t, got.err)
					require.False(t, got.result.EmptyResponse)
					require.Equal(t, gjson.Get(events[len(events)-1], "type").Str, got.result.UpstreamTerminalEvent)
					continue
				}
				require.ErrorAs(t, got.err, new(*openAIEmptyResponseError))
				require.True(t, got.result.EmptyResponse)
				require.True(t, got.result.EmptyResponseFree)
				require.Equal(t, "response.failed", got.result.UpstreamTerminalEvent)
				require.Equal(t, "failed", gjson.GetBytes(terminal, "response.status").Str)
				require.Equal(t, "empty_response", gjson.GetBytes(terminal, "response.error.code").Str)
				require.Equal(t, int64(7), gjson.GetBytes(terminal, "sequence_number").Int())
				require.Equal(t, "resp_empty", gjson.GetBytes(terminal, "response.id").Str)
				require.Equal(t, "resp_empty", got.result.RequestID)
				require.JSONEq(t, gjson.Get(empty, "response.usage").Raw, gjson.GetBytes(terminal, "response.usage").Raw)
				require.Equal(t, 9, got.result.Usage.InputTokens)
				require.Equal(t, 4, got.result.Usage.OutputTokens)
				require.Equal(t, 3, got.result.Usage.ImageInputTokens)
			}
			if bridge != nil {
				require.Len(t, bridge.requests, len(turns))
			}
		})
	}
}

func TestOpenAIWSClientEmptyResponseBypass(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, payload string
		disabled      bool
	}{
		{"prewarm", `{"type":"response.create","model":"gpt-5.1","generate":false}`, false},
		{"compaction", `{"type":"response.create","model":"gpt-5.1","input":[{"type":"compaction_trigger"}]}`, false},
		{"disabled", quyaWSUsageCreate, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetGatewayForwardingSettingsCacheForTest(t)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
			svc := &OpenAIGatewayService{}
			if tc.disabled {
				repo := &emptyResponseSettingsRepo{}
				repo.data = map[string]string{SettingKeyOpenAIEmptyResponseEnabled: "false"}
				svc.settingService = NewSettingService(repo, &config.Config{})
			}
			d := svc.newOpenAIWSClientEmptyDetector(t.Context(), c, passthroughLifecycleAccount(), []byte(tc.payload), "gpt-5.1", "")
			require.Nil(t, d)
			require.Nil(t, d.checkWSFrame("response.completed", []byte(quyaWSUsageCompleted), nil))
			require.Empty(t, rec.Body.String())
		})
	}
}
