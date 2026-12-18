//go:build unit

package service

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
)

type openAIZstdTrackedBody struct {
	io.Reader
	closed bool
}

func (b *openAIZstdTrackedBody) Close() error {
	b.closed = true
	return nil
}

func TestOpenAIZstdRejection(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{"empty", 415, "", true},
		{"standard", 415, "Unsupported Media Type", true},
		{"media", 415, `{"error":{"message":"Unsupported Media Type"}}`, true},
		{"business", 415, `{"error":{"message":"Unsupported image type"}}`, false},
		{"specific detail", 415, `{"title":"Unsupported Media Type","detail":"Unsupported image type"}`, false},
		{"code", 400, `{"error":{"code":"unsupported_content_encoding"}}`, true},
		{"encoding", 400, `{"error":{"message":"Unsupported Content-Encoding: zstd"}}`, true},
		{"zh", 400, `{"message":"不支持的 Content-Encoding: zstd"}`, true},
		{"decompress", 400, "Zstd decompression failed: invalid header", true},
		{"generic", 400, "Failed to read request body", false},
		{"input", 400, `{"error":{"message":"Unsupported Content-Encoding","param":"input"}}`, false},
		{"echo", 400, `{"input":"unsupported_content_encoding"}`, false},
		{"quoted", 400, "Invalid prompt: unsupported content encoding", false},
		{"usage", 415, `{"error":{"usage":{"input_tokens":2},"message":"Unsupported Media Type"}}`, false},
		{"output", 400, `{"error":"unsupported_content_encoding","response":{"output":[{}]}}`, false},
		{"choices", 400, `{"error":"unsupported_content_encoding","choices":[{"delta":{"content":"yes"}}]}`, false},
		{"truncated", 415, `{"error":"unsupported_content_encoding"`, false},
		{"sse", 415, "data: {}", false},
		{"limit", 415, "Unsupported Media Type" + strings.Repeat(" ", openAIZstdRejectionLimit), false},
		{"rate", 429, "Unsupported Content-Encoding", false},
		{"server", 500, "Unsupported Content-Encoding", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := &openAIZstdTrackedBody{Reader: strings.NewReader(tc.body)}
			resp := &http.Response{StatusCode: tc.status, Body: original, ContentLength: -1}
			require.Equal(t, tc.want, isOpenAIZstdRejection(resp))
			require.False(t, original.closed)
			got, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.Equal(t, tc.body, string(got))
			require.NoError(t, resp.Body.Close())
			require.True(t, original.closed)
		})
	}
}

func TestOpenAIZstdRejectionIncompleteAndStreaming(t *testing.T) {
	const body = "Unsupported Content-Encoding"
	resp := &http.Response{StatusCode: 400, Body: io.NopCloser(io.MultiReader(strings.NewReader(body), iotest.ErrReader(io.ErrUnexpectedEOF)))}
	require.False(t, isOpenAIZstdRejection(resp))
	got, err := io.ReadAll(resp.Body)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	require.Equal(t, body, string(got))
	require.NoError(t, resp.Body.Close())

	source := strings.NewReader(body)
	resp = &http.Response{StatusCode: 415, Header: http.Header{"Content-Type": {"text/event-stream; charset=utf-8"}}, Body: io.NopCloser(source)}
	require.False(t, isOpenAIZstdRejection(resp))
	require.Equal(t, len(body), source.Len())
	require.NoError(t, resp.Body.Close())
}
