package service

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const mixedVideoRequest = `{
	"model":"gpt-6.3-astra","tools":[{"type":"video_read","execution":"server"}],
	"input":[{"role":"user","content":[
		{"type":"input_text","text":"file-a"},
		{"type":"input_video_reference","execution":"server","file_id":"file-a"},
		{"type":"input_image","detail":"high","image_url":"https://images.example.test/file-a.png"}
	]},{"role":"user","content":[
		{"type":"input_image","image_url":"data:image/png;base64,iVBORw0KGgo="},
		{"type":"input_video_reference","execution":"server","file_id":"file-b"},
		{"type":"input_video_reference","execution":"server","\u0066ile_id":"file-a"}
	]}]
}`

// The first upstream handle overlaps the second local handle. Repeated
// references must be mapped by original value, not by successive replaces.
const mixedVideoReply = `{"status":"completed","model":"gpt-6.3-astra","id":"resp_multi","output":[
	{"type":"video_metadata_call","status":"completed","file_id":"file-b"},
	{"type":"video_read_call","execution":"server","file_id":"file-remote2","status":"completed"},
	{"type":"video_read_call","execution":"server","file_id":"file-b","status":"completed"},
	{"type":"message","content":[{"type":"output_text","text":"both clips"}]}
],"usage":{"input_tokens":77,"output_tokens":9}}`

func TestQuyaVideoReadAPIKeyMixedRelay(t *testing.T) {
	for _, path := range []string{"direct", "fallback"} {
		for _, tc := range []struct {
			name                                string
			status, uploads, responses, deletes int
		}{
			{"successful", 200, 2, 1, 2},
			{"sync to SSE", 200, 2, 1, 2},
			{"sync to SSE passthrough", 200, 2, 1, 2},
			{"second upload rejected", 429, 2, 0, 1},
			{"second upload unsupported", 502, 2, 0, 1},
			{"duplicate upstream handle", 502, 2, 0, 1},
			{"invalid second receipt", 502, 2, 0, 1},
			{"only first read", 502, 2, 1, 2},
			{"upstream rejects mixed input", 400, 2, 1, 2},
			{"unresolved image", 0, 0, 0, 0},
			{"missing lease", 0, 0, 0, 0},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				c, rec := newHTTPWSPolicyTestContext("/v1/responses")
				body := []byte(mixedVideoRequest)
				files := []openaivideo.StagedFile{
					{ID: "file-a", Data: []byte("first-mp4-data")},
					{ID: "file-b", Data: []byte("second-mp4-data")},
				}
				switch tc.name {
				case "unresolved image":
					body = bytes.Replace(body, []byte(`"image_url":"https://images.example.test/file-a.png"`), []byte(`"file_id":"file-unresolved"`), 1)
				case "missing lease":
					files = files[:1]
				}
				ctx := openaivideo.WithFiles(c.Request.Context(), files)
				if path == "fallback" {
					ctx = WithOpenAIOAuth429FallbackGroup(ctx, nil)
				}
				account := testVideoAPIAccount()
				account.Credentials["base_url"] = "https://relay.example.com/v1"
				account.Extra = map[string]any{CodexVideoReadBridgeExtraKey: true}
				if strings.HasPrefix(tc.name, "sync to SSE") {
					account.Extra["openai_sync_upstream_stream"] = true
					account.Extra["openai_passthrough"] = strings.HasSuffix(tc.name, "passthrough")
					require.True(t, shouldForceOpenAISyncUpstreamStream(c, account, body))
				}
				account.Status, account.Schedulable = StatusActive, true
				uploads, responses := 0, 0
				var deletes []string
				upstream := &scriptedVideoUpstream{handler: func(req *http.Request, data []byte, _ int) (*http.Response, error) {
					require.True(t, HTTPUpstreamRedirectsDisabled(req.Context()))
					switch {
					case req.Method == http.MethodDelete:
						require.NoError(t, req.Context().Err())
						deletes = append(deletes, req.URL.Path)
						return testVideoAPIHTTP(200, "{}"), nil
					case req.URL.Path == "/v1/files":
						require.Less(t, uploads, len(files))
						require.True(t, bytes.Contains(data, files[uploads].Data))
						uploads++
						if uploads == 1 {
							return testVideoAPIHTTP(200, `{"id":"file-b"}`), nil
						}
						switch tc.name {
						case "second upload rejected":
							return testVideoAPIHTTP(429, `{"error":{"message":"slow down"}}`), nil
						case "second upload unsupported":
							return testVideoAPIHTTP(404, "{}"), nil
						case "duplicate upstream handle":
							return testVideoAPIHTTP(200, `{"id":"file-b"}`), nil
						case "invalid second receipt":
							return testVideoAPIHTTP(200, `{"id":"file-remote2","id":"file-other"}`), nil
						}
						return testVideoAPIHTTP(200, `{"id":"file-remote2"}`), nil
					default:
						responses++
						require.Equal(t, "/v1/responses", req.URL.Path)
						require.False(t, gjson.GetBytes(data, "stream").Bool(), "hosted video_read must stay synchronous")
						if path == "direct" {
							require.Equal(t, "application/json", req.Header.Get("Accept"))
						}
						require.Equal(t, "file-a", gjson.GetBytes(data, "input.0.content.0.text").String())
						require.Equal(t, "file-b", gjson.GetBytes(data, "input.0.content.1.file_id").String())
						require.Equal(t, "file-remote2", gjson.GetBytes(data, "input.1.content.1.file_id").String())
						require.Equal(t, "file-b", gjson.GetBytes(data, "input.1.content.2.file_id").String())
						for _, p := range []string{"input.0.content.2", "input.1.content.0"} {
							require.JSONEq(t, gjson.Get(mixedVideoRequest, p).Raw, gjson.GetBytes(data, p).Raw)
						}
						if tc.name == "only first read" {
							return testVideoAPIHTTP(200, strings.Replace(mixedVideoReply, "file-remote2", "file-b", 1)), nil
						}
						if tc.name == "upstream rejects mixed input" {
							return testVideoAPIHTTP(400, `{"error":{"message":"one video only"}}`), nil
						}
						return testVideoAPIHTTP(200, mixedVideoReply), nil
					}
				}}
				svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
				lease, err := svc.VideoStore().AcquireWorkingLease()
				require.NoError(t, err)
				defer lease.ReleaseAll()
				ctx = openaivideo.WithWorkingLease(ctx, lease)
				c.Request = c.Request.WithContext(ctx)
				var result *OpenAIForwardResult
				if path == "direct" {
					result, err = svc.Forward(ctx, c, account, body)
				} else {
					result, err = svc.ForwardVideoReadAPIKey(ctx, c, account, body)
				}
				require.Equal(t, tc.uploads, uploads)
				require.Equal(t, tc.responses, responses)
				require.Len(t, deletes, tc.deletes)
				if tc.deletes > 0 {
					require.Contains(t, deletes, "/v1/files/file-b")
				}
				if tc.deletes > 1 {
					require.Contains(t, deletes, "/v1/files/file-remote2")
				}
				require.Zero(t, svc.VideoStore().WorkingUsed())
				if tc.status != 0 {
					require.Equal(t, tc.status, rec.Code)
				}
				if tc.status == 200 || tc.name == "only first read" {
					require.NotNil(t, result)
					require.Equal(t, 77, result.Usage.InputTokens)
				}
				if tc.status != 200 {
					require.Error(t, err)
					var failover *UpstreamFailoverError
					require.False(t, errors.As(err, &failover))
					require.NotContains(t, rec.Body.String(), "both clips")
					return
				}
				require.NoError(t, err)
				if strings.HasPrefix(tc.name, "sync to SSE") {
					require.True(t, shouldForceOpenAISyncUpstreamStream(c, account, []byte(`{"input":"hello"}`)))
				}
				require.Equal(t, "file-a", gjson.Get(rec.Body.String(), "output.0.file_id").String())
				require.Equal(t, "file-b", gjson.Get(rec.Body.String(), "output.1.file_id").String())
				require.Equal(t, "file-a", gjson.Get(rec.Body.String(), "output.2.file_id").String())
				require.NotContains(t, rec.Body.String(), "file-remote2")
			})
		}
	}
}

func TestQuyaVideoReadAPIKeyRequiresReadPerFile(t *testing.T) {
	ctx := openaivideo.WithFiles(context.Background(), []openaivideo.StagedFile{
		{ID: "file-a", Data: []byte("a")}, {ID: "file-b", Data: []byte("b")},
	})
	refs := newVideoAPIReferences(ctx, []byte(mixedVideoRequest))
	require.NotNil(t, refs)
	require.True(t, refs.bind("file-a", "file-b"))
	require.True(t, refs.bind("file-b", "file-remote2"))
	for _, replacement := range []string{
		`"file_id":"file-other"`,
		`"video_index":2`,
		`"file_id":"file-remote2","file_id":"file-b"`,
		`"file_id":"file-remote2","video_index":1`,
		`"file_id":"file-remote2","error":{"code":"unsupported"}`,
	} {
		reply := strings.Replace(mixedVideoReply, `"file_id":"file-remote2"`, replacement, 1)
		_, ok := refs.response([]byte(reply), 1<<20)
		require.False(t, ok)
	}
	for _, reply := range []string{
		strings.Replace(mixedVideoReply, "completed", "in_progress", 1),
		strings.Replace(mixedVideoReply, `{"type":"message"`, `{"type":"video_read_call_output","status":"completed","output":"decoder error"},{"type":"message"`, 1),
	} {
		_, ok := refs.response([]byte(reply), 1<<20)
		require.False(t, ok)
	}
}
