package service

import (
	"bytes"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/klauspost/compress/zstd"
)

// codexRequestContentEncoding is the encoding the official Codex client uses
// for Responses request bodies sent to the ChatGPT Codex backend.
const codexRequestContentEncoding = "zstd"

// Match the upstream gzip limits. Under load, send the original JSON without
// queueing requests or allocating a full body per waiting goroutine.
const apiKeyZstdMaxBytes = 64 << 20

var apiKeyZstdSlots = make(chan struct{}, 4)

// codexRequestZstdEncoder is shared by all requests. EncodeAll is safe for
// concurrent use; SpeedDefault corresponds to zstd level 3, the level used by
// the official Codex client.
var codexRequestZstdEncoder = sync.OnceValues(func() (*zstd.Encoder, error) {
	return zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault))
})

// codexResponsesEndpoint is the parsed form of chatgptCodexURL.
var codexResponsesEndpoint = sync.OnceValue(func() *url.URL {
	parsed, err := url.Parse(chatgptCodexURL)
	if err != nil {
		panic(fmt.Sprintf("invalid chatgptCodexURL %q: %v", chatgptCodexURL, err))
	}
	return parsed
})

// isCodexResponsesUpstreamRequest reports whether req targets the ChatGPT Codex
// Responses endpoint itself. Sub-paths such as /compact are left unchanged.
func isCodexResponsesUpstreamRequest(req *http.Request) bool {
	if req == nil || req.URL == nil || req.Method != http.MethodPost {
		return false
	}
	endpoint := codexResponsesEndpoint()
	return strings.EqualFold(req.URL.Scheme, endpoint.Scheme) &&
		strings.EqualFold(req.URL.Host, endpoint.Host) &&
		strings.TrimSuffix(req.URL.Path, "/") == endpoint.Path
}

// API keys have a separate opt-in. Match the final HTTP path, including
// custom base prefixes, without changing WS frames or multipart uploads.
func apiKeyRequestCompression(req *http.Request, account *Account) bool {
	if account == nil || !account.IsOpenAIApiKey() || account.Extra["openai_api_key_zstd"] != true ||
		req == nil || req.URL == nil || req.Method != http.MethodPost {
		return false
	}
	if req.Body == nil || req.ContentLength <= 0 || req.ContentLength > apiKeyZstdMaxBytes {
		return false
	}
	path := strings.TrimSuffix(req.URL.Path, "/")
	return (strings.HasSuffix(path, "/responses") || strings.HasSuffix(path, "/chat/completions")) &&
		apiKeyZstdHeadersAllowed(req.Header)
}

// Overrides can preserve non-canonical casing. Never change signed or encoded bytes.
func apiKeyZstdHeadersAllowed(headers http.Header) bool {
	isJSON := false
	for key, values := range headers {
		switch strings.ToLower(key) {
		case "content-type":
			if isJSON || len(values) != 1 {
				return false
			}
			t, _, err := mime.ParseMediaType(values[0])
			if err != nil || t != "application/json" {
				return false
			}
			isJSON = true
		case "content-encoding":
			for _, value := range values {
				if strings.TrimSpace(value) != "" {
					return false
				}
			}
		case "content-md5", "digest", "content-digest", "signature", "signature-input", "x-amz-content-sha256":
			return false
		case "authorization":
			for _, value := range values {
				if strings.HasPrefix(value, "AWS4-") {
					return false
				}
			}
		}
	}
	return isJSON
}

// Run after all body transformations, including when WS falls back to HTTP.
func applyCodexRequestCompression(req *http.Request, account *Account) error {
	codexEnabled := account.IsCodexRequestCompressionEnabled() && isCodexResponsesUpstreamRequest(req)
	if !codexEnabled && !apiKeyRequestCompression(req, account) {
		return nil
	}
	if req.GetBody == nil || strings.TrimSpace(req.Header.Get("Content-Encoding")) != "" {
		return nil
	}

	if !codexEnabled {
		select {
		case apiKeyZstdSlots <- struct{}{}:
			defer func() { <-apiKeyZstdSlots }()
		default:
			return nil
		}
	}

	bodyReader, err := req.GetBody()
	if err != nil {
		return fmt.Errorf("read codex request body for compression: %w", err)
	}
	var body []byte
	if codexEnabled {
		body, err = io.ReadAll(bodyReader)
	} else {
		// Read one extra byte to detect stale lengths without growing the buffer.
		buf := make([]byte, req.ContentLength+1)
		n, readErr := io.ReadFull(bodyReader, buf)
		if int64(n) != req.ContentLength || readErr != io.ErrUnexpectedEOF {
			_ = bodyReader.Close()
			return nil
		}
		body = buf[:n]
	}
	_ = bodyReader.Close()
	if err != nil {
		return fmt.Errorf("read codex request body for compression: %w", err)
	}
	if len(body) == 0 {
		return nil
	}

	encoder, err := codexRequestZstdEncoder()
	if err != nil {
		return fmt.Errorf("create zstd encoder: %w", err)
	}
	compressed := encoder.EncodeAll(body, make([]byte, 0, len(body)/4))
	if account.IsOpenAIApiKey() && len(compressed) >= len(body) {
		return nil
	}

	if req.Body != nil {
		_ = req.Body.Close()
	}
	req.Body = io.NopCloser(bytes.NewReader(compressed))
	req.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(compressed)), nil
	}
	req.ContentLength = int64(len(compressed))
	deleteOpenAIHeaderEqualFold(req.Header, "Content-Length")
	deleteOpenAIHeaderEqualFold(req.Header, "Content-Encoding")
	req.Header.Set("Content-Encoding", codexRequestContentEncoding)
	return nil
}
