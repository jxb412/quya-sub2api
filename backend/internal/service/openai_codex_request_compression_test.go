//go:build unit

package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

func newCodexCompressionAccount(accountType string, extra map[string]any) *Account {
	return &Account{ID: 41, Platform: PlatformOpenAI, Type: accountType, Extra: extra}
}

func codexCompressionEnabledAccount() *Account {
	return newCodexCompressionAccount(AccountTypeOAuth, map[string]any{"codex_request_compression": true})
}

func newCodexUpstreamTestRequest(t *testing.T, target string, body []byte) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, target, bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("content-type", "application/json")
	return req
}

func decodeZstd(t *testing.T, compressed []byte) []byte {
	t.Helper()
	decoder, err := zstd.NewReader(nil)
	require.NoError(t, err)
	defer decoder.Close()
	decoded, err := decoder.DecodeAll(compressed, nil)
	require.NoError(t, err)
	return decoded
}

func readRequestBody(t *testing.T, body io.Reader) []byte {
	t.Helper()
	data, err := io.ReadAll(body)
	require.NoError(t, err)
	return data
}

func codexCompressionTestBody() []byte {
	return []byte(`{"model":"gpt-5.4","input":[` +
		strings.Repeat(`{"type":"message","role":"user","content":[{"type":"input_text","text":"hello world"}]},`, 200) +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"done"}]}],"stream":true}`)
}

func zstdTestCounters(s *SettingService, id int64) ZstdCounters {
	s.zstdStats.mu.Lock()
	defer s.zstdStats.mu.Unlock()
	var got ZstdCounters
	for _, bucket := range s.zstdStats.minutes {
		got = got.plus(bucket[id])
	}
	return got
}

func TestAPIKeyRequestCompression(t *testing.T) {
	for _, tc := range []struct {
		path     string
		flag     any
		encoding string
		want     bool
	}{
		{"/v1/responses", true, "", true},
		{"/proxy/v1/chat/completions/", true, "", true},
		{"/v1/responses/compact", true, "", false},
		{"/v1/images/generations", true, "", false},
		{"/v1/responses", false, "", false},
		{"/v1/responses", "true", "", false},
		{"/v1/responses", true, "gzip", false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			body := codexCompressionTestBody()
			account := newCodexCompressionAccount(AccountTypeAPIKey, map[string]any{"openai_api_key_zstd": tc.flag})
			upstream := &codexCompressionCaptureUpstream{}
			settings := &SettingService{zstdStats: newZstdStatsCollector()}
			svc := &OpenAIGatewayService{httpUpstream: upstream, settingService: settings}
			req := newCodexUpstreamTestRequest(t, "https://provider.example"+tc.path, body)
			req.Header.Set("Content-Encoding", tc.encoding)
			resp, err := svc.doOpenAIUpstream(req, "", account)
			require.NoError(t, err)
			_ = resp.Body.Close()
			require.Equal(t, int64(len(upstream.body)), upstream.length)
			if tc.want {
				require.Equal(t, "zstd", upstream.header.Get("Content-Encoding"))
				require.Equal(t, body, decodeZstd(t, upstream.body))
				require.False(t, apiKeyZstdCandidate(req, account), "already compressed body must not be compressed again")
				require.EqualValues(t, 1, zstdTestCounters(settings, account.ID).Compressed)
				replay, err := req.GetBody()
				require.NoError(t, err)
				defer replay.Close()
				require.Equal(t, upstream.body, readRequestBody(t, replay))
			} else {
				require.Equal(t, tc.encoding, upstream.header.Get("Content-Encoding"))
				require.Equal(t, body, upstream.body)
				require.Zero(t, zstdTestCounters(settings, account.ID))
			}
		})
	}
}

func TestAPIKeyRequestCompressionPreservesOriginal(t *testing.T) {
	account := newCodexCompressionAccount(AccountTypeAPIKey, map[string]any{"openai_api_key_zstd": true})
	for _, tc := range []string{"small", "encoded", "signed", "oversize", "short", "long", "unknown size", "no replay", "plain retry"} {
		t.Run(tc, func(t *testing.T) {
			body := codexCompressionTestBody()
			if tc == "small" {
				body = []byte("{}")
			}
			req := newCodexUpstreamTestRequest(t, "https://example.org/v1/responses", body)
			want := ZstdCounters{Requests: 1, Other: 1}
			switch tc {
			case "encoded":
				req.Header["content-encoding"] = []string{"gzip"}
				want = ZstdCounters{}
			case "signed":
				req.Header["content-digest"] = []string{"digest"}
				want = ZstdCounters{}
			case "oversize":
				req.ContentLength = apiKeyZstdMaxBytes + 1
				want = ZstdCounters{Requests: 1, TooLarge: 1}
			case "short":
				req.ContentLength++
			case "long":
				req.ContentLength--
			case "unknown size":
				req.ContentLength = -1
			case "no replay":
				req.GetBody = nil
			case "plain retry":
				req = req.WithContext(WithUpstreamRequestCompressionDisabled(req.Context()))
				want = ZstdCounters{}
			}
			before := req.Header.Clone()
			settings := &SettingService{zstdStats: newZstdStatsCollector()}
			upstream := &codexCompressionCaptureUpstream{}
			svc := &OpenAIGatewayService{httpUpstream: upstream, settingService: settings}
			resp, err := svc.doOpenAIUpstream(req, "", account)
			require.NoError(t, err)
			_ = resp.Body.Close()
			require.Equal(t, before, upstream.header)
			require.Equal(t, body, upstream.body)
			require.Equal(t, want, zstdTestCounters(settings, account.ID))
		})
	}
}

func TestAPIKeyZstdStatisticsClassifyBodylessRequest(t *testing.T) {
	account := newCodexCompressionAccount(AccountTypeAPIKey, map[string]any{"openai_api_key_zstd": true})
	req := newCodexUpstreamTestRequest(t, "https://example.org/v1/responses", []byte("{}"))
	req.Body = nil
	// Stale metadata must never cause a missing request body to be replayed.
	settings := &SettingService{zstdStats: newZstdStatsCollector()}
	require.True(t, apiKeyZstdCandidate(req, account))
	plain, counters, err := compressAPIKeyRequest(req, settings)
	require.NoError(t, err)
	require.Nil(t, plain)
	require.Equal(t, ZstdCounters{Requests: 1, Other: 1}, counters)
}

func TestAPIKeyZstdLiveLimitSharedByHTTPProbesAndReplay(t *testing.T) {
	settings := &SettingService{zstdStats: newZstdStatsCollector()}
	settings.publishAPIKeyZstdConcurrency(1)
	upstream := &codexCompressionCaptureUpstream{}
	svc := &OpenAIGatewayService{httpUpstream: upstream, settingService: settings}
	probes := &AccountTestService{httpUpstream: upstream, settingService: settings}
	account := newCodexCompressionAccount(AccountTypeAPIKey, map[string]any{
		"openai_api_key_zstd": true, OpenAIWSHTTPReplayEnabledExtraKey: true,
	})
	other := newCodexCompressionAccount(AccountTypeAPIKey, account.Extra)
	other.ID = account.ID + 1
	body := codexCompressionTestBody()
	request := func() *http.Request {
		return newCodexUpstreamTestRequest(t, "https://provider.example/v1/responses", body)
	}
	probe := func(encoding string) {
		resp, err := probes.doOpenAIAccountTestUpstream(request(), "", other, false)
		require.NoError(t, err)
		_ = resp.Body.Close()
		require.Equal(t, encoding, upstream.header.Get("Content-Encoding"))
		if encoding == "" {
			require.Equal(t, body, upstream.body)
		}
	}

	// Nested sends while GetBody owns the only slot deterministically model
	// contention without timing the compressor or filling a test-only pool.
	req := request()
	getBody := req.GetBody
	req.GetBody = func() (io.ReadCloser, error) {
		probe("")
		settings.publishAPIKeyZstdConcurrency(2)
		original := request()
		defer original.Body.Close()
		replay := &openAIHTTPWSReplay{original: original, accountID: other.ID, clientCtx: t.Context()}
		resp, err := svc.replayOpenAIHTTPWS(request(), "", other, replay)
		require.NoError(t, err)
		_ = resp.Body.Close()
		require.Equal(t, "zstd", upstream.header.Get("Content-Encoding"))
		settings.publishAPIKeyZstdConcurrency(1)
		probe("")
		return getBody()
	}
	resp, err := svc.doOpenAIUpstream(req, "", account)
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, body, decodeZstd(t, upstream.body))
	probe("zstd")

	require.EqualValues(t, 1, zstdTestCounters(settings, account.ID).Compressed)
	got := zstdTestCounters(settings, other.ID)
	require.EqualValues(t, 4, got.Requests)
	require.EqualValues(t, 2, got.Compressed)
	require.EqualValues(t, 2, got.Busy)
}

func TestApplyCodexRequestCompressionCompressesCodexResponses(t *testing.T) {
	body := codexCompressionTestBody()
	req := newCodexUpstreamTestRequest(t, chatgptCodexURL, body)

	require.NoError(t, applyCodexRequestCompression(req, codexCompressionEnabledAccount()))

	require.Equal(t, "zstd", req.Header.Get("Content-Encoding"))
	require.Equal(t, "application/json", req.Header.Get("content-type"))
	wire := readRequestBody(t, req.Body)
	require.Less(t, len(wire), len(body)/4)
	require.Equal(t, int64(len(wire)), req.ContentLength)
	require.Equal(t, body, decodeZstd(t, wire))

	// Retries replay the compressed body, consistent with the header.
	replay, err := req.GetBody()
	require.NoError(t, err)
	require.Equal(t, wire, readRequestBody(t, replay))
}

func TestApplyCodexRequestCompressionSkipsWhenNotApplicable(t *testing.T) {
	body := codexCompressionTestBody()
	tests := []struct {
		name    string
		account *Account
		target  string
		prepare func(req *http.Request)
	}{
		{name: "nil account", account: nil, target: chatgptCodexURL},
		{name: "switch missing", account: newCodexCompressionAccount(AccountTypeOAuth, nil), target: chatgptCodexURL},
		{
			name:    "switch off",
			account: newCodexCompressionAccount(AccountTypeOAuth, map[string]any{"codex_request_compression": false}),
			target:  chatgptCodexURL,
		},
		{
			name:    "non-boolean switch",
			account: newCodexCompressionAccount(AccountTypeOAuth, map[string]any{"codex_request_compression": "true"}),
			target:  chatgptCodexURL,
		},
		{
			name:    "API key account",
			account: newCodexCompressionAccount(AccountTypeAPIKey, map[string]any{"codex_request_compression": true}),
			target:  chatgptCodexURL,
		},
		{name: "compact sub-path", account: codexCompressionEnabledAccount(), target: chatgptCodexURL + "/compact"},
		{name: "platform API", account: codexCompressionEnabledAccount(), target: openaiPlatformAPIURL},
		{name: "custom base URL", account: codexCompressionEnabledAccount(), target: "https://relay.example.com/backend-api/codex/responses"},
		{
			name:    "already encoded",
			account: codexCompressionEnabledAccount(),
			target:  chatgptCodexURL,
			prepare: func(req *http.Request) { req.Header.Set("Content-Encoding", "gzip") },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := newCodexUpstreamTestRequest(t, tt.target, body)
			wantEncoding := ""
			if tt.prepare != nil {
				tt.prepare(req)
				wantEncoding = req.Header.Get("Content-Encoding")
			}

			require.NoError(t, applyCodexRequestCompression(req, tt.account))

			require.Equal(t, wantEncoding, req.Header.Get("Content-Encoding"))
			require.Equal(t, int64(len(body)), req.ContentLength)
			require.Equal(t, body, readRequestBody(t, req.Body))
		})
	}
}

func TestApplyCodexRequestCompressionSkipsEmptyBody(t *testing.T) {
	req := newCodexUpstreamTestRequest(t, chatgptCodexURL, nil)
	require.NoError(t, applyCodexRequestCompression(req, codexCompressionEnabledAccount()))
	require.Empty(t, req.Header.Get("Content-Encoding"))
}

func TestApplyCodexRequestCompressionSupportsSetupTokenAccounts(t *testing.T) {
	account := newCodexCompressionAccount(AccountTypeSetupToken, map[string]any{"codex_request_compression": true})
	require.True(t, account.IsCodexRequestCompressionEnabled())

	req := newCodexUpstreamTestRequest(t, chatgptCodexURL, codexCompressionTestBody())
	require.NoError(t, applyCodexRequestCompression(req, account))
	require.Equal(t, "zstd", req.Header.Get("Content-Encoding"))
}

// codexCompressionCaptureUpstream records the last request it receives.
type codexCompressionCaptureUpstream struct {
	header http.Header
	body   []byte
	length int64
}

func (u *codexCompressionCaptureUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.header = req.Header.Clone()
	u.length = req.ContentLength
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	u.body = body
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
}

func (u *codexCompressionCaptureUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, accountConcurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, accountConcurrency)
}

func TestDoOpenAIUpstreamSendsCompressedCodexPassthroughBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	account := codexCompressionEnabledAccount()
	account.Credentials = map[string]any{"chatgpt_account_id": "account-compression"}
	body := codexCompressionTestBody()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))

	upstream := &codexCompressionCaptureUpstream{}
	svc := &OpenAIGatewayService{httpUpstream: upstream}

	req, err := svc.buildUpstreamRequestOpenAIPassthrough(context.Background(), c, account, body, "oauth-token")
	require.NoError(t, err)
	// The builder leaves the body untouched; compression happens on send.
	require.Empty(t, req.Header.Get("Content-Encoding"))

	resp, err := svc.doOpenAIUpstream(req, "", account)
	require.NoError(t, err)
	_ = resp.Body.Close()

	require.Equal(t, "zstd", upstream.header.Get("Content-Encoding"))
	require.Equal(t, int64(len(upstream.body)), upstream.length)
	require.Equal(t, body, decodeZstd(t, upstream.body))
}

func TestDoOpenAIUpstreamKeepsCodexBodyWhenAccountSwitchOff(t *testing.T) {
	account := newCodexCompressionAccount(AccountTypeOAuth, nil)
	body := codexCompressionTestBody()
	upstream := &codexCompressionCaptureUpstream{}
	svc := &OpenAIGatewayService{httpUpstream: upstream}

	resp, err := svc.doOpenAIUpstream(newCodexUpstreamTestRequest(t, chatgptCodexURL, body), "", account)
	require.NoError(t, err)
	_ = resp.Body.Close()

	require.Empty(t, upstream.header.Get("Content-Encoding"))
	require.Equal(t, body, upstream.body)
}
