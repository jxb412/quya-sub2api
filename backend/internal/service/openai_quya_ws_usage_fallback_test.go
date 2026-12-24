package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	quyaWSUsageCreate    = `{"type":"response.create","model":"gpt-5.1","input":"Tell me something interesting"}`
	quyaWSUsageDelta     = `{"type":"response.output_text.delta","response_id":"resp_generated","delta":"Hello from the upstream model!"}`
	quyaWSUsageCompleted = `{"type":"response.completed","response":{"id":"resp_generated","model":"gpt-5.1","status":"completed","usage":null}}`
)

func requireQuyaWSUsageMatchesResult(t *testing.T, usage gjson.Result, result *OpenAIForwardResult) {
	t.Helper()
	require.NotNil(t, result)
	require.Positive(t, result.Usage.InputTokens)
	require.Positive(t, result.Usage.OutputTokens)
	require.Equal(t, int64(result.Usage.InputTokens), usage.Get("input_tokens").Int())
	require.Equal(t, int64(result.Usage.OutputTokens), usage.Get("output_tokens").Int())
	require.Equal(t, int64(result.Usage.InputTokens+result.Usage.OutputTokens), usage.Get("total_tokens").Int())
}

func TestQuyaWSUsageFallbackHTTPClient(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, stream := range []bool{false, true} {
		t.Run("stream="+strconv.FormatBool(stream), func(t *testing.T) {
			events := []string{quyaWSUsageDelta, quyaWSUsageCompleted}
			if !stream {
				events = []string{`{"type":"response.done","response":{"id":"resp_sync","status":"completed","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Sync reply"}]}]}}`}
			}
			svc, account := newSafetyReviewForwardV2Service(t, events...)
			defer svc.openaiWSPool.Close()
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/openai/v1/responses", nil)
			c.Request.Header.Set("User-Agent", "codex_cli_rs/0.98.0")
			body := `{"model":"gpt-5.1","input":"Tell me something interesting","stream":` + strconv.FormatBool(stream) + `}`
			result, err := svc.Forward(t.Context(), c, account, []byte(body))
			require.NoError(t, err)
			require.True(t, result.OpenAIWSMode)
			out := rec.Body.String()
			if !stream {
				requireQuyaWSUsageMatchesResult(t, gjson.Get(out, "usage"), result)
				return
			}
			var terminal gjson.Result
			for _, line := range strings.Split(out, "\n") {
				if data, ok := extractOpenAISSEDataLine(line); ok && gjson.Get(data, "type").String() == "response.completed" {
					terminal = gjson.Get(data, "response.usage")
				}
			}
			requireQuyaWSUsageMatchesResult(t, terminal, result)
		})
	}
}

func TestQuyaWSUsageFallbackIngressPerTurn(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const zero = `{"type":"response.done","response":{"id":"resp_zero","status":"completed","usage":{"input_tokens":0,"output_tokens":0,"total_tokens":0}}}`
	for _, mode := range []string{"pool", "passthrough"} {
		t.Run(mode, func(t *testing.T) {
			results := make(chan *OpenAIForwardResult, 4)
			hooks := &OpenAIWSIngressHooks{AfterTurn: func(_ int, result *OpenAIForwardResult, _ error) {
				results <- result
			}}
			var server *httptest.Server
			var upstream *stagedPassthroughConn
			if mode == "passthrough" {
				upstream = newStagedPassthroughConn()
				svc := newPassthroughLifecycleService(passthroughLifecycleConfig(), upstream)
				server, _ = startPassthroughLifecycleServerWithHooks(t, t.Context(), svc, passthroughLifecycleAccount(), func(*gin.Context) *OpenAIWSIngressHooks { return hooks })
				defer server.Close()
			} else {
				svc, account := newSafetyReviewForwardV2Service(t, zero, quyaWSUsageDelta, quyaWSUsageCompleted)
				defer svc.openaiWSPool.Close()
				server, _ = startWSIngressTestServerWithHooks(t, svc, account, hooks)
			}
			client := dialPassthroughLifecycleClientWithPayload(t, server, quyaWSUsageCreate)
			defer func() { _ = client.CloseNow() }()
			afterTurn := func() *OpenAIForwardResult {
				select {
				case result := <-results:
					require.NotNil(t, result)
					return result
				case <-time.After(3 * time.Second):
					t.Fatal("missing WS turn result")
					return nil
				}
			}
			if upstream != nil {
				requirePassthroughUpstreamWrite(t, upstream, time.Second)
				upstream.Send(zero)
			}
			first, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
			require.NoError(t, err)
			require.JSONEq(t, gjson.Get(zero, "response.usage").Raw, gjson.GetBytes(first, "response.usage").Raw)
			require.Equal(t, OpenAIUsage{}, afterTurn().Usage)

			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(quyaWSUsageCreate)))
			if upstream != nil {
				requirePassthroughUpstreamWrite(t, upstream, time.Second)
				upstream.Send(quyaWSUsageDelta)
				upstream.Send(quyaWSUsageCompleted)
			}
			delta, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
			require.NoError(t, err)
			require.JSONEq(t, quyaWSUsageDelta, string(delta))
			second, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
			require.NoError(t, err)
			requireQuyaWSUsageMatchesResult(t, gjson.GetBytes(second, "response.usage"), afterTurn())
		})
	}
}

func TestQuyaWSUsageFallbackHTTPBridge(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, terminal string
		disconnect     bool
	}{
		{"completed", quyaWSUsageCompleted, false},
		{"incomplete", `{"type":"response.incomplete","response":{"id":"resp_generated","status":"incomplete"}}`, false},
		{"disconnected", quyaWSUsageCompleted, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sse := "data: " + quyaWSUsageDelta + "\n\ndata: " + tc.terminal + "\n\n"
			upstream := &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(sse)),
			}}
			svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
			account := &Account{ID: 903, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
			var terminal []byte
			result, err := svc.proxyOpenAIWSHTTPBridgeTurn(t.Context(), c, account, "test", []byte(quyaWSUsageCreate), len(quyaWSUsageCreate), "gpt-5.1", "", "", "", "", 1, nil, func(message []byte) error {
				if tc.disconnect {
					return io.EOF
				}
				terminal = message
				return nil
			})
			require.NoError(t, err)
			require.NotNil(t, result)
			usage := gjson.GetBytes(terminal, "response.usage")
			if tc.disconnect || tc.name == "incomplete" {
				require.False(t, usage.Exists())
				require.Equal(t, OpenAIUsage{}, result.Usage)
				return
			}
			requireQuyaWSUsageMatchesResult(t, usage, result)
		})
	}
}
