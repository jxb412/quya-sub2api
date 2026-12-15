package service

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tiktoken-go/tokenizer"
)

// An input rejection belongs to this request. It must never cause account
// cooldown, same-account retry, truncation or failover to a different key.
var ErrOpenAILocalInputLimit = errors.New("openai local input token limit exceeded")

type OpenAIInputLimitError struct {
	Limit int
}

func (e *OpenAIInputLimitError) Error() string {
	return fmt.Sprintf("Estimated input exceeds the configured limit of %d tokens. Shorten the conversation or reduce the tool definitions and try again.", e.Limit)
}

func (*OpenAIInputLimitError) Unwrap() error { return ErrOpenAILocalInputLimit }

type openAIInputEstimate struct {
	hash   [sha256.Size]byte
	tokens int
}

func checkOpenAIInputLimit(c *gin.Context, account *Account, body []byte) *OpenAIInputLimitError {
	limit := account.OpenAIMaxInputTokens()
	// Encoded text takes at most one token per input byte. The JSON syntax
	// also covers the small per-item overhead. Skip tokenization entirely for
	// requests that cannot exceed this account's cap.
	if limit == 0 || len(body) <= limit {
		return nil
	}
	const key = "quya.openai.input_estimate"
	var hash [sha256.Size]byte
	if c != nil {
		hash = sha256.Sum256(body)
		if value, ok := c.Get(key); ok {
			if prev, ok := value.(openAIInputEstimate); ok && prev.hash == hash {
				if prev.tokens > limit {
					return &OpenAIInputLimitError{Limit: limit}
				}
				return nil
			}
		}
	}
	n := estimateOpenAIVisibleInput(body, limit)
	if n > limit {
		return &OpenAIInputLimitError{Limit: limit}
	}
	// Only a full count can be reused when another attempt has a different cap.
	if c != nil {
		c.Set(key, openAIInputEstimate{hash: hash, tokens: n})
	}
	return nil
}

// Count visible input, not the wire size. Decoded text, tool arguments,
// definitions and results count. Media bytes, opaque state and output budgets
// do not. History referenced only by previous_response_id is not observable.
func estimateOpenAIVisibleInput(body []byte, limit int) int {
	root := gjson.ParseBytes(body)
	codec, err := openAIInputTokensCodecForModel(root.Get("model").String())
	if err != nil {
		return limit + 1
	}
	counter := openAIVisibleInputCounter{codec: codec, limit: limit}
	root.ForEach(func(k, v gjson.Result) bool {
		switch k.Str {
		case "instructions", "system", "input", "messages":
			counter.content(v, 0)
		case "tools", "functions", "tool_choice", "function_call", "response_format", "prompt":
			counter.structured(v)
		case "text":
			if format := v.Get("format"); format.Exists() {
				counter.structured(format)
			}
		}
		return counter.tokens <= limit
	})
	return counter.tokens
}

type openAIVisibleInputCounter struct {
	codec         tokenizer.Codec
	limit, tokens int
}

func (c *openAIVisibleInputCounter) add(text string) {
	// Bound BPE merge cost on unbroken strings, including pasted encoded data.
	const chunkSize = 2048
	for len(text) > 0 && c.tokens <= c.limit {
		n := min(chunkSize, len(text))
		for n < len(text) && !utf8.RuneStart(text[n]) && n > 0 {
			n--
		}
		if n == 0 {
			c.tokens = c.limit + 1
			return
		}
		count, err := c.codec.Count(text[:n])
		if err != nil {
			c.tokens = c.limit + 1
			return
		}
		c.tokens += count
		text = text[n:]
	}
}

func (c *openAIVisibleInputCounter) structured(v gjson.Result) {
	if v.Type == gjson.String {
		c.add(v.Str)
		return
	}
	if v.Type == gjson.JSON {
		if compact, err := compactOpenAIInputTokensJSON([]byte(v.Raw)); err == nil {
			c.add(compact)
			return
		}
	}
	c.add(v.Raw)
}

func (c *openAIVisibleInputCounter) content(v gjson.Result, depth int) {
	// Normal message and tool-result trees are shallow. Bound repeated scans
	// of unusual nested JSON and account for the remaining structure once.
	if depth >= 32 {
		c.structured(v)
		return
	}
	if v.Type == gjson.String {
		c.add(v.Str)
		return
	}
	if v.IsArray() {
		v.ForEach(func(_, item gjson.Result) bool {
			c.content(item, depth+1)
			return c.tokens <= c.limit
		})
		return
	}
	if !v.IsObject() {
		return
	}
	if v.Get("role").Exists() {
		c.tokens += openAIResponsesInputItemTokenOverhead
	} else {
		c.tokens += openAIResponsesContentPartOverhead
	}
	v.ForEach(func(key, field gjson.Result) bool {
		switch key.Str {
		case "content", "summary", "output", "result":
			c.content(field, depth+1)
		case "input", "arguments", "function", "function_call", "tool_calls", "tool_call_id", "call_id", "name", "role", "text", "thinking", "reasoning_content", "refusal", "instructions", "tool_use_id", "custom_tool_calls":
			c.structured(field)
		}
		return c.tokens <= c.limit
	})
}

func rejectOpenAIInputLimit(c *gin.Context, err *OpenAIInputLimitError, protocol string, body []byte) {
	if c == nil || c.Writer == nil {
		return
	}
	MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalPolicyDenied)
	message := err.Error()
	payload := gin.H{"error": gin.H{"type": "invalid_request_error", "code": "context_length_exceeded", "message": message}}
	if protocol == APIProtocolAnthropic {
		payload["type"] = "error"
	}
	StopOpenAICompactSSEKeepaliveCommitted(c)
	MarkResponseCommitted(c)
	if !c.Writer.Written() {
		c.JSON(http.StatusBadRequest, payload)
		return
	}
	data, _ := json.Marshal(payload)
	switch protocol {
	case APIProtocolAnthropic:
		_, _ = fmt.Fprintf(c.Writer, "event: error\ndata: %s\n\n", data)
	case APIProtocolResponses:
		frame := buildOpenAIResponseFailedSSE("", gjson.GetBytes(body, "model").String(), 0, data, message)
		_, _ = fmt.Fprint(c.Writer, frame)
	default:
		_, _ = fmt.Fprintf(c.Writer, "data: %s\n\n", data)
	}
	c.Writer.Flush()
}
