package openaivideo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"

	"github.com/MoeForge/moego/ojson"
)

type (
	fileKey           struct{}
	clientModelKey    struct{}
	frameModeratorKey struct{}
)

// FrameModeratorFunc inspects a batch of extracted frame data URLs before they
// are replayed to upstream inference. Returning a non-nil error aborts the turn.
type FrameModeratorFunc func(ctx context.Context, frames []string) error

// StagedFile is a caller-verified video. Data remains owned by the store lease.
type StagedFile struct {
	ID       string
	Filename string
	Data     []byte
}

// WithFiles records videos in first-reference order, without copying media.
func WithFiles(ctx context.Context, files []StagedFile) context.Context {
	staged := make([]StagedFile, 0, len(files))
	for _, file := range files {
		if slices.ContainsFunc(staged, func(f StagedFile) bool { return f.ID == file.ID }) {
			continue
		}
		file.Filename = sanitizeFilename(file.Filename)
		staged = append(staged, file)
	}
	return context.WithValue(ctx, fileKey{}, staged)
}

// Files returns the ordered videos attached to ctx. Treat their bytes as read-only.
func Files(ctx context.Context) []StagedFile {
	if ctx == nil {
		return nil
	}
	files, _ := ctx.Value(fileKey{}).([]StagedFile)
	return slices.Clone(files)
}

// WithFile attaches a caller-verified staged video file to ctx without placing
// raw media bytes in JSON payloads, headers, or logs.
func WithFile(ctx context.Context, id string, data []byte) context.Context {
	return WithFileWithName(ctx, id, "", data)
}

// WithFileWithName behaves like WithFile and records the sanitized upload
// filename for upstream API-key relay uploads.
func WithFileWithName(ctx context.Context, id, filename string, data []byte) context.Context {
	return WithFiles(ctx, []StagedFile{{ID: id, Filename: filename, Data: data}})
}

// WithClientModel records the client-requested model name before channel or
// composite model rewriting so the final response can restore it accurately.
func WithClientModel(ctx context.Context, model string) context.Context {
	model = strings.TrimSpace(model)
	if model == "" {
		return ctx
	}
	return context.WithValue(ctx, clientModelKey{}, model)
}

// ClientModel returns the client-requested model name attached to ctx, or empty.
func ClientModel(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	model, _ := ctx.Value(clientModelKey{}).(string)
	return model
}

// WithFrameModerator attaches an image-moderation callback executed on each
// extracted frame batch before the next inference turn is dispatched.
func WithFrameModerator(ctx context.Context, fn FrameModeratorFunc) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, frameModeratorKey{}, fn)
}

func frameModeratorFromContext(ctx context.Context) FrameModeratorFunc {
	if ctx == nil {
		return nil
	}
	fn, _ := ctx.Value(frameModeratorKey{}).(FrameModeratorFunc)
	return fn
}

func fileFromContext(ctx context.Context) StagedFile {
	if files := Files(ctx); len(files) > 0 {
		return files[0]
	}
	return StagedFile{}
}

// File returns the staged video bytes attached to ctx, or nil when absent.
func File(ctx context.Context) []byte {
	return fileFromContext(ctx).Data
}

// FileID returns the staged video file ID attached to ctx, or empty when absent.
func FileID(ctx context.Context) string {
	return fileFromContext(ctx).ID
}

// FileName returns the sanitized staged video filename attached to ctx,
// defaulting to "video.mp4" when none was recorded.
func FileName(ctx context.Context) string {
	if name := strings.TrimSpace(fileFromContext(ctx).Filename); name != "" {
		return name
	}
	return defaultFilename
}

var (
	videoReadMarkerBytes           = []byte("video_read")
	inputVideoReferenceMarkerBytes = []byte("input_video_reference")
	unicodeASCIIEscapeMarkerBytes  = []byte(`\u00`)
)

// MayContainVideoReference is a fast pre-filter that avoids parsing JSON on
// ordinary Responses payloads that mention neither video_read nor
// input_video_reference, while also accounting for JSON \u00XX ASCII escapes.
func MayContainVideoReference(body []byte) bool {
	return bytes.Contains(body, videoReadMarkerBytes) ||
		bytes.Contains(body, inputVideoReferenceMarkerBytes) ||
		bytes.Contains(body, unicodeASCIIEscapeMarkerBytes)
}

// HasVideoInputReference recognizes an actual video part on either shape of
// response.create. A tool declaration or plain text alone isn't a video input.
func HasVideoInputReference(body []byte) bool {
	if !bytes.Contains(body, inputVideoReferenceMarkerBytes) && !bytes.Contains(body, unicodeASCIIEscapeMarkerBytes) {
		return false
	}
	root := ojson.ParseBytes(body)
	for _, path := range []string{"input", "response.input"} {
		for _, item := range root.Get(path).Array() {
			if item.Get("type").String() == "input_video_reference" {
				return true
			}
			for _, part := range item.Get("content").Array() {
				if part.Get("type").String() == "input_video_reference" {
					return true
				}
			}
		}
	}
	return false
}

// Reference is the single-video adapter. Do not let single-file relays
// accidentally replace multiple distinct videos with the same upstream ID.
func Reference(body []byte) (string, bool, error) {
	ids, _, matched, err := References(body)
	if !matched || err != nil {
		return "", matched, err
	}
	if len(ids) != 1 {
		return "", true, errors.New("expected one uploaded video")
	}
	return ids[0], true, nil
}

// References recognizes hosted server-side video_read. Unrelated Responses
// requests (including a function named video_read) retain their normal route.
// File IDs are unique within each list, ordered by first occurrence.
func References(body []byte) (videoIDs []string, imageIDs []string, matched bool, err error) {
	if !MayContainVideoReference(body) {
		return nil, nil, false, nil
	}
	root := ojson.ParseBytes(body)
	toolsVal := root.Get("tools")
	tools := toolsVal.Array()
	for _, t := range tools {
		if t.IsObject() && t.Get("type").String() == "video_read" {
			matched = true
		}
	}
	if !matched && !HasVideoInputReference(body) {
		return nil, nil, false, nil
	}
	if len(body) > MaxVideoRequestBodyBytes {
		return nil, nil, true, errors.New("video_read request body exceeds 4 MiB")
	}
	invalid := !root.IsObject() || !toolsVal.IsArray() || !root.Get("input").IsArray() || hasDuplicateKeys(root)
	images := 0
	for _, m := range root.Get("input").Array() {
		if !m.IsObject() {
			invalid = true
			continue
		}
		kind := m.Get("type").String()
		content := m.Get("content")
		if (kind != "" && kind != "message") || m.Get("role").String() != "user" || hasDuplicateKeys(m) ||
			(!content.IsArray() && content.Type != ojson.String) {
			invalid = true
		}
		if content.Type == ojson.String {
			continue
		}
		for _, part := range content.Array() {
			if !part.IsObject() {
				invalid = true
				continue
			}
			if hasDuplicateKeys(part) {
				invalid = true
			}
			switch part.Get("type").String() {
			case "input_video_reference":
				matched = true
				id := part.Get("file_id")
				if part.Get("execution").String() != "server" || !validReferenceID(id) {
					invalid = true
				} else if !slices.Contains(videoIDs, id.String()) {
					if len(videoIDs) >= MaxVideoReferences {
						return nil, nil, true, fmt.Errorf("video_read supports at most %d distinct videos", MaxVideoReferences)
					}
					videoIDs = append(videoIDs, id.String())
				}
			case "input_image":
				images++
				if images > MaxImageReferences {
					continue
				}
				id, src := part.Get("file_id"), part.Get("image_url")
				if id.Exists() == src.Exists() || (id.Exists() && !validReferenceID(id)) ||
					(src.Exists() && !validInputImageURL(src)) {
					invalid = true
				} else if id.Exists() && !slices.Contains(imageIDs, id.String()) {
					imageIDs = append(imageIDs, id.String())
				}
			case "input_text":
				if part.Get("text").Type != ojson.String {
					invalid = true
				}
			default:
				invalid = true
			}
		}
	}
	if !matched {
		return nil, nil, false, nil
	}
	if images > MaxImageReferences {
		return nil, nil, true, fmt.Errorf("video_read supports at most %d input images", MaxImageReferences)
	}
	for _, id := range imageIDs {
		if slices.Contains(videoIDs, id) {
			return nil, nil, true, errors.New("one file cannot be used as both a video and an image")
		}
	}
	if streamVal := root.Get("stream"); streamVal.Exists() && streamVal.Type != ojson.Null && (!streamVal.IsBool() || streamVal.Bool()) {
		invalid = true
	}
	if bgVal := root.Get("background"); bgVal.Exists() && bgVal.Type != ojson.Null && (!bgVal.IsBool() || bgVal.Bool()) {
		invalid = true
	}
	if incVal := root.Get("include"); incVal.Exists() && incVal.Type != ojson.Null && !incVal.IsArray() {
		invalid = true
	}
	if invalid || len(videoIDs) == 0 || len(tools) != 1 || hasDuplicateKeys(tools[0]) ||
		tools[0].Get("type").String() != "video_read" || tools[0].Get("execution").String() != "server" ||
		root.Get("previous_response_id").String() != "" || root.Get("conversation").Exists() ||
		root.Get("tool_choice").Exists() || root.Get("functions").Exists() || root.Get("function_call").Exists() ||
		!ojson.ValidBytes(body) {
		return nil, nil, true, errors.New("expected one server video_read tool and uploaded video references in non-streaming user messages with optional text or images")
	}
	return videoIDs, imageIDs, true, nil
}

// RewriteReferenceFileID replaces the input_video_reference file_id inside a
// validated server-side video_read request body with upstreamFileID while
// preserving all other request fields.
func RewriteReferenceFileID(body []byte, expectedFileID, upstreamFileID string) ([]byte, error) {
	upstreamFileID = strings.TrimSpace(upstreamFileID)
	if upstreamFileID == "" {
		return nil, TurnError{reason: "missing upstream video file_id"}
	}
	id, matched, refErr := Reference(body)
	if !matched || refErr != nil || (expectedFileID != "" && id != expectedFileID) {
		return nil, TurnError{reason: "invalid hosted video request"}
	}
	doc := ojson.NewDoc(body)
	replaced := false
	for i, m := range doc.Get("input").Array() {
		for j, p := range m.Get("content").Array() {
			if p.Get("type").String() != "input_video_reference" {
				continue
			}
			var partMap map[string]any
			dec := json.NewDecoder(strings.NewReader(p.Raw))
			dec.UseNumber()
			if err := dec.Decode(&partMap); err != nil || partMap == nil {
				return nil, fmt.Errorf("decode input_video_reference part: %w", err)
			}
			partMap["file_id"] = upstreamFileID
			if err := doc.Set(fmt.Sprintf("input.%d.content.%d", i, j), partMap); err != nil {
				return nil, fmt.Errorf("rewrite input_video_reference file_id: %w", err)
			}
			replaced = true
		}
	}
	if !replaced {
		return nil, TurnError{reason: "invalid hosted video request"}
	}
	out := doc.Bytes()
	rewrittenID, ok, err := Reference(out)
	if !ok || err != nil || rewrittenID != upstreamFileID {
		return nil, TurnError{reason: "rewritten video request failed validation"}
	}
	return out, nil
}

// Viewer uploads a staged video and extracts sampled frames for a single request.
type Viewer interface {
	Upload(ctx context.Context, data []byte, model string) (string, error)
	View(ctx context.Context, ref string, start, end, fps float64) ([]string, error)
}

const (
	// MaxInferenceTurns is the maximum number of inference turns executed by a
	// single server-side video_read request (up to 4 video_read calls + 1 final answer).
	MaxInferenceTurns = 5

	readerToolDefinition = `[{"type":"function","name":"video_read","description":"Inspect the attached video in seconds [start,end), frames only. Start at 0. At most 12 frames per call, 4 calls total. Choose fps for the window. Shorter results may indicate the end.","strict":true,"parameters":{"type":"object","properties":{"start":{"type":"number"},"end":{"type":"number"},"fps":{"type":"number"}},"required":["start","end","fps"],"additionalProperties":false}}]`
)

// Turn binds upstream video uploads and all extracted frames to one sequence
// of inference turns on a single credential.
type Turn struct {
	viewer  Viewer
	sources []videoSource
	images  []inputImage
	frames  []string
}

// Uploaded reports whether any video has been uploaded upstream.
func (t *Turn) Uploaded() bool {
	return t != nil && len(t.sources) > 0 && t.sources[0].ref != ""
}

// Prepare validates the finalized outbound inference payload right before
// dispatch. Upload occurs only after the first turn passes payload and identity
// validation.
func (t *Turn) Prepare(ctx context.Context, finalPayload []byte) error {
	doc := ojson.ParseBytes(finalPayload)
	model := doc.Get("model")
	if !doc.IsObject() || !doc.Get("tools").IsArray() || !doc.Get("input").IsArray() ||
		model.Type != ojson.String || model.String() == "" || doc.Get("tools.#").Int() != 1 ||
		doc.Get("tools.0.type").String() != "function" || doc.Get("tools.0.name").String() != "video_read" {
		return TurnError{reason: "video requires a model and the video_read function in the final payload"}
	}
	if err := t.verifyImages(doc); err != nil {
		return err
	}
	return t.uploadSources(ctx, model.String())
}

// Run executes the multi-turn server-side video_read loop. Failed reads fail
// closed rather than degrading into a text-only guess.
func Run(ctx context.Context, body []byte, v Viewer, infer func([]byte, *Turn) ([]byte, error)) (out []byte, errRun error) {
	files := Files(ctx)
	videoIDs, imageIDs, matched, errRef := References(body)
	if !matched || errRef != nil || len(imageIDs) != 0 || len(files) != len(videoIDs) {
		return nil, TurnError{reason: "invalid hosted video request"}
	}
	turn := &Turn{viewer: v, sources: make([]videoSource, len(files))}
	for i, file := range files {
		if len(file.Data) == 0 || file.ID != videoIDs[i] {
			return nil, TurnError{reason: "invalid hosted video request"}
		}
		turn.sources[i].file = file
	}
	workingLease := WorkingLeaseFromContext(ctx)
	docEstimate := int64(len(body)) + int64(len(readerToolDefinition)) + 512
	if workingLease != nil {
		if err := workingLease.SetDocBytes(docEstimate); err != nil {
			return nil, VideoFailure(ctx, err)
		}
		defer func() {
			// Retain turnPayloadHeld on success so the final response bytes stay
			// accounted until the caller finishes writing them and releases the lease.
			if errRun != nil {
				_ = workingLease.SetTurnPayloadBytes(0)
			}
			_ = workingLease.SetDocBytes(0)
		}()
	}
	doc := ojson.NewDoc(body)
	if err := turn.prepareInput(doc); err != nil {
		return nil, err
	}
	if err := doc.Set("parallel_tool_calls", false); err != nil {
		return nil, err
	}
	if err := ensureDocReasoningInclude(doc); err != nil {
		return nil, err
	}
	defer func() {
		if errRun != nil {
			errRun = turn.failure(ctx, errRun)
		}
	}()

	// Sum every numeric usage field, including nested details such as
	// cached_tokens and reasoning_tokens, across all inference rounds.
	totals := map[string]int64{}
	var reads []map[string]any
	var frameBytes int
	for round := 0; round < MaxInferenceTurns; round++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if workingLease != nil {
			// Repeated video labels and the numbered schema can grow the
			// initial document. Reserve both live copies before serialization.
			if int64(doc.Len()) > docEstimate {
				docEstimate = int64(doc.Len())
				if err := workingLease.SetDocBytes(docEstimate); err != nil {
					return nil, err
				}
			}
			if err := workingLease.SetTurnPayloadBytes(int64(doc.Len())); err != nil {
				return nil, err
			}
		}
		turnPayload := doc.Bytes()
		response, errInfer := infer(turnPayload, turn)
		if workingLease != nil {
			_ = workingLease.SetTurnPayloadBytes(0)
		}
		if errInfer != nil {
			return nil, errInfer
		}
		if turn.sources[len(turn.sources)-1].ref == "" {
			return nil, TurnError{reason: "video inference skipped upload validation"}
		}
		result := ojson.ParseBytes(response)
		accumulateUsageLeaves("", result.Get("usage"), totals, 0)
		turnStatus := strings.ToLower(strings.TrimSpace(result.Get("status").String()))
		if !result.IsObject() || result.Get("error").IsObject() || turnStatus == "failed" || turnStatus == "cancelled" || turnStatus == "canceled" || !result.Get("output").IsArray() {
			return nil, NewPostUploadStatusError(http.StatusBadGateway)
		}

		var call ojson.Result
		for _, item := range result.Get("output").Array() {
			if item.Get("type").String() != "function_call" {
				continue
			}
			if call.Exists() || item.Get("name").String() != "video_read" {
				return nil, NewPostUploadStatusError(http.StatusBadGateway)
			}
			call = item
		}
		if !call.Exists() {
			if len(turn.unreadIndexes()) > 0 {
				return nil, NewPostUploadStatusError(http.StatusBadGateway)
			}
			if errTerm := validateTerminalTurnResponse(result); errTerm != nil {
				return nil, errTerm
			}
			if workingLease != nil {
				finalEstimate := int64(len(response)) + int64(len(reads)*256) + 512
				for _, read := range reads {
					if id, ok := read["file_id"].(string); ok {
						finalEstimate += int64(len(id) + 40)
					}
				}
				if err := workingLease.SetTurnPayloadBytes(finalEstimate); err != nil {
					return nil, err
				}
			}
			final := ojson.NewDoc(response)
			if err := restoreFinalResponseRequestSettings(final, body, result); err != nil {
				return nil, err
			}
			if len(totals) > 0 && !result.Get("usage").IsObject() {
				if err := final.SetRaw("usage", "{}"); err != nil {
					return nil, err
				}
			}
			for _, path := range slices.Sorted(maps.Keys(totals)) {
				if err := final.Set("usage."+path, totals[path]); err != nil {
					return nil, err
				}
			}
			if err := final.SetRaw("output", "[]"); err != nil {
				return nil, err
			}
			for _, r := range reads {
				if err := final.Set("output.-1", r); err != nil {
					return nil, err
				}
			}
			for _, item := range result.Get("output").Array() {
				if err := final.SetRaw("output.-1", item.Raw); err != nil {
					return nil, err
				}
			}
			if workingLease != nil {
				if err := workingLease.SetTurnPayloadBytes(int64(final.Len())); err != nil {
					return nil, err
				}
			}
			return final.Bytes(), nil
		}

		callStatus := strings.ToLower(strings.TrimSpace(call.Get("status").String()))
		if turnStatus == "incomplete" || callStatus == "incomplete" || callStatus == "failed" || callStatus == "cancelled" || callStatus == "canceled" {
			return nil, NewPostUploadStatusError(http.StatusBadGateway)
		}
		rawArgs := []byte(call.Get("arguments").String())
		if !ojson.ValidBytes(rawArgs) {
			return nil, NewPostUploadStatusError(http.StatusBadGateway)
		}
		args := ojson.ParseBytes(rawArgs)
		index, validIndex := turn.sourceIndex(args)
		if !validIndex {
			return nil, NewPostUploadStatusError(http.StatusBadGateway)
		}
		source := &turn.sources[index]
		start, end, fps := args.Get("start").Float(), args.Get("end").Float(), args.Get("fps").Float()
		callID := call.Get("call_id").String()
		if round == MaxInferenceTurns-1 || callID == "" || args.Get("start").Type != ojson.Number ||
			args.Get("end").Type != ojson.Number || args.Get("fps").Type != ojson.Number ||
			!(start >= 0 && start < end && end <= 36000 && fps >= 0.01 && fps <= 60 && math.Ceil((end-start)*fps-1e-9) <= 12) {
			return nil, NewPostUploadStatusError(http.StatusBadGateway)
		}
		remainingBudget := DefaultMaxTurnFrameBytes - frameBytes
		if remainingBudget <= 0 {
			return nil, NewFrameBudgetExceededError()
		}
		images, errView := v.View(WithFrameByteBudget(ctx, remainingBudget), source.ref, start, end, fps)
		if source.read && errors.Is(errView, ErrNoVideoFrames) {
			images = nil
			errView = nil
		}
		if errView != nil || len(images) > 12 || (len(images) == 0 && !source.read) {
			return nil, VideoFailure(ctx, errView)
		}
		parts := make([]map[string]string, 0, len(images))
		var batchFrameBytes int64
		for _, img := range images {
			if img == "" {
				return nil, NewPostUploadStatusError(http.StatusBadGateway)
			}
			frameBytes += len(img)
			batchFrameBytes += int64(len(img))
			if frameBytes > DefaultMaxTurnFrameBytes {
				return nil, NewFrameBudgetExceededError()
			}
			parts = append(parts, map[string]string{"type": "input_image", "image_url": img})
		}
		if len(images) > 0 {
			source.read = true
			if workingLease != nil {
				if err := workingLease.EnsureFramesRetained(int64(frameBytes)); err != nil {
					return nil, err
				}
			}
			if moderate := frameModeratorFromContext(ctx); moderate != nil {
				if errMod := moderate(ctx, images); errMod != nil {
					return nil, VideoFailure(ctx, errMod)
				}
			}
		}
		callOutputMsg := fmt.Sprintf("%d frames follow in order for [%g, %g) seconds at %g fps. %d further reads available.", len(images), start, end, fps, MaxInferenceTurns-2-round)
		if len(images) == 0 {
			callOutputMsg = fmt.Sprintf("0 frames returned for [%g, %g) seconds at %g fps (end of video reached). %d further reads available.", start, end, fps, MaxInferenceTurns-2-round)
		}
		if len(turn.sources) > 1 {
			callOutputMsg = fmt.Sprintf("Video %d: %s", index+1, callOutputMsg)
		}
		var replayItemsBytes int64
		outputItems := result.Get("output").Array()
		for _, item := range outputItems {
			if item.Get("type").String() == "reasoning" && item.Get("encrypted_content").String() == "" {
				continue
			}
			replayItemsBytes += int64(len(item.Raw)) + 4
		}
		replayGrowth := replayItemsBytes + int64(len(callID)+len(callOutputMsg)+96)
		if len(parts) > 0 {
			replayGrowth += batchFrameBytes + int64(len(parts)*48+64)
		}
		if workingLease != nil {
			if err := workingLease.AddDocBytes(replayGrowth); err != nil {
				return nil, err
			}
		}
		docEstimate += replayGrowth

		turn.frames = append(turn.frames, images...)
		read := map[string]any{
			"type":          "video_read_call",
			"id":            "vrc_" + callID,
			"call_id":       callID,
			"status":        "completed",
			"execution":     "server",
			"start_seconds": start,
			"end_seconds":   end,
			"modalities":    []string{"frames"},
			"frames":        map[string]any{"fps": fps},
		}
		if len(turn.sources) > 1 {
			read["file_id"] = source.file.ID
			read["video_index"] = index + 1
		}
		reads = append(reads, read)
		// Replay the completed turn in order under store=false: strip upstream
		// item IDs and keep reasoning items only when encrypted_content is present.
		for _, item := range outputItems {
			if item.Get("type").String() == "reasoning" && item.Get("encrypted_content").String() == "" {
				continue
			}
			replay := ojson.NewDocString(item.Raw)
			if err := replay.Delete("id"); err != nil {
				return nil, err
			}
			if err := doc.SetRaw("input.-1", replay.String()); err != nil {
				return nil, err
			}
		}
		if err := doc.Set("input.-1", map[string]string{
			"type":    "function_call_output",
			"call_id": callID,
			"output":  callOutputMsg,
		}); err != nil {
			return nil, err
		}
		if len(parts) > 0 {
			if err := doc.Set("input.-1", map[string]any{"role": "user", "content": parts}); err != nil {
				return nil, err
			}
		}
		if err := turn.setNextRead(doc, round+1); err != nil {
			return nil, err
		}
	}
	return nil, NewPostUploadStatusError(http.StatusBadGateway)
}

const maxUsageAggregationDepth = 8

func restoreFinalResponseRequestSettings(final *ojson.Doc, body []byte, _ ojson.Result) error {
	if err := final.SetRaw("tools", ojson.GetBytesNoCopy(body, "tools").Raw); err != nil {
		return err
	}
	parallelToolCalls := true
	if origParallel := ojson.GetBytesNoCopy(body, "parallel_tool_calls"); origParallel.IsBool() {
		parallelToolCalls = origParallel.Bool()
	}
	if err := final.Set("parallel_tool_calls", parallelToolCalls); err != nil {
		return err
	}
	if origChoice := ojson.GetBytesNoCopy(body, "tool_choice"); origChoice.Exists() && origChoice.Type != ojson.Null {
		return final.SetRaw("tool_choice", origChoice.Raw)
	}
	return final.Set("tool_choice", "auto")
}

func validateTerminalTurnResponse(result ojson.Result) error {
	if result.Get("error").IsObject() {
		return NewPostUploadStatusError(http.StatusBadGateway)
	}
	status := strings.ToLower(strings.TrimSpace(result.Get("status").String()))
	switch status {
	case "failed", "cancelled", "canceled":
		return NewPostUploadStatusError(http.StatusBadGateway)
	case "incomplete":
		if len(result.Get("output").Array()) > 0 || result.Get("incomplete_details").IsObject() || hasPositiveUsageLeaf(result.Get("usage"), 0) {
			return nil
		}
		return NewPostUploadStatusError(http.StatusBadGateway)
	default:
		if !outputHasVisibleProduct(result.Get("output")) {
			return NewPostUploadStatusError(http.StatusBadGateway)
		}
		return nil
	}
}

func outputHasVisibleProduct(output ojson.Result) bool {
	if !output.IsArray() {
		return false
	}
	for _, item := range output.Array() {
		if !item.IsObject() {
			return true
		}
		switch strings.TrimSpace(item.Get("type").String()) {
		case "reasoning":
			continue
		case "message":
			if messageItemHasVisibleText(item) {
				return true
			}
		default:
			return true
		}
	}
	return false
}

func messageItemHasVisibleText(item ojson.Result) bool {
	if text := item.Get("text"); text.Exists() && strings.TrimSpace(text.String()) != "" {
		return true
	}
	content := item.Get("content")
	if !content.Exists() || content.Type == ojson.Null {
		return false
	}
	if content.Type == ojson.String {
		return strings.TrimSpace(content.String()) != ""
	}
	for _, part := range content.Array() {
		switch strings.TrimSpace(part.Get("type").String()) {
		case "output_text", "text":
			if strings.TrimSpace(part.Get("text").String()) != "" {
				return true
			}
		case "refusal":
			if strings.TrimSpace(part.Get("refusal").String()) != "" {
				return true
			}
		default:
			return true
		}
	}
	return false
}

func hasPositiveUsageLeaf(obj ojson.Result, depth int) bool {
	if !obj.IsObject() || depth >= maxUsageAggregationDepth {
		return false
	}
	found := false
	obj.ForEach(func(_, value ojson.Result) bool {
		if value.Type == ojson.Number && value.Int() > 0 {
			found = true
			return false
		}
		if value.IsObject() && hasPositiveUsageLeaf(value, depth+1) {
			found = true
			return false
		}
		return true
	})
	return found
}

func ensureDocReasoningInclude(doc *ojson.Doc) error {
	const encrypted = "reasoning.encrypted_content"
	inc := doc.Get("include")
	if !inc.Exists() || inc.Type == ojson.Null {
		return doc.Set("include", []string{encrypted})
	}
	if !inc.IsArray() {
		return nil
	}
	for _, item := range inc.Array() {
		if item.String() == encrypted {
			return nil
		}
	}
	return doc.Set("include.-1", encrypted)
}

func accumulateUsageLeaves(prefix string, obj ojson.Result, totals map[string]int64, depth int) {
	if !obj.IsObject() || depth >= maxUsageAggregationDepth {
		return
	}
	obj.ForEach(func(key, value ojson.Result) bool {
		name := strings.TrimSpace(key.String())
		if name == "" || strings.Contains(name, ".") {
			return true
		}
		path := name
		if prefix != "" {
			path = prefix + "." + name
		}
		if value.Type == ojson.Number {
			totals[path] += value.Int()
			return true
		}
		if value.IsObject() {
			accumulateUsageLeaves(path, value, totals, depth+1)
		}
		return true
	})
}
