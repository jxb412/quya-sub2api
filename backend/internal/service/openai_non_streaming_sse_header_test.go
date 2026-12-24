package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func newJSONBodyWithSSEContentTypeResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestHandleNonStreamingResponse_JSONBodyWithSSEContentTypeKeepsUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	body := `{"id":"resp_json_sse","object":"response","model":"gpt-5.4","status":"completed",` +
		`"output":[{"type":"message","content":[{"type":"output_text","text":"hello"}]}],` +
		`"usage":{"input_tokens":11,"output_tokens":22,"total_tokens":33}}`
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	resp := newJSONBodyWithSSEContentTypeResponse(body)

	result, err := svc.handleNonStreamingResponse(context.Background(), resp, c, &Account{ID: 1, Type: AccountTypeAPIKey}, "gpt-5.4", "gpt-5.4")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 11, result.InputTokens)
	require.Equal(t, 22, result.OutputTokens)
	require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	require.Equal(t, "resp_json_sse", gjson.Get(rec.Body.String(), "id").String())
	require.Equal(t, "hello", gjson.Get(rec.Body.String(), "output.0.content.0.text").String())
}

func TestHandleNonStreamingResponsePassthrough_JSONBodyWithSSEContentTypeKeepsUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	body := `{"id":"resp_json_sse_passthrough","object":"response","model":"gpt-5.4","status":"completed",` +
		`"output":[{"type":"message","content":[{"type":"output_text","text":"hello"}]}],` +
		`"usage":{"input_tokens":7,"output_tokens":9,"total_tokens":16}}`
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	resp := newJSONBodyWithSSEContentTypeResponse(body)

	result, err := svc.handleNonStreamingResponsePassthrough(context.Background(), resp, c, &Account{ID: 1, Type: AccountTypeAPIKey}, "gpt-5.4", "gpt-5.4")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 7, result.InputTokens)
	require.Equal(t, 9, result.OutputTokens)
	require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	require.Equal(t, "resp_json_sse_passthrough", gjson.Get(rec.Body.String(), "id").String())
	require.Equal(t, "hello", gjson.Get(rec.Body.String(), "output.0.content.0.text").String())
}

func TestSyncMislabeledJSONGenerationBoundaries(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, tc := range []struct {
			name, body            string
			status, input, output int
			failover              bool
		}{
			{"empty_without_usage", `{"id":"resp_test","object":"response","status":"completed","output":[]}`, 0, 0, 0, true},
			{"empty_with_zero_usage", `{"id":"resp_test","object":"response","status":"completed","output":[],"usage":{"input_tokens":0,"output_tokens":0}}`, 0, 0, 0, true},
			// Q30: a mislabeled but complete GPT response follows normal JSON
			// metering. "hi" and "answer" each encode to one token.
			{"visible_without_usage", `{"id":"resp_test","object":"response","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"answer"}]}]}`, 200, 1, 1, false},
			{"billed_reasoning", `{"id":"resp_test","object":"response","status":"completed","output":[{"type":"reasoning","encrypted_content":"hidden"}],"usage":{"input_tokens":12,"output_tokens":4}}`, 502, 12, 4, false},
			{"physical_sse_failed_with_usage", "event: response.failed\n" + `data: {"type":"response.failed","response":{"error":{"code":"rate_limit_exceeded","message":"too many concurrent requests"},"usage":{"input_tokens":3,"output_tokens":1}}}` + "\n\n", 502, 3, 1, false},
		} {
			t.Run(fmt.Sprintf("%s/passthrough=%t", tc.name, passthrough), func(t *testing.T) {
				upstream := &httpUpstreamRecorder{responses: []*http.Response{newJSONBodyWithSSEContentTypeResponse(tc.body)}}
				svc := newOpenAIImageGenerationControlTestService(upstream)
				c, rec := newOpenAIImageGenerationControlTestContext(true, "codex_cli_rs/0.144.1")
				account := newOpenAIImageGenerationControlTestAccount()
				account.Extra = map[string]any{"openai_passthrough": passthrough}
				result, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-5","stream":false,"input":"hi"}`))
				require.Len(t, upstream.requests, 1)
				var replay *UpstreamFailoverError
				require.Equal(t, tc.failover, errors.As(err, &replay))
				if tc.failover {
					require.True(t, replay.ShouldRetryNextAccount())
					require.Empty(t, rec.Body.String())
					return
				}
				require.Equal(t, tc.status, rec.Code, rec.Body.String())
				if tc.status == 200 {
					require.NoError(t, err)
					require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
					require.Contains(t, rec.Body.String(), "answer")
					require.EqualValues(t, tc.input, gjson.GetBytes(rec.Body.Bytes(), "usage.input_tokens").Int())
					require.EqualValues(t, tc.output, gjson.GetBytes(rec.Body.Bytes(), "usage.output_tokens").Int())
					require.EqualValues(t, tc.input+tc.output, gjson.GetBytes(rec.Body.Bytes(), "usage.total_tokens").Int())
				} else {
					require.Error(t, err)
					require.NotEmpty(t, gjson.GetBytes(rec.Body.Bytes(), "error.message").String())
				}
				require.NotNil(t, result)
				require.Equal(t, tc.input, result.Usage.InputTokens)
				require.Equal(t, tc.output, result.Usage.OutputTokens)
			})
		}
	}
}

func TestHandleNonStreamingResponse_SSEBodyWithSSEContentTypeUsesSSEBridge(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	body := "event: response.completed\n" +
		`data: {"type":"response.completed","response":{"id":"resp_sse","usage":{"input_tokens":3,"output_tokens":4}}}` + "\n\n"
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	resp := newJSONBodyWithSSEContentTypeResponse(body)

	result, err := svc.handleNonStreamingResponse(context.Background(), resp, c, &Account{ID: 1, Type: AccountTypeAPIKey}, "gpt-5.4", "gpt-5.4")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 3, result.InputTokens)
	require.Equal(t, 4, result.OutputTokens)
	require.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	require.Equal(t, "resp_sse", gjson.Get(rec.Body.String(), "id").String())
}

func TestHandleNonStreamingResponsePassthrough_SSEBodyWithSSEContentTypeUsesSSEBridge(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	body := "event: response.completed\n" +
		`data: {"type":"response.completed","response":{"id":"resp_sse_passthrough","usage":{"input_tokens":5,"output_tokens":6}}}` + "\n\n"
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	resp := newJSONBodyWithSSEContentTypeResponse(body)

	result, err := svc.handleNonStreamingResponsePassthrough(context.Background(), resp, c, &Account{ID: 1, Type: AccountTypeAPIKey}, "gpt-5.4", "gpt-5.4")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 5, result.InputTokens)
	require.Equal(t, 6, result.OutputTokens)
	require.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	require.Equal(t, "resp_sse_passthrough", gjson.Get(rec.Body.String(), "id").String())
}
