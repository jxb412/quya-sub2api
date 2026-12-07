//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIResponsesTooManyPreservesImagePolicy(t *testing.T) {
	const rejection = `{"error":{"message":"Too many active operations"}}`
	account := newOpenAIImageGenerationControlTestAccount()
	for _, tc := range []struct {
		name string
		body string
		want int
	}{
		{"explicit tool", `{"model":"gpt-5","input":"draw","tools":[{"type":"image_generation"}]}`, http.StatusRequestTimeout},
		{"image model", `{"model":"gpt-image-1","input":"draw"}`, http.StatusRequestTimeout},
		{"passive catalog", `{"model":"gpt-5","input":"hello","tools":[{"type":"namespace","name":"image_gen","tools":[]}]}`, http.StatusTooManyRequests},
		{"analyze image", `{"model":"gpt-5","input":[{"role":"user","content":[{"type":"input_image","image_url":"https://example.invalid/img.png"}]}]}`, http.StatusTooManyRequests},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusRequestTimeout, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(rejection)),
			}}
			svc := newOpenAIImageGenerationControlTestService(upstream)
			c, _ := newHTTPWSPolicyTestContext("/v1/responses")
			_, err := svc.Forward(context.Background(), c, account, []byte(tc.body))
			var failover *UpstreamFailoverError
			require.ErrorAs(t, err, &failover)
			require.Equal(t, tc.want, failover.StatusCode)
			require.Len(t, upstream.requests, 1)
		})
	}
}

func TestOpenAIWSPassthroughTooManyTracksCurrentTurn(t *testing.T) {
	const textTurn = `{"type":"response.create","model":"gpt-5.1","input":"hello"}`
	const imageTurn = `{"type":"response.create","model":"gpt-5.1","input":"draw","tools":[{"type":"image_generation"}]}`
	for _, tc := range []struct {
		name, first, second string
		wantReconnect       bool
	}{
		{"image then text", imageTurn, textTurn, true},
		{"text then image", textTurn, imageTurn, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := newStagedPassthroughConn()
			svc := newPassthroughLifecycleService(passthroughLifecycleConfig(), upstream)
			server, _ := startPassthroughLifecycleServer(t, t.Context(), svc, passthroughLifecycleAccount())
			defer server.Close()
			client := dialPassthroughLifecycleClientWithPayload(t, server, tc.first)
			defer func() { _ = client.CloseNow() }()
			requirePassthroughUpstreamWrite(t, upstream, 3*time.Second)
			upstream.Send(`{"type":"response.completed","response":{"id":"resp_first","model":"gpt-5.1","usage":{"input_tokens":1,"output_tokens":1}}}`)
			_, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
			require.NoError(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(tc.second)))
			requirePassthroughUpstreamWrite(t, upstream, 3*time.Second)
			upstream.Send(`{"type":"error","error":{"type":"authentication_error","message":"Too many active operations"}}`)
			frame, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
			if tc.wantReconnect {
				require.Equal(t, coderws.StatusTryAgainLater, coderws.CloseStatus(err))
			} else {
				require.NoError(t, err)
				require.Equal(t, "Too many active operations", gjson.GetBytes(frame, "error.message").String())
			}
		})
	}
}
