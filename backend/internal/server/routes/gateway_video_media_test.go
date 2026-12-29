package routes

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGatewayVideoReadMixedMedia(t *testing.T) {
	const policy = `{"enabled":true,"user_rpm":2,"user_concurrency":1,"oauth_concurrency":2,"api_key_fallback":false,"max_videos":1,"user_limits":[{"user_id":901,"concurrency":5,"rpm":37}]}`
	limits := &videoRouteLimits{}
	h := newVideoRouteHarness(t, true, service.PlatformOpenAI, []service.Account{newOAuthVideoTestAccount(101, 1, nil)}, videoRouteOptions{policy: policy, limits: limits})
	upload := func(user string, data []byte) string {
		t.Helper()
		w := httptest.NewRecorder()
		h.router.ServeHTTP(w, buildMultipartMP4Request(t, "/v1/files", user, data))
		require.Equal(t, 200, w.Code, w.Body.String())
		return gjson.GetBytes(w.Body.Bytes(), "id").String()
	}
	post := func(parts string, want int) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5.4","tools":[{"type":"video_read","execution":"server"}],"input":[{"role":"user","content":[{"type":"input_text","text":"Verify frames."},`+parts+`]}]}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer sk-video-alice")
		w := httptest.NewRecorder()
		h.router.ServeHTTP(w, req)
		require.Equal(t, want, w.Code, w.Body.String())
		return w.Body.String()
	}
	video := func(id string) string {
		return `{"type":"input_video_reference","execution":"server","file_id":"` + id + `"}`
	}
	img := func(id string) string { return `{"type":"input_image","detail":"low","file_id":"` + id + `"}` }
	png, err := base64.StdEncoding.DecodeString(routeVideoFrameBase64)
	require.NoError(t, err)
	v := upload("sk-video-alice", routeTestMP4Bytes())
	v2 := upload("sk-video-alice", routeTestMP4Bytes())
	ref := upload("sk-video-alice", png)
	other := upload("sk-video-bob", png)
	post(video(v)+","+img(other), 404)
	post(video(v)+","+img(v2), 400)
	post(video(ref), 400)
	post(video(v)+","+video(v2), 400)
	post(video(v)+`,{"type":"input_image","image_url":"DATA:image/jpeg;BASE64,`+routeVideoFrameBase64+`"}`, 400)
	require.Empty(t, h.upstream.snapshot())
	require.Zero(t, limits.users)
	resp := post(video(v)+","+img(ref)+`,{"type":"input_image","image_url":"https://example.com/product.png"},`+video(v), 200)
	require.Equal(t, "video_read_call", gjson.Get(resp, "output.0.type").String())
	require.Equal(t, int64(155), gjson.Get(resp, "usage.total_tokens").Int())
	require.Equal(t, 1, limits.users)
	require.Equal(t, 5, limits.userConcurrency)
	require.Equal(t, 37, limits.userRPM)
	require.Zero(t, limits.held)
	turns := 0
	for _, call := range h.upstream.snapshot() {
		if !strings.Contains(call.url, "/codex/responses") {
			continue
		}
		turns++
		require.NotContains(t, string(call.body), ref)
		require.Contains(t, string(call.body), "data:image/png;base64,"+routeVideoFrameBase64)
		require.Contains(t, string(call.body), "https://example.com/product.png")
	}
	require.Equal(t, 2, turns)
}
