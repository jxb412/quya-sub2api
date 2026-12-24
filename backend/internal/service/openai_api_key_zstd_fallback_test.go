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
			settings := &SettingService{zstdStats: newZstdStatsCollector()}
			var encodings []string
			var compressedBytes int64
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
					compressedBytes += int64(len(data))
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
				resp, err := doOpenAIAPIKeyHTTP(req, account, settings, send)
				require.NoError(t, err)
				require.Equal(t, want, resp.StatusCode)
				_ = resp.Body.Close()
			}
			require.Equal(t, []string{"zstd", "", "zstd"}, encodings)
			got := zstdTestCounters(settings, account.ID)
			require.GreaterOrEqual(t, got.DurationNS, int64(0)) // Some Windows timers have coarse resolution.
			require.Equal(t, ZstdCounters{
				Requests: 2, Compressed: 2, Fallbacks: 1,
				OriginalBytes: int64(2 * len(payload)), CompressedBytes: compressedBytes,
				DurationNS: got.DurationNS,
			}, got)
		})
	}
}

func TestAPIKeyZstdReadFailureCountedOnce(t *testing.T) {
	account := newCodexCompressionAccount(AccountTypeAPIKey, map[string]any{"openai_api_key_zstd": true})
	settings := &SettingService{zstdStats: newZstdStatsCollector()}
	req := newCodexUpstreamTestRequest(t, "https://example.org/v1/responses", codexCompressionTestBody())
	req.GetBody = func() (io.ReadCloser, error) { return nil, io.ErrUnexpectedEOF }
	_, err := doOpenAIAPIKeyHTTP(req, account, settings, func(*http.Request) (*http.Response, error) {
		t.Fatal("failed body read must not send or replay")
		return nil, nil
	})
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	require.Equal(t, ZstdCounters{Requests: 1, Other: 1}, zstdTestCounters(settings, account.ID))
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
			settings := &SettingService{zstdStats: newZstdStatsCollector()}
			resp, err := doOpenAIAPIKeyHTTP(req.WithContext(ctx), account, settings, func(r *http.Request) (*http.Response, error) {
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
			require.Zero(t, zstdTestCounters(settings, account.ID).Fallbacks)
			if tc == "transport" {
				require.ErrorIs(t, err, io.ErrUnexpectedEOF)
				return
			}
			require.NoError(t, err)
			_ = resp.Body.Close()
		})
	}
}
