package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAILocalInputLimitDispatch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tt := range []struct{ protocol, body string }{
		{APIProtocolChatCompletions, `{"messages":[{"role":"user","content":"早上好"},{"role":"assistant","tool_calls":[{"function":{"name":"save","arguments":"%s"}}]}]}`},
		{APIProtocolResponses, `{"stream":true,"input":[{"type":"function_call_output","output":"%s"}]}`},
		{APIProtocolAnthropic, `{"messages":[{"role":"user","content":[{"type":"tool_result","content":[{"type":"text","text":"%s"}]}]}]}`},
		{APIProtocolResponses, `{"tools":[{"type":"function","name":"search","description":"%s"}],"input":"hi"}`},
	} {
		t.Run(tt.protocol, func(t *testing.T) {
			a := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{OpenAIInputLimitEnabledExtraKey: true, OpenAIMaxInputTokensExtraKey: 64}}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest("POST", "/v1/"+tt.protocol, nil)
			body := []byte(fmt.Sprintf(tt.body, strings.Repeat(" test", 100)))
			called := false
			s := new(OpenAIGatewayService)
			result, err := s.withOpenAIHTTPWSPolicy(context.Background(), c, a, body, tt.protocol, "", func(context.Context) (*OpenAIForwardResult, error) {
				called = true
				return nil, nil
			})
			require.False(t, called)
			require.Nil(t, result)
			require.ErrorIs(t, err, ErrOpenAILocalInputLimit)
			require.Equal(t, http.StatusBadRequest, rec.Code)
			require.Equal(t, "invalid_request_error", gjson.Get(rec.Body.String(), "error.type").String())
			require.Equal(t, "context_length_exceeded", gjson.Get(rec.Body.String(), "error.code").String())
			if tt.protocol == APIProtocolAnthropic {
				require.Equal(t, "error", gjson.Get(rec.Body.String(), "type").String())
			}
		})
	}
}

func TestOpenAILocalInputLimitToggle(t *testing.T) {
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: map[string]any{OpenAIMaxInputTokensExtraKey: 2}}
	s := new(OpenAIGatewayService)
	for _, tc := range []struct {
		enabled bool
		input   string
		forward bool
	}{
		{false, "one two three", true},
		{true, "one two", true},
		{true, "one two three", false},
		{false, "one two three", true},
	} {
		a.Extra[OpenAIInputLimitEnabledExtraKey] = tc.enabled
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		body := []byte(fmt.Sprintf(`{"input":%q}`, tc.input))
		called := false
		_, err := s.withOpenAIHTTPWSPolicy(context.Background(), c, a, body, APIProtocolResponses, "", func(context.Context) (*OpenAIForwardResult, error) {
			called = true
			return nil, nil
		})
		require.Equal(t, tc.forward, called)
		if tc.forward {
			require.NoError(t, err)
			require.False(t, c.Writer.Written())
		} else {
			require.ErrorIs(t, err, ErrOpenAILocalInputLimit)
			require.Equal(t, http.StatusBadRequest, rec.Code)
		}
	}
}

func TestOpenAILocalInputLimitAfterCompactHeartbeat(t *testing.T) {
	c, rec := newCompactBridgeTestContext(t, true)
	stop := StartOpenAICompactSSEKeepalive(c, keepaliveTestInterval)
	defer stop()
	waitForKeepaliveBeats()
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{OpenAIInputLimitEnabledExtraKey: true, OpenAIMaxInputTokensExtraKey: 1}}
	body := []byte(`{"model":"gpt-6.3-astra","input":"hello world"}`)
	_, err := new(OpenAIGatewayService).withOpenAIHTTPWSPolicy(context.Background(), c, a, body, APIProtocolResponses, "", nil)
	require.ErrorIs(t, err, ErrOpenAILocalInputLimit)
	require.True(t, IsResponseCommitted(c))
	require.True(t, StopOpenAICompactSSEKeepaliveCommitted(c))
	require.Equal(t, http.StatusOK, rec.Code)
	frame := stripKeepaliveComments(rec.Body.String())
	require.Equal(t, 1, strings.Count(frame, "event: response.failed"))
	_, data, ok := strings.Cut(frame, "data: ")
	require.True(t, ok)
	require.True(t, gjson.Valid(data))
	require.Equal(t, "gpt-6.3-astra", gjson.Get(data, "response.model").String())
	require.Equal(t, "context_length_exceeded", gjson.Get(data, "response.error.code").String())
}

func TestOpenAILocalInputLimitWithoutSettings(t *testing.T) {
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	body := []byte(`{"model":"gpt-6.3-astra","input":"` + strings.Repeat(" 123", 470000) + `"}`)
	rejection := checkOpenAIInputLimit(nil, a, body)
	require.NotNil(t, rejection)
	require.Equal(t, 922000, rejection.Limit)
	a.Extra = map[string]any{OpenAIInputLimitEnabledExtraKey: false}
	require.Nil(t, checkOpenAIInputLimit(nil, a, body))
}

func TestOpenAILocalInputLimitBoundary(t *testing.T) {
	body := []byte(`{"model":"gpt-6.3-astra","instructions":"hello","input":" world","max_output_tokens":99999}`)
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: map[string]any{}}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	require.Nil(t, checkOpenAIInputLimit(c, a, body))
	a.Extra[OpenAIMaxInputTokensExtraKey] = 1
	require.NotNil(t, checkOpenAIInputLimit(c, a, body), "imports with only a custom ceiling inherit the enabled default")
	a.Extra[OpenAIInputLimitEnabledExtraKey] = true
	a.Extra[OpenAIMaxInputTokensExtraKey] = 2
	require.Nil(t, checkOpenAIInputLimit(c, a, body))
	a.Extra[OpenAIMaxInputTokensExtraKey] = 1
	require.NotNil(t, checkOpenAIInputLimit(c, a, body))
	require.Nil(t, checkOpenAIInputLimit(c, a, []byte(`{"input":"hello"}`)))
	a.Extra[OpenAIMaxInputTokensExtraKey] = 20
	media := []byte(`{"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,` + strings.Repeat("ABCD", 20000) + `"}]}]}`)
	require.Nil(t, checkOpenAIInputLimit(nil, a, media))
	require.NotNil(t, checkOpenAIInputLimit(nil, a, []byte(`{"input":"`+strings.Repeat("你好世界", 800)+`"}`)))
}
