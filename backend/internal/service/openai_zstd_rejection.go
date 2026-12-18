package service

import (
	"bytes"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

const openAIZstdRejectionLimit = 16 << 10

// The caller must have applied Zstd to an otherwise valid JSON request.
// Inspect only a complete, small HTTP error. Leave the body (including any
// read error) available to the normal error handler and Close to the caller.
func isOpenAIZstdRejection(resp *http.Response) bool {
	if resp == nil || (resp.StatusCode != http.StatusUnsupportedMediaType && resp.StatusCode != http.StatusBadRequest) ||
		resp.ContentLength > openAIZstdRejectionLimit || resp.Header.Get("Content-Encoding") != "" {
		return false
	}
	media := resp.Header.Get("Content-Type")
	if media != "" {
		var err error
		media, _, err = mime.ParseMediaType(media)
		if err != nil {
			return false
		}
	}
	jsonType := media == "application/json" || strings.HasSuffix(media, "+json")
	if media != "" && !jsonType && media != "text/plain" && media != "text/html" {
		return false
	}
	unsupported := resp.StatusCode == http.StatusUnsupportedMediaType
	if resp.Body == nil {
		return unsupported && resp.ContentLength <= 0
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, openAIZstdRejectionLimit+1))
	resp.Body = &openAIZstdProbeBody{ReadCloser: resp.Body, prefix: bytes.NewReader(raw), readErr: err}
	if err != nil || len(raw) > openAIZstdRejectionLimit || (resp.ContentLength > 0 && int64(len(raw)) != resp.ContentLength) {
		return false
	}
	body := bytes.TrimSpace(raw)
	if len(body) == 0 {
		return unsupported
	}
	if !utf8.Valid(body) {
		return false
	}
	if !jsonType && body[0] != '{' && body[0] != '[' {
		// Do not interpret an unlabelled SSE or NDJSON stream as an error.
		if bytes.ContainsAny(body, "\r\n") || bytes.HasPrefix(body, []byte("data:")) ||
			bytes.HasPrefix(body, []byte("event:")) || body[0] == ':' {
			return false
		}
		return openAIZstdErrorText(string(body), unsupported)
	}
	if body[0] != '{' || !gjson.ValidBytes(body) {
		return false
	}
	doc := gjson.ParseBytes(body)
	if openAIZstdHasGenerationData(doc, 0) {
		return false
	}
	// Never match the raw JSON or echoed inputs. A field validation error is
	// not evidence that the HTTP request encoding was rejected.
	for _, path := range []string{"error.param", "param", "detail.param"} {
		if param := doc.Get(path).String(); param != "" && !strings.EqualFold(param, "content-encoding") {
			return false
		}
	}
	// A generic 415 title must not override a specific error such as a
	// rejection of the user's image or audio format.
	genericMedia, otherDetail := false, false
	for _, path := range []string{"error.message", "message", "error", "detail", "detail.message", "error.code", "error.type", "code", "type", "detail.code", "title"} {
		v := doc.Get(path)
		if v.Type != gjson.String || strings.TrimSpace(v.Str) == "" {
			continue
		}
		if openAIZstdErrorText(v.Str, false) {
			return true
		}
		if unsupported && openAIZstdErrorText(v.Str, true) {
			genericMedia = true
		} else if path == "error.message" || path == "message" || path == "detail" || path == "detail.message" {
			otherDetail = true
		}
	}
	return genericMedia && !otherDetail
}

// A provider may wrap partial results inside its error. Err on the side
// of preserving that response, even if a usage object contains only zeroes.
func openAIZstdHasGenerationData(doc gjson.Result, depth int) bool {
	if depth > 16 {
		return true
	}
	if !doc.IsObject() && !doc.IsArray() {
		return false
	}
	found := false
	doc.ForEach(func(k, v gjson.Result) bool {
		switch k.Str {
		case "usage", "input_tokens", "prompt_tokens", "output", "output_text", "choices", "tool_calls", "content", "delta", "output_tokens", "completion_tokens", "total_tokens":
			found = v.Type != gjson.Null
		default:
			found = openAIZstdHasGenerationData(v, depth+1)
		}
		return !found
	})
	return found
}

type openAIZstdProbeBody struct {
	io.ReadCloser
	prefix  *bytes.Reader
	readErr error
}

func (r *openAIZstdProbeBody) Read(p []byte) (int, error) {
	if r.prefix.Len() > 0 {
		return r.prefix.Read(p)
	}
	if r.readErr != nil {
		err := r.readErr
		r.readErr = nil
		return 0, err
	}
	return r.ReadCloser.Read(p)
}

// Anchor the error to the encoding itself. Mentions in prompt, model or
// tool validation errors must not cause another generation.
var openAIZstdRejectionText = regexp.MustCompile(
	"^(?:(?:unsupported|invalid|unknown) (?:request )?content encoding(?: zstd)?|" +
		"(?:(?:request )?content encoding )?zstd(?: compression| encoding)?(?: is)? (?:not supported|unsupported)|" +
		"(?:request )?content encoding(?: is)? (?:not supported|unsupported)|" +
		"unsupported (?:compression |encoding )?zstd(?: compression| encoding)?|" +
		"(?:failed|unable) to (?:decode|decompress) (?:the )?(?:zstd(?: request)?(?: body)?|request body (?:using|with|as) zstd|content encoding(?: zstd)?)|" +
		"failed to decompress (?:the )?request body|(?:zstd |content encoding )(?:decode|decoding|decompression|decompress) (?:failed|error)|" +
		"(?:不支持|无法识别)(?:的)? ?(?:请求体|请求)?(?:内容编码|压缩格式|压缩算法|压缩方式|content encoding) ?(?:zstd)?|" +
		"(?:不支持|无法识别) ?zstd(?: ?压缩| ?编码)?|" +
		"(?:请求体|请求)?(?:内容编码|content encoding|zstd) ?(?:zstd)? ?(?:压缩|编码)?(?:不支持|解压失败|解码失败)|" +
		"(?:请求体|zstd) ?(?:解压缩|解压)失败)$",
)

var openAIZstdNormalizer = strings.NewReplacer("-", " ", "_", " ", ":", " ", "：", " ", "\"", "", "'", "")

func openAIZstdErrorText(value string, unsupported bool) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	if before, _, ok := strings.Cut(value, ":"); ok && strings.Contains(before, "zstd") {
		value = before
	}
	normalized := openAIZstdNormalizer.Replace(value)
	normalized = strings.Join(strings.Fields(strings.TrimRight(normalized, ".。")), " ")
	if unsupported && (normalized == "unsupported media type" || normalized == "415 unsupported media type") {
		return true
	}
	return openAIZstdRejectionText.MatchString(normalized)
}
