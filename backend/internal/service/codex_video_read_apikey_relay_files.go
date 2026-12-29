package service

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/tidwall/gjson"
)

// A relay is scoped to one Responses attempt on a single account. The
// handler has already leased each distinct MP4 and inlined staged images.
type videoAPIReferences struct {
	files      []openaivideo.StagedFile
	toUpstream map[string]string
	toLocal    map[string]string
}

func newVideoAPIReferences(ctx context.Context, body []byte) *videoAPIReferences {
	files := openaivideo.Files(ctx)
	ids, images, matched, err := openaivideo.References(body)
	if err != nil || !matched || len(images) != 0 || len(ids) == 0 || len(ids) != len(files) {
		return nil
	}
	var total int64
	for i, file := range files {
		total += int64(len(file.Data))
		if file.ID != ids[i] || len(file.Data) == 0 || int64(len(file.Data)) > openaivideo.DefaultMaxFileBytes ||
			total > openaivideo.DefaultMaxOwnerBytes {
			return nil
		}
	}
	return &videoAPIReferences{
		files: files, toUpstream: make(map[string]string, len(files)), toLocal: make(map[string]string, len(files)),
	}
}

// A repeated upstream ID for different files is ambiguous. Stop before
// inference and delete that handle only once.
func (r *videoAPIReferences) bind(local, upstream string) bool {
	if upstream == "" || r.toLocal[upstream] != "" || r.toUpstream[local] != "" {
		return false
	}
	r.toLocal[upstream], r.toUpstream[local] = local, upstream
	return true
}

// Record JSON value positions before replacing anything. This avoids
// cascading substitutions if the two file namespaces overlap, preserves
// opaque image URLs and text, and copies the request only once.
type videoIDEdit struct {
	start, end  int
	replacement string
}

func videoFileIDEdit(id gjson.Result, replacement string) videoIDEdit {
	return videoIDEdit{start: id.Index, end: id.Index + len(id.Raw), replacement: replacement}
}

func applyVideoIDEdits(body []byte, edits []videoIDEdit, limit int64) ([]byte, error) {
	if len(edits) == 0 {
		return body, nil
	}
	size, offset := len(body), 0
	// There are at most three different IDs, even if a caller repeats the
	// same reference many times. Encode each only once, before sizing.
	encoded := make(map[string][]byte, openaivideo.MaxVideoReferences)
	for _, edit := range edits {
		if edit.start < offset || edit.end > len(body) || edit.end <= edit.start || body[edit.start] != '"' {
			return nil, openaivideo.NewPostUploadStatusError(http.StatusBadGateway)
		}
		if encoded[edit.replacement] == nil {
			encoded[edit.replacement], _ = json.Marshal(edit.replacement)
		}
		size += len(encoded[edit.replacement]) - (edit.end - edit.start)
		offset = edit.end
	}
	if int64(size) > limit {
		return nil, openaivideo.NewMemoryLimitError()
	}
	out := make([]byte, 0, size)
	offset = 0
	for _, edit := range edits {
		out = append(out, body[offset:edit.start]...)
		out = append(out, encoded[edit.replacement]...)
		offset = edit.end
	}
	return append(out, body[offset:]...), nil
}

func (r *videoAPIReferences) request(body []byte) ([]byte, error) {
	var edits []videoIDEdit
	seen := make(map[string]bool, len(r.files))
	for _, msg := range gjson.GetBytes(body, "input").Array() {
		for _, part := range msg.Get("content").Array() {
			if part.Get("type").String() != "input_video_reference" {
				continue
			}
			id := part.Get("file_id")
			upstream := r.toUpstream[id.Str]
			if id.Type != gjson.String || upstream == "" {
				return nil, openaivideo.NewTurnError("invalid video reference")
			}
			seen[id.Str] = true
			edits = append(edits, videoFileIDEdit(id, upstream))
		}
	}
	if len(seen) != len(r.files) {
		return nil, openaivideo.NewTurnError("missing video reference")
	}
	return applyVideoIDEdits(body, edits, openaivideo.MaxVideoRequestBodyBytes)
}

// A text answer alone is not proof of a successful video read. Older
// single-video gateways omit file_id, but with several files each completed
// server read must identify its source. Restore caller IDs in tool metadata.
func (r *videoAPIReferences) response(payload []byte, limit int64) ([]byte, bool) {
	if !gjson.ValidBytes(payload) || !openAIVideoTurnPayloadIsUsable(payload) {
		return nil, false
	}
	doc := gjson.ParseBytes(payload)
	if !doc.IsObject() || hasDuplicateJSONObjectKeys(doc) || !doc.Get("output").IsArray() {
		return nil, false
	}
	status := doc.Get("status").String()
	if len(r.files) > 1 && status != "completed" && status != "incomplete" {
		return nil, false
	}
	seen := make(map[string]bool, len(r.files))
	var edits []videoIDEdit
	answer := false
	for _, item := range doc.Get("output").Array() {
		if !item.IsObject() || hasDuplicateJSONObjectKeys(item) {
			return nil, false
		}
		switch kind := item.Get("type").String(); kind {
		case "video_read_call", "video_metadata_call":
			if execution := item.Get("execution"); execution.Exists() && execution.Type != gjson.Null && execution.String() != "server" {
				return nil, false
			}
			id := item.Get("file_id")
			local := ""
			if id.Exists() && id.Type != gjson.Null {
				local = r.toLocal[id.Str]
				if id.Type != gjson.String || local == "" {
					return nil, false
				}
				edits = append(edits, videoFileIDEdit(id, local))
			} else if len(r.files) == 1 {
				local = r.files[0].ID
			}
			if kind == "video_read_call" && item.Get("status").String() == "completed" {
				if local == "" || item.Get("error").Type != gjson.Null {
					return nil, false
				}
				if index := item.Get("video_index"); len(r.files) > 1 && index.Exists() {
					n := index.Int()
					if index.Type != gjson.Number || n < 1 || n > int64(len(r.files)) || index.Float() != float64(n) || r.files[n-1].ID != local {
						return nil, false
					}
				}
				seen[local] = true
			}
		case "video_read_call_output":
			// The provider may attach a diagnostic string instead of read
			// results. A completed *call* alone is then not proof of a read.
			if len(r.files) > 1 && (item.Get("status").String() != "completed" ||
				item.Get("error").Type != gjson.Null || item.Get("output").Type == gjson.String) {
				return nil, false
			}
		case "message":
			answer = answer || openAIResponsesMessageItemHasVisibleText(item)
		}
	}
	if len(seen) != len(r.files) || (!answer && status != "incomplete") {
		return nil, false
	}
	out, err := applyVideoIDEdits(payload, edits, limit)
	return out, err == nil
}
