//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAPIKeyZstdFallbackPerRequest(t *testing.T) {
	account := newCodexCompressionAccount(AccountTypeAPIKey, map[string]any{"openai_api_key_zstd": true})
	for _, path := range []string{"/v1/responses", "/v1/chat/completions"} {
		t.Run(path, func(t *testing.T) {
			payload := codexCompressionTestBody()
			var encodings []string
			send := func(r *http.Request) (*http.Response, error) {
				require.Equal(t, "client-tag", r.Header.Get("X-Test"))
				require.Equal(t, "https://example.org"+path, r.URL.String())
				enc := r.Header.Get("Content-Encoding")
				encodings = append(encodings, enc)
				data := readRequestBody(t, r.Body)
				_ = r.Body.Close()
				require.Equal(t, int64(len(data)), r.ContentLength)
				replay, err := r.GetBody()
				require.NoError(t, err)
				require.Equal(t, data, readRequestBody(t, replay))
				_ = replay.Close()
				if enc != "" {
					data = decodeZstd(t, data)
				}
				require.Equal(t, payload, data)
				require.Equal(t, enc == "", UpstreamRequestCompressionDisabled(r.Context()))
				if len(encodings) <= 2 {
					return &http.Response{Request: r, StatusCode: 415, Body: io.NopCloser(strings.NewReader("Unsupported Media Type"))}, nil
				}
				return &http.Response{Request: r, StatusCode: 200, Body: http.NoBody}, nil
			}
			for _, want := range []int{415, 200} {
				req := newCodexUpstreamTestRequest(t, "https://example.org"+path, payload)
				req.Header.Set("X-Test", "client-tag")
				resp, err := doOpenAIAPIKeyHTTP(req, account, send)
				require.NoError(t, err)
				require.Equal(t, want, resp.StatusCode)
				_ = resp.Body.Close()
			}
			require.Equal(t, []string{"zstd", "", "zstd"}, encodings)
		})
	}
}

func TestAPIKeyZstdFallbackSkipsUnsafeRetry(t *testing.T) {
	for _, tc := range []string{"disabled", "cancelled", "preencoded", "redirect", "transport", "unchanged"} {
		t.Run(tc, func(t *testing.T) {
			account := newCodexCompressionAccount(AccountTypeAPIKey, map[string]any{"openai_api_key_zstd": tc != "disabled"})
			req := newCodexUpstreamTestRequest(t, "https://example.org/v1/responses", codexCompressionTestBody())
			ctx, cancel := context.WithCancel(req.Context())
			defer cancel()
			if tc == "preencoded" {
				req.Header.Set("Content-Encoding", "zstd")
			}
			if tc == "unchanged" {
				req = newCodexUpstreamTestRequest(t, req.URL.String(), []byte("{}"))
			}
			calls := 0
			resp, err := doOpenAIAPIKeyHTTP(req.WithContext(ctx), account, func(r *http.Request) (*http.Response, error) {
				calls++
				switch tc {
				case "cancelled":
					cancel()
				case "transport":
					return nil, io.ErrUnexpectedEOF
				case "redirect":
					r = r.Clone(r.Context())
					r.URL.Host = "other.example.org"
				}
				return &http.Response{StatusCode: 415, Body: http.NoBody, Request: r}, nil
			})
			require.Equal(t, 1, calls)
			if tc == "transport" {
				require.ErrorIs(t, err, io.ErrUnexpectedEOF)
				return
			}
			require.NoError(t, err)
			_ = resp.Body.Close()
		})
	}
}
