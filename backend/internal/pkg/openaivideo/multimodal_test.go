package openaivideo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
)

const mixedRequest = `{
	"model":"gpt-6.3-astra","tools":[{"type":"video_read","execution":"server"}],
	"input":[
		{"role":"user","content":"Compare the two clips and these images."},
		{"role":"user","content":[
			{"type":"input_image","image_url":"https://example.org/a.png","detail":"high"},
			{"type":"input_video_reference","file_id":"file-b","execution":"server"},
			{"type":"input_text","text":"versus"},
			{"type":"input_video_reference","file_id":"file-a","execution":"server"}]},
		{"role":"user","content":[
			{"type":"input_video_reference","file_id":"file-b","execution":"server"},
			{"type":"input_image","image_url":"data:image/png;base64,YQ=="}]}
	]}`

func mixedFiles() []StagedFile {
	return []StagedFile{
		{ID: "file-b", Filename: "dir/b.mp4", Data: []byte("b")},
		{ID: "file-a", Data: []byte("a")},
		{ID: "file-b", Data: []byte("b")},
	}
}

func TestReferencesMixedMedia(t *testing.T) {
	image := `{"type":"input_image","file_id":"file-img"}`
	body := strings.Replace(mixedRequest, `{"type":"input_text","text":"versus"}`, image+","+image, 1)
	ids, images, matched, err := References([]byte(body))
	if !matched || err != nil || !slices.Equal(ids, []string{"file-b", "file-a"}) || !slices.Equal(images, []string{"file-img"}) {
		t.Fatalf("ids=%v images=%v matched=%t err=%v", ids, images, matched, err)
	}
	if _, err := RewriteReferenceFileID([]byte(body), "file-b", "file-upstream"); err == nil {
		t.Fatal("single-file relay must not replace multiple distinct videos")
	}

	files := mixedFiles()
	ctx := WithFiles(t.Context(), files)
	files[0].ID = "mutated"
	got := Files(ctx)
	if len(got) != 2 || got[1].ID != "file-a" || FileName(ctx) != "b.mp4" || string(File(ctx)) != "b" || FileID(ctx) != "file-b" {
		t.Fatalf("wrong staged file order: %+v", got)
	}
	viewer := new(multiViewer)
	if _, err := runVideoFixture(ctx, []byte(body), viewer, func([]byte) ([]byte, error) {
		t.Fatal("unresolved image file ID reached inference")
		return nil, nil
	}); err == nil || len(viewer.uploads) != 0 {
		t.Fatalf("unresolved image file ID: err=%v uploads=%v", err, viewer.uploads)
	}
}

func TestReferencesMixedInvalid(t *testing.T) {
	add := func(part string) string {
		return strings.Replace(requestBody, `{"type":"input_text"`, part+`,{"type":"input_text"`, 1)
	}
	video := func(id string) string {
		return fmt.Sprintf(`{"type":"input_video_reference","execution":"server","file_id":%q}`, id)
	}
	image := `{"type":"input_image","image_url":"http://example.org/i"}`
	valid := add(strings.TrimSuffix(strings.Repeat(image+",", MaxImageReferences), ","))
	if _, _, matched, err := References([]byte(valid)); !matched || err != nil {
		t.Fatalf("valid at image limit: %v", err)
	}
	for name, part := range map[string]string{
		"too many images":       strings.TrimSuffix(strings.Repeat(image+",", MaxImageReferences+1), ","),
		"too many videos":       strings.Join([]string{video("a"), video("b"), video("c")}, ","),
		"conflicting media":     `{"type":"input_image","file_id":"file-control"}`,
		"mixed image sources":   `{"type":"input_image","file_id":"i","image_url":"https://example.org/i"}`,
		"missing image":         `{"type":"input_image"}`,
		"duplicate escaped key": `{"type":"input_image","file_id":"i","\u0066ile_id":"j"}`,
		"bare file":             `{"type":"input_image","image_url":"file:///abc"}`,
		"bad URL":               `{"type":"input_image","image_url":"https:///abc"}`,
		"unsupported image":     `{"type":"input_image","image_url":"data:image/gif;base64,QQ=="}`,
		"bad data":              `{"type":"input_image","image_url":"data:image/jpeg;base64,???="}`,
		"not an id":             `{"type":"input_video_reference","execution":"server","file_id":42}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, matched, err := References([]byte(add(part))); !matched || err == nil {
				t.Fatalf("matched=%v err=%v", matched, err)
			}
		})
	}
}

type multiViewer struct {
	uploads, views []string
	budgets        []int
	failUpload     int
	emptyRead      int
}

func (v *multiViewer) Upload(_ context.Context, data []byte, _ string) (string, error) {
	v.uploads = append(v.uploads, string(data))
	if len(v.uploads) == v.failUpload {
		return "", NewPreUploadStatusError(http.StatusTooManyRequests, nil, []byte("upload refused"))
	}
	return "sediment://file_" + string(data), nil
}

func (v *multiViewer) View(ctx context.Context, ref string, _, _, _ float64) ([]string, error) {
	v.views = append(v.views, ref)
	v.budgets = append(v.budgets, frameByteBudgetFromContext(ctx))
	if len(v.views) == v.emptyRead {
		return nil, ErrNoVideoFrames
	}
	return []string{"data:image/jpeg;base64,Zg=="}, nil
}

func indexedRead(index, call int) []byte {
	s := strings.Replace(callBody, `{\"start\"`, fmt.Sprintf(`{\"video_index\":%d,\"start\"`, index), 1)
	return []byte(strings.Replace(s, "call_1", fmt.Sprintf("call_%d", call), 1))
}

func TestVideoMixedReadAllAndReplay(t *testing.T) {
	files := append(mixedFiles(), StagedFile{ID: "file-c", Data: []byte("c")})
	body := strings.Replace(mixedRequest, `"file_id":"file-b","execution":"server"},
			{"type":"input_image"`, `"file_id":"file-b","execution":"server"},
			{"type":"input_video_reference","file_id":"file-c","execution":"server"},
			{"type":"input_image"`, 1)
	ctx := WithFiles(t.Context(), files)
	checked := 0
	ctx = WithFrameModerator(ctx, func(_ context.Context, frames []string) error {
		checked++
		if len(frames) != 1 || frames[0] != "data:image/jpeg;base64,Zg==" {
			t.Fatal("unexpected moderation payload")
		}
		return nil
	})
	v := new(multiViewer)
	round := 0
	order := []int{2, 3, 1, 2}
	allowed := []string{"[1,2,3]", "[1,3]", "[1]", "[1,2,3]", "[1,2,3]"}
	out, err := runVideoFixture(ctx, []byte(body), v, func(payload []byte) ([]byte, error) {
		req := ojson.ParseBytes(payload)
		if strings.Contains(string(payload), "file-") || strings.Contains(string(payload), "sediment:") ||
			req.Get("input.1.content.0.detail").String() != "high" || !strings.Contains(req.Get("input.2.content.0.text").String(), "video_index=1") ||
			req.Get("tools.0.parameters.properties.video_index.enum").Raw != allowed[round] || req.Get("tools.0.parameters.required.3").String() != "video_index" {
			t.Fatalf("unexpected round %d: %s", round, payload)
		}
		if round < 3 && req.Get("tool_choice.name").String() != "video_read" ||
			round == 3 && req.Get("tool_choice").String() != "auto" ||
			round == 4 && req.Get("tool_choice").String() != "none" {
			t.Fatalf("wrong tool choice on round %d: %s", round, req.Get("tool_choice").Raw)
		}
		if round > 0 {
			input := req.Get("input").Array()
			if !strings.HasPrefix(input[len(input)-2].Get("output").String(), fmt.Sprintf("Video %d:", order[round-1])) {
				t.Fatalf("wrong frame attribution: %s", payload)
			}
		}
		round++
		if round <= len(order) {
			return indexedRead(order[round-1], round), nil
		}
		return []byte(answerBody), nil
	})
	if err != nil || round != 5 || checked != 4 || !slices.Equal(v.uploads, []string{"b", "a", "c"}) {
		t.Fatalf("err=%v round=%d checks=%d uploads=%v", err, round, checked, v.uploads)
	}
	result := ojson.ParseBytes(out)
	if result.Get("output.#").Int() != 5 || result.Get("usage.total_tokens").Int() != 157 || strings.Contains(string(out), "base64") {
		t.Fatalf("bad aggregate: %s", out)
	}
	for i, index := range order {
		id := []string{"b", "a", "c"}[index-1]
		read := result.Get(fmt.Sprintf("output.%d", i))
		if read.Get("file_id").String() != "file-"+id || read.Get("video_index").Int() != int64(index) ||
			v.views[i] != "sediment://file_"+id || v.budgets[i] != DefaultMaxTurnFrameBytes-i*len("data:image/jpeg;base64,Zg==") {
			t.Fatalf("read %d = %s views=%v budgets=%v", i, read.Raw, v.views, v.budgets)
		}
	}
}

func TestVideoMixedMustReadEach(t *testing.T) {
	for _, tc := range []struct {
		name      string
		second    []byte
		emptyRead int
	}{
		{"premature answer", []byte(answerBody), 0},
		{"invalid index", indexedRead(3, 2), 0},
		{"omitted index", []byte(callBody), 0},
		{"duplicate before all read", indexedRead(1, 2), 0},
		{"no frames for second clip", indexedRead(2, 2), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := &multiViewer{emptyRead: tc.emptyRead}
			calls := 0
			out, err := runVideoFixture(WithFiles(t.Context(), mixedFiles()), []byte(mixedRequest), v, func([]byte) ([]byte, error) {
				calls++
				if calls == 1 {
					return indexedRead(1, 1), nil
				}
				if calls == 2 {
					return tc.second, nil
				}
				return []byte(answerBody), nil
			})
			if status, ok := errors.AsType[UpstreamStatusError](err); !ok || status.BeforeUpload() || status.StatusCode() != 502 || calls != 2 || out != nil {
				t.Fatalf("out=%s err=%v calls=%d", out, err, calls)
			}
		})
	}
}

func TestVideoMixedRejectsAlteredInputsBeforeUpload(t *testing.T) {
	ctx := WithFiles(t.Context(), mixedFiles())
	v := new(multiViewer)
	_, err := Run(ctx, []byte(mixedRequest), v, func(payload []byte, turn *Turn) ([]byte, error) {
		doc := ojson.NewDoc(payload)
		if err := doc.Set("input.1.content.0.image_url", "https://example.org/replaced"); err != nil {
			t.Fatal(err)
		}
		return nil, turn.Prepare(ctx, doc.Bytes())
	})
	if _, ok := errors.AsType[TurnError](err); !ok || len(v.uploads) != 0 {
		t.Fatalf("err=%v uploads=%v", err, v.uploads)
	}
}

func TestVideoMixedPartialUploadStopsFailover(t *testing.T) {
	for _, fail := range []int{1, 2} {
		v := &multiViewer{failUpload: fail}
		_, err := runVideoFixture(WithFiles(t.Context(), mixedFiles()), []byte(mixedRequest), v, func([]byte) ([]byte, error) {
			t.Fatal("inference started despite upload failure")
			return nil, nil
		})
		status, ok := errors.AsType[UpstreamStatusError](err)
		if !ok || status.BeforeUpload() != (fail == 1) || status.StatusCode() != 429 || len(v.uploads) != fail || fail == 2 && len(status.ResponseBody()) != 0 {
			t.Fatalf("failed clip=%d err=%#v uploads=%v", fail, err, v.uploads)
		}
	}
}
