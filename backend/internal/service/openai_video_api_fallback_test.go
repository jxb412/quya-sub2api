package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const testVideoAPIFileID = "file-11223344556677889900aabb"
const testVideoAPIReply = `{"id":"resp_test","object":"response","status":"completed","model":"provider-model","service_tier":"default","output":[{"type":"video_read_call","status":"completed"},{"type":"message","content":[{"type":"output_text","text":"green"}]}],"usage":{"input_tokens":34,"input_tokens_details":{"cached_tokens":12},"output_tokens":3}}`

type testVideoAPIUpstream struct {
	HTTPUpstream
	send func(*http.Request, string, int64) (*http.Response, error)
}

func (u *testVideoAPIUpstream) Do(r *http.Request, proxy string, id int64, _ int) (*http.Response, error) {
	return u.send(r, proxy, id)
}

func testVideoAPIAccount() *Account {
	return &Account{ID: 241, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-channel", "base_url": "https://video.example.test/prefix/v1/responses",
			"model_mapping": map[string]any{"alias": "gpt-6.3-astra"}},
	}
}

func testVideoAPIHTTP(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}, "X-Request-Id": {"request-example"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestQuyaVideoReadAPIKeyChannel(t *testing.T) {
	c, rec := newHTTPWSPolicyTestContext("/v1/responses")
	c.Request.Header.Set("Cookie", "private=client")
	c.Request.Header.Set("Authorization", "Bearer client-key")
	c.Request.Header.Set("ChatGPT-Account-ID", "old-account")
	c.Request.Header.Set("Idempotency-Key", "original")
	account := testVideoAPIAccount()
	account.Proxy = &Proxy{ID: 97, Protocol: "https", Host: "proxy.example.test", Port: 8443}
	account.ProxyID = &account.Proxy.ID
	payload := []byte(`{"model":"alias","stream":false,"service_tier":"fast","tools":[{"type":"video_read","execution":"server"}],"input":[{"role":"user","content":[{"type":"input_text","text":"file-11223344556677889900aabb"}]},{"role":"user","content":[{"type":"input_video_reference","execution":"server","file_id":"file-11223344556677889900aabb"}]}]}`)
	video := testVideoMP4Bytes()
	ctx := openaivideo.WithFile(WithOpenAIOAuth429FallbackGroup(c.Request.Context(), nil), testVideoAPIFileID, video)
	ctx = openaivideo.WithClientModel(ctx, "visible-model")
	c.Request = c.Request.WithContext(ctx)
	var calls []string
	upstream := &testVideoAPIUpstream{}
	upstream.send = func(req *http.Request, proxy string, id int64) (*http.Response, error) {
		require.True(t, HTTPUpstreamRedirectsDisabled(req.Context()))
		_, bounded := req.Context().Deadline()
		require.True(t, bounded)
		require.Equal(t, account.Proxy.URL(), proxy)
		require.Equal(t, account.ID, id)
		require.Equal(t, "video.example.test", req.URL.Host)
		require.Equal(t, "https", req.URL.Scheme)
		require.Equal(t, "Bearer test-channel", req.Header.Get("Authorization"))
		for _, name := range []string{"Cookie", "ChatGPT-Account-ID", "Idempotency-Key"} {
			require.Empty(t, req.Header.Get(name))
		}
		calls = append(calls, req.Method+" "+req.URL.Path)
		switch len(calls) {
		case 1:
			form, e := req.MultipartReader()
			require.NoError(t, e)
			fields, e := form.ReadForm(1024 * 1024)
			require.NoError(t, e)
			defer func() { require.NoError(t, fields.RemoveAll()) }()
			require.Equal(t, []string{"user_data"}, fields.Value["purpose"])
			require.Len(t, fields.File["file"], 1)
			reader, e := fields.File["file"][0].Open()
			require.NoError(t, e)
			data, e := io.ReadAll(reader)
			require.NoError(t, e)
			require.NoError(t, reader.Close())
			require.Equal(t, video, data)
			return testVideoAPIHTTP(200, `{"id":"file-upstream01"}`), nil
		case 2:
			data, e := io.ReadAll(req.Body)
			require.NoError(t, e)
			require.Equal(t, "file-upstream01", gjson.GetBytes(data, "input.1.content.0.file_id").String())
			require.Equal(t, testVideoAPIFileID, gjson.GetBytes(data, "input.0.content.0.text").String())
			require.Equal(t, "gpt-6.3-astra", gjson.GetBytes(data, "model").String())
			require.Equal(t, "priority", gjson.GetBytes(data, "service_tier").String())
			require.False(t, gjson.GetBytes(data, "stream").Bool())
			require.False(t, bytes.Contains(data, video))
			return testVideoAPIHTTP(200, testVideoAPIReply), nil
		default:
			return testVideoAPIHTTP(200, `{"deleted":true}`), nil
		}
	}
	svc := &OpenAIGatewayService{httpUpstream: upstream}
	res, err := svc.ForwardVideoReadAPIKey(ctx, c, account, payload)
	require.NoError(t, err)
	require.Equal(t, []string{"POST /prefix/v1/files", "POST /prefix/v1/responses", "DELETE /prefix/v1/files/file-upstream01"}, calls)
	require.Equal(t, "visible-model", gjson.Get(rec.Body.String(), "model").String())
	require.Equal(t, "provider-model", res.UpstreamResponseModel)
	require.Equal(t, "request-example", res.RequestID)
	require.Equal(t, "resp_test", res.ResponseID)
	require.Equal(t, "gpt-6.3-astra", res.BillingModel)
	require.NotNil(t, res.ServiceTier)
	require.Equal(t, "priority", *res.ServiceTier)
	require.Equal(t, "default", res.UpstreamResponseServiceTier)
	require.Equal(t, 34, res.Usage.InputTokens)
	require.Equal(t, 12, res.Usage.CacheReadInputTokens)
	require.Equal(t, 3, res.Usage.OutputTokens)
	require.Empty(t, res.TurnUsages)
	require.Equal(t, testVideoAPIFileID, gjson.GetBytes(payload, "input.1.content.0.file_id").String())
}

func TestQuyaVideoReadAPIKeyFailureStopsReplay(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		count, status, input int
	}{
		{"upload redirect", 1, 502, 0},
		{"unsafe file id", 1, 502, 0},
		{"upload 429", 1, 429, 0},
		{"upload disconnect", 1, 502, 0},
		{"responses disconnect", 3, 502, 0},
		{"responses 429", 3, 429, 14},
		{"text only", 3, 502, 34},
		{"cancel after upload", 2, 0, 0},
		{"cancel during generation", 3, 0, 34},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := newHTTPWSPolicyTestContext("/v1/responses")
			base, cancel := context.WithCancel(c.Request.Context())
			defer cancel()
			ctx := openaivideo.WithFile(WithOpenAIOAuth429FallbackGroup(base, nil), testVideoAPIFileID, testVideoMP4Bytes())
			c.Request = c.Request.WithContext(ctx)
			upstream := &scriptedVideoUpstream{}
			upstream.handler = func(req *http.Request, body []byte, seq int) (*http.Response, error) {
				if req.Method == http.MethodDelete {
					require.NoError(t, req.Context().Err())
					require.Equal(t, "/prefix/v1/files/file-uploaded", req.URL.Path)
					return testVideoAPIHTTP(200, `{}`), nil
				}
				if seq == 0 {
					switch tc.name {
					case "upload redirect":
						return testVideoAPIHTTP(307, `{}`), nil
					case "unsafe file id":
						return testVideoAPIHTTP(200, `{"id":"file-x/../admin"}`), nil
					case "upload 429":
						return testVideoAPIHTTP(429, `{}`), nil
					case "upload disconnect":
						return nil, errors.New("ambiguous failure")
					case "cancel after upload":
						cancel()
					}
					return testVideoAPIHTTP(200, `{"id":"file-uploaded"}`), nil
				}
				switch tc.name {
				case "responses 429":
					return testVideoAPIHTTP(429, `{"error":{"message":"slow down"},"usage":{"input_tokens":14}}`), nil
				case "text only":
					return testVideoAPIHTTP(200, strings.Replace(testVideoAPIReply, "video_read_call", "reasoning", 1)), nil
				case "cancel during generation":
					cancel()
					return testVideoAPIHTTP(200, testVideoAPIReply), nil
				}
				return nil, errors.New("ambiguous failure")
			}
			svc := &OpenAIGatewayService{httpUpstream: upstream}
			res, err := svc.ForwardVideoReadAPIKey(ctx, c, testVideoAPIAccount(), testHostedVideoRequestJSON("alias", testVideoAPIFileID))
			require.Error(t, err)
			var failure *UpstreamFailoverError
			require.False(t, errors.As(err, &failure))
			reqs := upstream.snapshot()
			require.Len(t, reqs, tc.count)
			if tc.count > 1 {
				require.Equal(t, http.MethodDelete, reqs[tc.count-1].method)
			}
			if tc.status != 0 {
				require.Equal(t, tc.status, rec.Code)
			} else {
				require.ErrorIs(t, err, context.Canceled)
			}
			if tc.input == 0 {
				require.Nil(t, res)
			} else {
				require.NotNil(t, res)
				require.Equal(t, tc.input, res.Usage.InputTokens)
				require.Equal(t, tc.status == 0, res.ClientDisconnect)
			}
		})
	}
}

func TestQuyaVideoReadAPIKeyRejectsBeforeUpload(t *testing.T) {
	for _, name := range []string{"unrelated API request", "other group", "http", "absent origin", "user info", "file mismatch", "duplicate file id", "stream"} {
		t.Run(name, func(t *testing.T) {
			c, _ := newHTTPWSPolicyTestContext("/v1/responses")
			ctx := openaivideo.WithFile(c.Request.Context(), testVideoAPIFileID, testVideoMP4Bytes())
			if name != "unrelated API request" {
				ctx = WithOpenAIOAuth429FallbackGroup(ctx, nil)
			}
			account := testVideoAPIAccount()
			body := testHostedVideoRequestJSON("alias", testVideoAPIFileID)
			switch name {
			case "other group":
				account.GroupIDs = []int64{88}
			case "http":
				account.Credentials["base_url"] = "http://video.example.test"
			case "absent origin":
				delete(account.Credentials, "base_url")
			case "user info":
				account.Credentials["base_url"] = "https://guest@video.example.test"
			case "file mismatch":
				body = testHostedVideoRequestJSON("alias", "file-other")
			case "duplicate file id":
				body = bytes.Replace(body, []byte(`"file_id":`), []byte(`"file_id":"file-11223344556677889900aabb","file_id":`), 1)
			case "stream":
				body = bytes.Replace(body, []byte("{"), []byte(`{"stream":true,`), 1)
			}
			upstream := &scriptedVideoUpstream{handler: func(*http.Request, []byte, int) (*http.Response, error) {
				t.Fatal("ineligible request dispatched")
				return nil, nil
			}}
			svc := &OpenAIGatewayService{httpUpstream: upstream}
			result, err := svc.ForwardVideoReadAPIKey(ctx, c, account, body)
			require.Error(t, err)
			require.Nil(t, result)
			require.Empty(t, upstream.snapshot())
		})
	}
}
