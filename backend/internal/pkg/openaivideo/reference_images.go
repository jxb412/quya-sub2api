package openaivideo

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image/jpeg"
	"image/png"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"golang.org/x/image/webp"
)

var (
	ErrMediaNotFound     = errors.New("Video file not found")
	ErrImageNotFound     = errors.New("Image file not found")
	ErrImageBodyTooLarge = errors.New("video_read JSON with inline images must fit in 4 MiB; resize the images or use image URLs")
	errInvalidImage      = errors.New("expected a valid JPEG, PNG or WebP image matching its media type")
)

// Do not trust a filename or a multipart Content-Type. The staging store
// contains only validated MP4s and reference images.
func referenceImageMIME(data []byte) string {
	switch mime := http.DetectContentType(data); mime {
	case "image/jpeg", "image/png", "image/webp":
		return mime
	}
	return ""
}

// Only parse the headers here; never allocate decoded pixel buffers in the gateway.
func validReferenceImage(data []byte, mime string) bool {
	const maxPixels = 4096 * 4096
	decode := jpeg.DecodeConfig
	switch mime {
	case "image/png":
		decode = png.DecodeConfig
	case "image/webp":
		decode = webp.DecodeConfig
	case "image/jpeg":
	default:
		return false
	}
	cfg, err := decode(bytes.NewReader(data))
	return err == nil && cfg.Width > 0 && cfg.Height > 0 && cfg.Height <= maxPixels/cfg.Width
}

// AcquireMedia pins every distinct reference for the authenticated owner. On
// failure even a partial set of leases is released before returning.
func (s *Store) AcquireMedia(owner OwnerHash, ok bool, body []byte, videoIDs, imageIDs []string) ([]StagedFile, []byte, func(), error) {
	var release []func()
	releaseAll := func() {
		for _, fn := range release {
			fn()
		}
	}
	complete := false
	defer func() {
		if !complete {
			releaseAll()
		}
	}()
	files := make([]StagedFile, 0, len(videoIDs))
	for _, id := range videoIDs {
		data, name, done, found := s.AcquireWithFilename(owner, ok, id)
		if !found {
			return nil, nil, nil, ErrMediaNotFound
		}
		release = append(release, done)
		if referenceImageMIME(data) != "" {
			return nil, nil, nil, errors.New("input_video_reference requires an uploaded MP4")
		}
		files = append(files, StagedFile{ID: id, Filename: name, Data: data})
	}
	images := make(map[string][]byte, len(imageIDs))
	for _, id := range imageIDs {
		data, done, found := s.Acquire(owner, ok, id)
		if !found {
			return nil, nil, nil, ErrImageNotFound
		}
		release = append(release, done)
		if referenceImageMIME(data) == "" {
			return nil, nil, nil, errors.New("input_image requires an uploaded JPEG, PNG or WebP image")
		}
		images[id] = data
	}
	// Account for expansion before admission. A tiny JSON referencing large
	// saved images must not create unlimited copies while waiting for slots.
	var budget *WorkingLease
	if len(images) > 0 {
		budget = s.NewWorkingLease()
		if err := budget.SetTransformBytes(4 * MaxVideoRequestBodyBytes); err != nil {
			return nil, nil, nil, err
		}
		release = append(release, budget.ReleaseAll)
	}
	resolved, err := resolveReferenceImages(body, images)
	if err != nil {
		return nil, nil, nil, err
	}
	if budget != nil {
		_ = budget.SetTransformBytes(int64(len(resolved)))
	}
	complete = true
	return files, resolved, releaseAll, nil
}

// Expand local IDs once before moderation and billing. Rebuild only the image
// parts: unrelated JSON (including numbers and ordered content) is byte-preserved.
func resolveReferenceImages(body []byte, images map[string][]byte) ([]byte, error) {
	var out []byte
	pos := 0
	remaining := MaxVideoRequestBodyBytes - len(body)
	for _, msg := range gjson.GetBytes(body, "input").Array() {
		for _, part := range msg.Get("content").Array() {
			if part.Get("type").String() != "input_image" {
				continue
			}
			id := part.Get("file_id").String()
			if id == "" {
				url := part.Get("image_url").String()
				if len(url) >= len("data:") && strings.EqualFold(url[:len("data:")], "data:") {
					header, raw, ok := strings.Cut(url, ",")
					if !ok {
						return nil, errInvalidImage
					}
					data, err := base64.StdEncoding.DecodeString(raw)
					mime := referenceImageMIME(data)
					if err != nil || !strings.EqualFold(header, "data:"+mime+";base64") || !validReferenceImage(data, mime) {
						return nil, errInvalidImage
					}
				}
				continue
			}
			data, ok := images[id]
			if !ok {
				return nil, ErrImageNotFound
			}
			prefix := "data:" + referenceImageMIME(data) + ";base64,"
			if len(prefix)+base64.StdEncoding.EncodedLen(len(data)) > remaining+len(part.Raw) {
				return nil, ErrImageBodyTooLarge
			}
			raw, err := sjson.Delete(part.Raw, "file_id")
			if err != nil {
				return nil, errInvalidImage
			}
			raw, err = sjson.Set(raw, "image_url", prefix+base64.StdEncoding.EncodeToString(data))
			if err != nil || part.Index < pos || part.Index+len(part.Raw) > len(body) {
				return nil, errInvalidImage
			}
			remaining -= len(raw) - len(part.Raw)
			if remaining < 0 {
				return nil, ErrImageBodyTooLarge
			}
			out = append(out, body[pos:part.Index]...)
			out = append(out, raw...)
			pos = part.Index + len(part.Raw)
		}
	}
	if pos == 0 {
		return body, nil
	}
	return append(out, body[pos:]...), nil
}
