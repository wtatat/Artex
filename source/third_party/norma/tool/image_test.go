package tool

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/llm"
)

// writeImage writes a small PNG fixture into dir and returns its path.
func writeImage(t *testing.T, dir string, w, h int) (string, []byte) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 8), G: uint8(y * 8), B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode fixture: %v", err)
	}
	path := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return path, buf.Bytes()
}

func callRead(t *testing.T, dir, path string, vision bool) Result {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"file_path": path})
	res, err := NewRead().Call(context.Background(), raw, &ToolContext{WorkingDir: dir, MaxOutputChars: 30000, Vision: vision})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	return res
}

// A vision-capable model must receive the picture itself — not a description of
// it. This is the bug that made vision models fall back to OCR: Read answered
// "[binary file … not shown]" and never attached the image.
func TestReadImageWithVisionAttachesPicture(t *testing.T) {
	dir := t.TempDir()
	path, raw := writeImage(t, dir, 24, 16)

	res := callRead(t, dir, path, true)
	if res.IsError {
		t.Fatalf("unexpected error result: %s", res.Flatten())
	}
	var imageBlock *llm.ContentBlock
	var header string
	for i := range res.Content {
		switch res.Content[i].Type {
		case llm.BlockImage:
			imageBlock = &res.Content[i]
		case llm.BlockText:
			header = res.Content[i].Text
		}
	}
	if imageBlock == nil || imageBlock.Source == nil {
		t.Fatalf("image block missing: %#v", res.Content)
	}
	if imageBlock.Source.Type != "base64" || imageBlock.Source.MediaType != "image/png" {
		t.Fatalf("image source malformed: %#v", imageBlock.Source)
	}
	decoded, err := base64.StdEncoding.DecodeString(imageBlock.Source.Data)
	if err != nil {
		t.Fatalf("image base64: %v", err)
	}
	if !bytes.Equal(decoded, raw) {
		t.Fatalf("image bytes differ from the file on disk (%d vs %d bytes)", len(decoded), len(raw))
	}
	if !strings.Contains(header, "image/png") || !strings.Contains(header, "24×16 px") {
		t.Fatalf("header lacks format/dimensions: %q", header)
	}
}

// A text-only profile must not receive an image the endpoint would reject: the
// answer stays text, but it says why and which tool can still read the picture.
func TestReadImageWithoutVisionStaysText(t *testing.T) {
	dir := t.TempDir()
	path, _ := writeImage(t, dir, 8, 8)

	res := callRead(t, dir, path, false)
	for _, b := range res.Content {
		if b.Type == llm.BlockImage {
			t.Fatalf("text-only profile got an image block")
		}
	}
	text := res.Flatten()
	if !strings.Contains(text, "captcha_solve") {
		t.Fatalf("placeholder does not point at the OCR tool: %q", text)
	}
	if !strings.Contains(text, "image/png") {
		t.Fatalf("placeholder does not identify the file: %q", text)
	}
}

func TestReadImageOverLimitStaysText(t *testing.T) {
	data := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 64))
	res := readImageResult(&ToolContext{Vision: true}, "big.png", "image/png", data, 10)
	for _, b := range res.Content {
		if b.Type == llm.BlockImage {
			t.Fatalf("oversized image was attached anyway")
		}
	}
	if text := res.Flatten(); !strings.Contains(text, "Слишком большое") || !strings.Contains(text, "crop") {
		t.Fatalf("oversize message is not actionable: %q", text)
	}
}

// Non-image binaries keep the old placeholder: an appending read of a .zip must
// not become an image attempt.
func TestReadNonImageBinaryUnchanged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "blob.bin")
	if err := os.WriteFile(path, []byte("PK\x03\x04\x00\x00binary"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := callRead(t, dir, path, true)
	for _, b := range res.Content {
		if b.Type == llm.BlockImage {
			t.Fatalf("non-image binary was attached as an image")
		}
	}
	if text := res.Flatten(); !strings.Contains(text, "binary file") {
		t.Fatalf("binary placeholder changed: %q", text)
	}
}

func TestImageMediaTypeSniffing(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"png", []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0, 0}, "image/png"},
		{"jpeg", []byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 0}, "image/jpeg"},
		{"gif87", []byte("GIF87a\x00\x00"), "image/gif"},
		{"gif89", []byte("GIF89a\x00\x00"), "image/gif"},
		{"webp", append([]byte("RIFF\x00\x00\x00\x00WEBP"), []byte("VP8 ")...), "image/webp"},
		{"text", []byte("just text, renamed .png"), ""},
		{"zip", []byte("PK\x03\x04"), ""},
		{"empty", nil, ""},
	}
	for _, c := range cases {
		if got := imageMediaType(c.data); got != c.want {
			t.Errorf("%s: imageMediaType = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestImagePixels(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 7, 5))); err != nil {
		t.Fatal(err)
	}
	w, h, ok := imagePixels(buf.Bytes())
	if !ok || w != 7 || h != 5 {
		t.Fatalf("imagePixels = %d,%d,%v; want 7,5,true", w, h, ok)
	}
	if _, _, ok := imagePixels([]byte("nope")); ok {
		t.Fatalf("garbage reported valid dimensions")
	}
}
