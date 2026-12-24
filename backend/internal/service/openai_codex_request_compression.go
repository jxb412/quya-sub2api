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
	"sync/atomic"
	"time"

	"github.com/klauspost/compress/zstd"
)

// codexRequestContentEncoding is the encoding the official Codex client uses
// for Responses request bodies sent to the ChatGPT Codex backend.
const codexRequestContentEncoding = "zstd"

// Match the upstream gzip size limit. Under load, send the original JSON
// without queueing requests or allocating a full body per waiting goroutine.
const apiKeyZstdMaxBytes = 64 << 20

// Keep the same in-flight count when the per-process limit changes. Reducing
// the limit lets existing work finish without admitting a fresh pool of jobs.
var apiKeyZstdInFlight atomic.Int32

func tryAcquireAPIKeyZstd(limit int) bool {
	for {
		n := apiKeyZstdInFlight.Load()
		if int(n) >= limit {
			return false
		}
		if apiKeyZstdInFlight.CompareAndSwap(n, n+1) {
			return true
		}
	}
}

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
func apiKeyZstdCandidate(req *http.Request, account *Account) bool {
	if account == nil || !account.IsOpenAIApiKey() || account.Extra["openai_api_key_zstd"] != true ||
		req == nil || req.URL == nil || req.Method != http.MethodPost ||
		UpstreamRequestCompressionDisabled(req.Context()) {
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

// A non-nil return request carries the original metadata for a possible plain
// retry. Concurrency covers local compression, never upstream I/O. Byte
// counters describe payloads prepared for the compressed first send.
func compressAPIKeyRequest(req *http.Request, settings *SettingService) (*http.Request, ZstdCounters, error) {
	if req.Body == nil || req.Body == http.NoBody {
		return nil, ZstdCounters{Requests: 1, Other: 1}, nil
	}
	if req.ContentLength > apiKeyZstdMaxBytes {
		return nil, ZstdCounters{Requests: 1, TooLarge: 1}, nil
	}
	if req.ContentLength <= 0 || req.GetBody == nil {
		return nil, ZstdCounters{Requests: 1, Other: 1}, nil
	}
	if !tryAcquireAPIKeyZstd(settings.APIKeyZstdConcurrency(req.Context())) {
		return nil, ZstdCounters{Requests: 1, Busy: 1}, nil
	}
	defer apiKeyZstdInFlight.Add(-1)

	// Clone only metadata. GetBody recreates the original JSON even after
	// the first transport closes its request.
	plain := req.Clone(WithUpstreamRequestCompressionDisabled(req.Context()))
	start := time.Now()
	if err := encodeZstdRequestBody(req, true); err != nil {
		return nil, ZstdCounters{Requests: 1, Other: 1}, err
	}
	if req.Header.Get("Content-Encoding") != codexRequestContentEncoding {
		return nil, ZstdCounters{Requests: 1, Other: 1}, nil
	}
	return plain, ZstdCounters{
		Requests: 1, Compressed: 1,
		OriginalBytes: plain.ContentLength, CompressedBytes: req.ContentLength,
		DurationNS: time.Since(start).Nanoseconds(),
	}, nil
}

// OAuth and SetupToken have their own opt-in, independent of the API Key limit.
func applyCodexRequestCompression(req *http.Request, account *Account) error {
	if !account.IsCodexRequestCompressionEnabled() || !isCodexResponsesUpstreamRequest(req) {
		return nil
	}
	if req.GetBody == nil || strings.TrimSpace(req.Header.Get("Content-Encoding")) != "" {
		return nil
	}

	return encodeZstdRequestBody(req, false)
}

func encodeZstdRequestBody(req *http.Request, apiKey bool) error {
	bodyReader, err := req.GetBody()
	if err != nil {
		return fmt.Errorf("read codex request body for compression: %w", err)
	}
	var body []byte
	if !apiKey {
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
	if apiKey && len(compressed) >= len(body) {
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
