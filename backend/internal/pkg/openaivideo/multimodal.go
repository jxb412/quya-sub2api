package openaivideo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/MoeForge/moego/ojson"
)

const (
	// MaxVideoReferences is the hard limit for distinct videos. One of the
	// four shared read calls remains available for a follow-up at this limit.
	MaxVideoReferences = 3
	// MaxImageReferences counts image parts, including repeated file IDs.
	MaxImageReferences = 16
	// MaxVideoRequestBodyBytes applies both before and after staged images
	// have been resolved to data URLs, separately from the sampled frame cap.
	MaxVideoRequestBodyBytes = 4 << 20
)

// An ambiguous media selector could resolve to a different file after
// unmarshalling and re-encoding the payload for an upstream provider.
func hasDuplicateKeys(obj ojson.Result) bool {
	seen := make(map[string]struct{})
	duplicate := false
	obj.ForEach(func(k, _ ojson.Result) bool {
		key := k.String()
		_, duplicate = seen[key]
		seen[key] = struct{}{}
		return !duplicate
	})
	return duplicate
}

func validReferenceID(id ojson.Result) bool {
	return id.Type == ojson.String && id.String() != "" && len(id.String()) <= 256 &&
		!strings.ContainsFunc(id.String(), func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

func validInputImageURL(value ojson.Result) bool {
	if value.Type != ojson.String {
		return false
	}
	src := value.String()
	if len(src) >= len("data:") && strings.EqualFold(src[:len("data:")], "data:") {
		header, data, ok := strings.Cut(src, ",")
		if !ok || len(header) > 32 {
			return false
		}
		switch strings.ToLower(header) {
		case "data:image/jpeg;base64", "data:image/png;base64", "data:image/webp;base64":
			// The HTTP handler validates decoded media type and dimensions.
			return validStdBase64(data)
		default:
			return false
		}
	}
	u, err := url.Parse(src)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") &&
		u.Hostname() != "" && u.User == nil && !strings.ContainsAny(src, " \\")
}

type videoSource struct {
	file StagedFile
	ref  string
	read bool
}

type inputImage struct {
	url    string
	detail string
}

// The numbered tool never exposes local file IDs or private upload references
// to the model. Indexes are one-based in prompts, calls and public results.
func (t *Turn) configureReader(doc *ojson.Doc) error {
	if err := doc.SetRaw("tools", readerToolDefinition); err != nil {
		return err
	}
	if len(t.sources) > 1 {
		if err := doc.Set("tools.0.description", "Inspect a numbered video in seconds [start,end), frames only. Read every video first, starting at 0. At most 12 frames per call and 4 calls total across all videos. Choose fps for the window."); err != nil {
			return err
		}
		if err := doc.Set("tools.0.parameters.properties.video_index.type", "integer"); err != nil {
			return err
		}
		if err := doc.Set("tools.0.parameters.required.-1", "video_index"); err != nil {
			return err
		}
	}
	return t.setNextRead(doc, 0)
}

// Require a call targeting an unread clip until every clip has yielded frames.
// Only then may the model choose a follow-up window or answer immediately.
func (t *Turn) setNextRead(doc *ojson.Doc, round int) error {
	unread := t.unreadIndexes()
	if len(t.sources) > 1 {
		allowed := unread
		if len(allowed) == 0 {
			for i := range t.sources {
				allowed = append(allowed, i+1)
			}
		}
		if err := doc.Set("tools.0.parameters.properties.video_index.enum", allowed); err != nil {
			return err
		}
	}
	if len(unread) != 0 {
		if round+len(unread) >= MaxInferenceTurns {
			return NewPostUploadStatusError(http.StatusBadGateway)
		}
		return doc.Set("tool_choice", map[string]string{"type": "function", "name": "video_read"})
	}
	if round == MaxInferenceTurns-1 {
		return doc.Set("tool_choice", "none")
	}
	return doc.Set("tool_choice", "auto")
}

func (t *Turn) unreadIndexes() []int {
	var unread []int
	for i := range t.sources {
		if !t.sources[i].read {
			unread = append(unread, i+1)
		}
	}
	return unread
}

func (t *Turn) sourceIndex(args ojson.Result) (int, bool) {
	if !args.IsObject() || hasDuplicateKeys(args) {
		return 0, false
	}
	index := args.Get("video_index")
	if len(t.sources) == 1 && !index.Exists() {
		return 0, true
	}
	n, err := strconv.Atoi(index.Raw)
	if index.Type != ojson.Number || err != nil || n < 1 || n > len(t.sources) {
		return 0, false
	}
	return n - 1, !t.sources[n-1].read || len(t.unreadIndexes()) == 0
}

func (t *Turn) prepareInput(doc *ojson.Doc) error {
	for i, m := range doc.Get("input").Array() {
		for j, p := range m.Get("content").Array() {
			switch p.Get("type").String() {
			case "input_image":
				t.images = append(t.images, inputImage{p.Get("image_url").String(), p.Get("detail").String()})
			case "input_video_reference":
				n := slices.IndexFunc(t.sources, func(s videoSource) bool { return s.file.ID == p.Get("file_id").String() })
				if n < 0 {
					return NewTurnError("unverified video reference")
				}
				label := "[Attached video: use video_read to inspect it before answering.]"
				if len(t.sources) > 1 {
					label = fmt.Sprintf("[Video %d: inspect with video_read (video_index=%d) before answering.]", n+1, n+1)
				}
				if err := doc.Set(fmt.Sprintf("input.%d.content.%d", i, j), map[string]string{
					"type": "input_text", "text": label,
				}); err != nil {
					return err
				}
			}
		}
	}
	return t.configureReader(doc)
}

func (t *Turn) verifyImages(doc ojson.Result) error {
	// All client input precedes the appended frame batches. Validate both
	// sequences independently so a client image can never count as a read.
	images, frames := t.images, t.frames
	for _, item := range doc.Get("input").Array() {
		for _, part := range item.Get("content").Array() {
			if part.Get("type").String() != "input_image" {
				continue
			}
			src := part.Get("image_url")
			if item.Get("role").String() != "user" || src.Type != ojson.String || part.Get("file_id").Exists() || hasDuplicateKeys(part) {
				return NewTurnError("unexpected image in the final payload")
			}
			if len(images) != 0 {
				if src.String() != images[0].url || part.Get("detail").String() != images[0].detail {
					return NewTurnError("input images changed in the final payload")
				}
				images = images[1:]
				continue
			}
			if len(frames) == 0 || src.String() != frames[0] {
				return NewTurnError("video frames changed in the final payload")
			}
			frames = frames[1:]
		}
	}
	if len(images) != 0 || len(frames) != 0 {
		return NewTurnError("input images or video frames missing from the final payload")
	}
	return nil
}

func (t *Turn) uploadSources(ctx context.Context, model string) error {
	for i := range t.sources {
		source := &t.sources[i]
		if source.ref != "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		ref, err := t.viewer.Upload(ctx, source.file.Data, model)
		if err != nil || ref == "" {
			return t.failure(ctx, err)
		}
		if slices.ContainsFunc(t.sources[:i], func(s videoSource) bool { return s.ref == ref }) {
			return NewPostUploadStatusError(http.StatusBadGateway)
		}
		source.ref = ref
	}
	return nil
}

// A pre-upload failure for clip 2 or 3 is a post-upload failure for the
// request. Never replay earlier media or metered turns on another account.
func (t *Turn) failure(ctx context.Context, err error) error {
	err = VideoFailure(ctx, err)
	if status, ok := errors.AsType[UpstreamStatusError](err); ok && status.BeforeUpload() && t.Uploaded() {
		return NewPostUploadStatusError(status.StatusCode())
	}
	return err
}
