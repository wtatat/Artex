package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/llm"
)

// captchaTestPNG builds a w×h PNG with a distinct left-half / right-half colour so
// crop tests can prove they cut the right region, not just the right size.
func captchaTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{R: 255, A: 255}
			if x >= w/2 {
				c = color.RGBA{G: 255, A: 255}
			}
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode fixture: %v", err)
	}
	return buf.Bytes()
}

func TestCaptchaCleanAnswer(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"plain", "A7B9", "A7B9"},
		{"surrounding spaces", "  A7B9\n", "A7B9"},
		{"code fence", "```\nA7B9\n```", "A7B9"},
		{"inline fence", "`A7B9`", "A7B9"},
		{"double quotes", "\"A7B9\"", "A7B9"},
		{"guillemets", "«A7B9»", "A7B9"},
		{"answer prefix", "Ответ: A7B9", "A7B9"},
		{"code prefix case", "CODE: A7B9", "A7B9"},
		{"first line wins", "A7B9\n(это код с картинки)", "A7B9"},
		{"leading empty lines", "\n\n  A7B9", "A7B9"},
		{"reserved token kept", "NO_TEXT", "NO_TEXT"},
	}
	for _, c := range cases {
		if got := captchaCleanAnswer(c.in); got != c.want {
			t.Errorf("%s: captchaCleanAnswer(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

func TestCompactCaptcha(t *testing.T) {
	if got := compactCaptcha(" A 7 B\t9 \n"); got != "A7B9" {
		t.Fatalf("compactCaptcha = %q, want A7B9", got)
	}
	if got := compactCaptcha("  "); got != "" {
		t.Fatalf("compactCaptcha(blank) = %q, want empty", got)
	}
}

func TestSniffImageMediaType(t *testing.T) {
	pngBytes := captchaTestPNG(t, 8, 8)
	if got := sniffImageMediaType(pngBytes); got != "image/png" {
		t.Fatalf("png sniff = %q", got)
	}
	jpegHeader := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F'}
	if got := sniffImageMediaType(jpegHeader); got != "image/jpeg" {
		t.Fatalf("jpeg sniff = %q", got)
	}
	webpHeader := append([]byte("RIFF\x00\x00\x00\x00WEBP"), []byte("VP8 ")...)
	if got := sniffImageMediaType(webpHeader); got != "image/webp" {
		t.Fatalf("webp sniff = %q", got)
	}
	if got := sniffImageMediaType([]byte("<html>not an image</html>")); got != "" {
		t.Fatalf("html sniff = %q, want empty", got)
	}
	if got := sniffImageMediaType(nil); got != "" {
		t.Fatalf("nil sniff = %q, want empty", got)
	}
}

func TestCropCaptchaImage(t *testing.T) {
	src := captchaTestPNG(t, 100, 50)
	out, err := cropCaptchaImage(src, captchaCrop{X: 60, Y: 10, Width: 20, Height: 10})
	if err != nil {
		t.Fatalf("crop: %v", err)
	}
	img, _, err := image.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decode cropped: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 20 || b.Dy() != 10 {
		t.Fatalf("cropped size = %dx%d, want 20x10", b.Dx(), b.Dy())
	}
	// x=60 is in the right (green) half of the fixture.
	r, g, _, _ := img.At(0, 0).RGBA()
	if g <= r {
		t.Fatalf("cropped pixel rgb = %d,%d — crop took the wrong region", r>>8, g>>8)
	}
}

func TestCropCaptchaImageClampsAndRejects(t *testing.T) {
	src := captchaTestPNG(t, 40, 20)
	// Overhanging rectangle is clamped to the image instead of failing.
	out, err := cropCaptchaImage(src, captchaCrop{X: 30, Y: 15, Width: 100, Height: 100})
	if err != nil {
		t.Fatalf("clamped crop: %v", err)
	}
	img, _, err := image.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decode clamped crop: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 10 || b.Dy() != 5 {
		t.Fatalf("clamped size = %dx%d, want 10x5", b.Dx(), b.Dy())
	}
	if _, err := cropCaptchaImage(src, captchaCrop{X: 0, Y: 0, Width: 0, Height: 10}); err == nil {
		t.Fatal("zero width must be rejected")
	}
	if _, err := cropCaptchaImage([]byte("not an image"), captchaCrop{X: 0, Y: 0, Width: 5, Height: 5}); err == nil {
		t.Fatal("undecodable input must be rejected")
	}
	if _, err := cropCaptchaImage(src, captchaCrop{X: 500, Y: 500, Width: 10, Height: 10}); err == nil {
		t.Fatal("rectangle fully outside the image must be rejected")
	}
}

func TestCaptchaExplainError(t *testing.T) {
	plain := errors.New("connection reset by peer")
	if got := captchaExplainError(plain); got != plain.Error() {
		t.Fatalf("unrelated error was rewritten: %q", got)
	}
	vision := errors.New(`400 invalid_request_error: image is not supported by this model`)
	got := captchaExplainError(vision)
	if !strings.Contains(got, "не умеет работать с изображениями") {
		t.Fatalf("vision error not explained: %q", got)
	}
}

func TestCaptchaLogURL(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", "-"},
		{"https://example.com/captcha?id=1&token=secret", "example.com"},
		{"http://10.0.0.5:8080/login", "10.0.0.5:8080"},
		{"not a url", "not a url"},
	}
	for _, c := range cases {
		if got := captchaLogURL(c.in); got != c.want {
			t.Errorf("captchaLogURL(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCaptchaUserPromptIncludesHint(t *testing.T) {
	if got := captchaUserPrompt("4 цифры"); !strings.Contains(got, "4 цифры") {
		t.Fatalf("hint missing from prompt: %q", got)
	}
	if got := captchaUserPrompt("  "); strings.Contains(got, "Что известно") {
		t.Fatalf("blank hint must not add a hint line: %q", got)
	}
}

// captchaFakeProvider records the request and returns a canned reply, standing in
// for a multimodal endpoint so the recognition contract is tested without a DB.
type captchaFakeProvider struct {
	reply string
	stop  string
	err   error
	got   llm.CompletionRequest
	calls int
}

func (p *captchaFakeProvider) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(func(llm.StreamEvent, error) bool) {}
}

func (p *captchaFakeProvider) Complete(_ context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	p.calls++
	p.got = req
	if p.err != nil {
		return llm.Message{}, "", llm.Usage{}, p.err
	}
	return llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.ContentBlock{llm.TextBlock(p.reply)},
	}, p.stop, llm.Usage{InputTokens: 11, OutputTokens: 3}, nil
}

func TestCaptchaRecognizeSendsImageAndCleansAnswer(t *testing.T) {
	pngBytes := captchaTestPNG(t, 12, 6)
	prov := &captchaFakeProvider{reply: "```\nA7B9\n```", stop: "end_turn"}
	out, err := captchaRecognize(context.Background(), prov, "тестовый профиль", pngBytes, "image/png", "4 символа")
	if err != nil {
		t.Fatalf("recognize: %v", err)
	}
	if out["text"] != "A7B9" || out["compact"] != "A7B9" {
		t.Fatalf("unexpected payload: %#v", out)
	}
	if out["output_tokens"] != 3 || out["input_tokens"] != 11 {
		t.Fatalf("usage not reported: %#v", out)
	}
	if out["profile"] != "тестовый профиль" || out["media_type"] != "image/png" {
		t.Fatalf("metadata not reported: %#v", out)
	}

	req := prov.got
	if len(req.System) == 0 || !strings.Contains(req.System[0], "OCR") {
		t.Fatalf("system prompt missing: %#v", req.System)
	}
	if len(req.Messages) != 1 || req.Messages[0].Role != llm.RoleUser {
		t.Fatalf("unexpected messages: %#v", req.Messages)
	}
	var imageBlock *llm.ContentBlock
	var textBlock *llm.ContentBlock
	for i := range req.Messages[0].Content {
		switch req.Messages[0].Content[i].Type {
		case llm.BlockImage:
			imageBlock = &req.Messages[0].Content[i]
		case llm.BlockText:
			textBlock = &req.Messages[0].Content[i]
		}
	}
	if imageBlock == nil || imageBlock.Source == nil {
		t.Fatalf("image block missing from the request: %#v", req.Messages[0].Content)
	}
	if imageBlock.Source.MediaType != "image/png" || imageBlock.Source.Data == "" {
		t.Fatalf("image source malformed: %#v", imageBlock.Source)
	}
	if textBlock == nil || !strings.Contains(textBlock.Text, "4 символа") {
		t.Fatalf("hint not sent with the image: %#v", textBlock)
	}
	if req.MaxTokens != captchaMaxTokens {
		t.Fatalf("max tokens = %d, want %d", req.MaxTokens, captchaMaxTokens)
	}
}

func TestCaptchaRecognizeFailureModes(t *testing.T) {
	pngBytes := captchaTestPNG(t, 8, 8)
	cases := []struct {
		name string
		prov *captchaFakeProvider
		want string
	}{
		{"no text", &captchaFakeProvider{reply: "NO_TEXT", stop: "end_turn"}, "не найдено текста"},
		{"unreadable", &captchaFakeProvider{reply: " Unreadable ", stop: "end_turn"}, "неразборчив"},
		{"empty answer", &captchaFakeProvider{reply: "  ", stop: "end_turn"}, "пустой ответ"},
		{"truncated answer", &captchaFakeProvider{reply: "", stop: "length"}, "лимиту вывода"},
		{"text-only model", &captchaFakeProvider{err: errors.New("400 image is not supported by this model")}, "не умеет работать с изображениями"},
	}
	for _, c := range cases {
		_, err := captchaRecognize(context.Background(), c.prov, "p", pngBytes, "image/png", "")
		if err == nil {
			t.Errorf("%s: expected an error", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %q does not mention %q", c.name, err.Error(), c.want)
		}
		if c.prov.calls != 1 {
			t.Errorf("%s: provider called %d times, want 1", c.name, c.prov.calls)
		}
	}
}

// TestCaptchaRecognizeOverOpenAIWire drives the real OpenAI-wire adapter against a
// local mock endpoint: it proves the PNG actually goes out as an image_url data URL
// and that the answer is parsed back. The unit tests above use a fake provider and
// would not catch a broken image payload.
func TestCaptchaRecognizeOverOpenAIWire(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"1","object":"chat.completion","created":0,"model":"vision-fixture","choices":[{"index":0,"message":{"role":"assistant","content":"A7B9"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`)
	}))
	defer srv.Close()

	prov, err := llm.NewProvider(llm.Config{
		Format:     llm.FormatOpenAI,
		BaseURL:    srv.URL,
		APIKey:     "test-key",
		Model:      "vision-fixture",
		MaxRetries: -1,
	})
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	out, err := captchaRecognize(context.Background(), prov, "mock", captchaTestPNG(t, 10, 10), "image/png", "цифры")
	if err != nil {
		t.Fatalf("recognize over the wire: %v", err)
	}
	if out["text"] != "A7B9" {
		t.Fatalf("text = %v, want A7B9", out["text"])
	}
	if gotBody["model"] != "vision-fixture" {
		t.Fatalf("model not sent: %#v", gotBody["model"])
	}
	encoded, _ := json.Marshal(gotBody)
	if !bytes.Contains(encoded, []byte("data:image/png;base64,")) {
		t.Fatalf("image was not sent as a data URL: %s", encoded)
	}
}