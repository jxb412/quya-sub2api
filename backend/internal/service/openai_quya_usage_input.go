package service

import (
	"bytes"
	"strings"

	"github.com/tidwall/gjson"
)

// gptUsageTextRequest is only for a local token estimate. A structured tool
// result is flattened to a JSON string by ResponsesInputItem.UnmarshalJSON;
// counting that string verbatim would price an entire file as prompt text.
// Edit only the estimator's copy. Text, instructions and tool schemas are
// never scanned for substrings that merely look like inline media.
func gptUsageTextRequest(requestBody []byte) []byte {
	if !bytes.Contains(requestBody, []byte("base64")) && !bytes.Contains(requestBody, []byte("data:")) &&
		!bytes.Contains(requestBody, []byte(`"data`)) && !bytes.Contains(requestBody, []byte("file_data")) &&
		!bytes.Contains(requestBody, []byte("b64_json")) && !bytes.Contains(requestBody, []byte("blob")) &&
		!bytes.Contains(requestBody, []byte("input_audio")) {
		return requestBody
	}
	root := parseRawJSONView(requestBody)
	var edits []jsonSpanEdit
	for _, key := range []string{"input", "messages"} {
		items := root.Get(key)
		if !items.IsArray() {
			continue
		}
		items.ForEach(func(_, item gjson.Result) bool {
			role := item.Get("role").String()
			for _, field := range []string{"content", "output"} {
				part := item.Get(field)
				switch part.Type {
				case gjson.JSON:
					collectGPTUsageMediaEdits(part, field, 0, &edits)
				case gjson.String:
					if field == "output" || role == "tool" || role == "function" {
						collectGPTUsageToolStringEdit(part, &edits)
					}
				}
			}
			return true
		})
	}
	body, ok := applyJSONSpanEdits(requestBody, edits)
	if !ok {
		return requestBody
	}
	return body
}

// Tool results can also be JSON encoded inside a string. Decode only one
// layer and only for tool results; ordinary user text is always opaque.
func collectGPTUsageToolStringEdit(part gjson.Result, edits *[]jsonSpanEdit) {
	payload := strings.TrimSpace(part.Str)
	replacement := `""`
	if !strings.HasPrefix(payload, "data:") || !strings.Contains(payload, ";base64,") {
		if len(payload) == 0 || (payload[0] != '[' && payload[0] != '{') || !gjson.Valid(payload) {
			return
		}
		var nested []jsonSpanEdit
		collectGPTUsageMediaEdits(gjson.Parse(part.Str), "output", 0, &nested)
		if len(nested) == 0 {
			return
		}
		clean, ok := applyJSONSpanEdits([]byte(part.Str), nested)
		if !ok {
			return
		}
		replacement = string(appendSJSONString(nil, string(clean)))
	}
	if edit, ok := newJSONSpanEdit(part, replacement); ok {
		*edits = append(*edits, edit)
	}
}

func collectGPTUsageMediaEdits(node gjson.Result, parent string, depth int, edits *[]jsonSpanEdit) {
	if depth > 16 {
		return
	}
	kind := node.Get("type").String()
	node.ForEach(func(key, value gjson.Result) bool {
		if value.Type == gjson.JSON {
			collectGPTUsageMediaEdits(value, key.Str, depth+1, edits)
			return true
		}
		if value.Type != gjson.String || value.Str == "" {
			return true
		}
		switch key.Str {
		case "image_url", "video_url", "url", "data":
			mediaData := key.Str == "data" && (kind == "image" || kind == "audio" || kind == "video" || kind == "base64" ||
				kind == "input_image" || kind == "input_audio" || kind == "input_video" || kind == "input_file" ||
				parent == "input_audio" || parent == "input_video" || node.Get("mimeType").Exists() || node.Get("media_type").Exists())
			if !mediaData && !strings.HasPrefix(strings.TrimSpace(value.Str), "data:") {
				return true
			}
		case "file_data", "b64_json", "base64", "image_base64", "blob":
		default:
			return true
		}
		if edit, ok := newJSONSpanEdit(value, `""`); ok {
			*edits = append(*edits, edit)
		}
		return true
	})
}
