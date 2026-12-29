package openaivideo

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/jpeg"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestVideoReadImageLeaseAndExpansion(t *testing.T) {
	s := NewStore()
	defer s.Stop()
	owner, ok := alice.owner()
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewGray(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	video := uploadOK(t, s, alice, mp4Fixtures(t)["faststart"])
	img := uploadOK(t, s, alice, jpg.Bytes())
	webp, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	if err != nil {
		t.Fatal(err)
	}
	web := uploadOK(t, s, alice, webp)
	body := []byte(`{"input":[{"role":"user","content":[{"type":"input_text","text":"产品图"},{"type":"input_image","file_id":"` + img + `","detail":"high"},{"type":"input_image","file_id":"` + web + `"}]}]}`)
	for _, limit := range []int64{1, DefaultMaxWorkingBytes} {
		s.maxWorking = limit
		files, b, release, err := s.AcquireMedia(owner, ok, body, []string{video}, []string{img, web})
		if limit == 1 {
			if err == nil || release != nil || s.WorkingUsed() != 0 {
				t.Fatal("memory admission leaked leases")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		parts := gjson.GetBytes(b, "input.0.content").Array()
		if len(files) != 1 || len(parts) != 3 || parts[1].Get("detail").String() != "high" || parts[1].Get("image_url").String() != "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(jpg.Bytes()) || !strings.HasPrefix(parts[2].Get("image_url").String(), "data:image/webp;base64,") || bytes.Contains(b, []byte("file_id")) || s.WorkingUsed() != int64(len(b)) {
			t.Fatal("invalid expansion or working lease")
		}
		release()
		release()
	}
	if _, _, _, err := s.AcquireMedia(owner, ok, body, []string{video}, []string{img, "file-missing"}); !errors.Is(err, ErrImageNotFound) {
		t.Fatal(err)
	}
	if s.WorkingUsed() != 0 {
		t.Fatal("working lease leak")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, entry := range s.files {
		if entry.refs != 0 {
			t.Fatal("file lease leak")
		}
	}
}
