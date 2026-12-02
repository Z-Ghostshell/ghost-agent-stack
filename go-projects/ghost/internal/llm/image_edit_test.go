package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestComposeImageEditPrompt(t *testing.T) {
	with := composeImageEditPrompt("fix the sky", true)
	if !strings.Contains(with, "user markup") {
		t.Fatalf("annotated prompt missing markup guidance: %q", with)
	}
	if !strings.Contains(with, "fix the sky") {
		t.Fatalf("annotated prompt missing user text: %q", with)
	}

	without := composeImageEditPrompt("fix the sky", false)
	if strings.Contains(without, "markup") || strings.Contains(without, "annotation") {
		t.Fatalf("clean prompt should not mention markup: %q", without)
	}
	if !strings.Contains(without, "fix the sky") {
		t.Fatalf("clean prompt missing user text: %q", without)
	}
}

func TestGptImage2SizeFromDims(t *testing.T) {
	cases := []struct {
		w, h   int
		wantAR float64 // width/height approx
	}{
		{1024, 1024, 1},
		{1920, 1080, 16.0 / 9.0},
		{1080, 1920, 9.0 / 16.0},
		{4000, 3000, 4.0 / 3.0},
		{100, 100, 1}, // upscaled to meet min pixels
	}
	for _, tc := range cases {
		size := gptImage2SizeFromDims(tc.w, tc.h)
		var gw, gh int
		if _, err := fmt.Sscanf(size, "%dx%d", &gw, &gh); err != nil {
			t.Fatalf("parse %q: %v", size, err)
		}
		if gw%16 != 0 || gh%16 != 0 {
			t.Fatalf("%s not multiple of 16", size)
		}
		if gw*gh < gptImage2MinPixels {
			t.Fatalf("%s below min pixels", size)
		}
		if math.Max(float64(gw), float64(gh)) > float64(gptImage2MaxEdgeHard) {
			t.Fatalf("%s exceeds hard max edge", size)
		}
		gotAR := float64(gw) / float64(gh)
		if math.Abs(gotAR-tc.wantAR)/tc.wantAR > 0.05 {
			t.Fatalf("%dx%d → %s ar=%v want~%v", tc.w, tc.h, size, gotAR, tc.wantAR)
		}
	}
}

func TestGptImage2SizeFromAspectRatio(t *testing.T) {
	cases := []struct {
		ar     string
		wantAR float64
	}{
		{"16:9", 16.0 / 9.0},
		{"1:1", 1},
		{"9:16", 9.0 / 16.0},
		{"4:3", 4.0 / 3.0},
		{"3:4", 3.0 / 4.0},
	}
	for _, tc := range cases {
		size, ok := gptImage2SizeFromAspectRatio(tc.ar)
		if !ok {
			t.Fatalf("%s: expected ok", tc.ar)
		}
		var gw, gh int
		if _, err := fmt.Sscanf(size, "%dx%d", &gw, &gh); err != nil {
			t.Fatalf("parse %q: %v", size, err)
		}
		gotAR := float64(gw) / float64(gh)
		if math.Abs(gotAR-tc.wantAR)/tc.wantAR > 0.05 {
			t.Fatalf("%s → %s ar=%v want~%v", tc.ar, size, gotAR, tc.wantAR)
		}
	}
	if _, ok := gptImage2SizeFromAspectRatio("auto"); ok {
		t.Fatal("auto should not produce a fixed size")
	}
	if _, ok := gptImage2SizeFromAspectRatio("21:9"); ok {
		t.Fatal("unsupported ratio should fail")
	}
}

func TestNormalizeImageEditAspectRatio(t *testing.T) {
	ar, ok := NormalizeImageEditAspectRatio("")
	if !ok || ar != "auto" {
		t.Fatalf("empty → %q ok=%v", ar, ok)
	}
	ar, ok = NormalizeImageEditAspectRatio(" Auto ")
	if !ok || ar != "auto" {
		t.Fatalf("Auto → %q ok=%v", ar, ok)
	}
	ar, ok = NormalizeImageEditAspectRatio("16:9")
	if !ok || ar != "16:9" {
		t.Fatalf("16:9 → %q ok=%v", ar, ok)
	}
	if _, ok := NormalizeImageEditAspectRatio("2:1"); ok {
		t.Fatal("2:1 should be rejected")
	}
}

func TestSmartEditImage(t *testing.T) {
	const wantB64 = "RURJVEVE"
	var gotPrompt, gotSize string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/images/edits" {
			t.Fatalf("path = %q", r.URL.Path)
		}
		if r.Method != http.MethodPost {
			t.Fatalf("method = %q", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Fatalf("auth = %q", got)
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatal(err)
		}
		if r.FormValue("model") != "gpt-image-2" {
			t.Fatalf("model = %q", r.FormValue("model"))
		}
		gotSize = r.FormValue("size")
		if r.FormValue("quality") != "medium" {
			t.Fatalf("quality = %q", r.FormValue("quality"))
		}
		if r.FormValue("response_format") != "" {
			t.Fatal("response_format should not be set for gpt-image")
		}
		gotPrompt = r.FormValue("prompt")
		file, hdr, err := r.FormFile("image")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = file.Close() }()
		if ct := hdr.Header.Get("Content-Type"); ct != "image/png" {
			t.Fatalf("image part Content-Type = %q, want image/png", ct)
		}
		raw, _ := io.ReadAll(file)
		if len(raw) == 0 {
			t.Fatal("empty file")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{
				{"b64_json": wantB64, "revised_prompt": "made it nicer"},
			},
		})
	}))
	defer srv.Close()

	clearRouterEnv(t)
	t.Setenv("LLM_ROUTER_BASE_URL", srv.URL)
	t.Setenv("LLM_ROUTER_API_KEY", "test-key")
	t.Setenv("GIS_IMAGE_EDIT_MODEL", "")

	pngBytes, err := encodeTestPNG(320, 180)
	if err != nil {
		t.Fatal(err)
	}

	out, err := SmartEditImage(context.Background(), types.ImagePart{
		Data:     base64.StdEncoding.EncodeToString(pngBytes),
		MimeType: "image/png",
	}, "make it nicer", true, "auto")
	if err != nil {
		t.Fatal(err)
	}
	if out.Image.Data != wantB64 {
		t.Fatalf("b64 = %q", out.Image.Data)
	}
	if out.Image.MimeType != "image/png" {
		t.Fatalf("mime = %q", out.Image.MimeType)
	}
	if out.Text != "made it nicer" {
		t.Fatalf("text = %q", out.Text)
	}
	if !strings.Contains(gotPrompt, "user markup") {
		t.Fatalf("upstream prompt = %q", gotPrompt)
	}
	wantSize := gptImage2SizeFromDims(320, 180)
	if gotSize != wantSize {
		t.Fatalf("size = %q, want %q", gotSize, wantSize)
	}
}

func TestSmartEditImage_FixedAspectRatio(t *testing.T) {
	var gotSize string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(1 << 20)
		gotSize = r.FormValue("size")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{{"b64_json": "eA=="}},
		})
	}))
	defer srv.Close()

	clearRouterEnv(t)
	t.Setenv("LLM_ROUTER_BASE_URL", srv.URL)
	t.Setenv("LLM_ROUTER_API_KEY", "test-key")

	pngBytes, err := encodeTestPNG(64, 64)
	if err != nil {
		t.Fatal(err)
	}
	_, err = SmartEditImage(context.Background(), types.ImagePart{
		Data:     base64.StdEncoding.EncodeToString(pngBytes),
		MimeType: "image/png",
	}, "widen", false, "16:9")
	if err != nil {
		t.Fatal(err)
	}
	wantSize, ok := gptImage2SizeFromAspectRatio("16:9")
	if !ok {
		t.Fatal("expected 16:9 size")
	}
	if gotSize != wantSize {
		t.Fatalf("size = %q, want %q (source was square)", gotSize, wantSize)
	}
}

func TestSmartEditImage_NoAnnotationsPrompt(t *testing.T) {
	var gotPrompt string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(1 << 20)
		gotPrompt = r.FormValue("prompt")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{{"b64_json": "eA=="}},
		})
	}))
	defer srv.Close()

	clearRouterEnv(t)
	t.Setenv("LLM_ROUTER_BASE_URL", srv.URL)
	t.Setenv("LLM_ROUTER_API_KEY", "test-key")

	pngBytes, err := encodeTestPNG(64, 64)
	if err != nil {
		t.Fatal(err)
	}
	_, err = SmartEditImage(context.Background(), types.ImagePart{
		Data:     base64.StdEncoding.EncodeToString(pngBytes),
		MimeType: "image/png",
	}, "brighten", false, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(gotPrompt, "markup") {
		t.Fatalf("prompt should not mention markup: %q", gotPrompt)
	}
}

func TestSmartEditImage_NotConfigured(t *testing.T) {
	clearRouterEnv(t)
	_, err := SmartEditImage(context.Background(), types.ImagePart{Data: "YQ=="}, "x", false, "auto")
	if err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("err = %v", err)
	}
}

func TestSmartEditImage_EmptyPrompt(t *testing.T) {
	clearRouterEnv(t)
	t.Setenv("LLM_ROUTER_BASE_URL", "http://example")
	t.Setenv("LLM_ROUTER_API_KEY", "k")
	_, err := SmartEditImage(context.Background(), types.ImagePart{Data: "YQ=="}, "  ", false, "auto")
	if err == nil || !strings.Contains(err.Error(), "prompt is required") {
		t.Fatalf("err = %v", err)
	}
}

func TestSmartEditImage_BadAspectRatio(t *testing.T) {
	clearRouterEnv(t)
	t.Setenv("LLM_ROUTER_BASE_URL", "http://example")
	t.Setenv("LLM_ROUTER_API_KEY", "k")
	_, err := SmartEditImage(context.Background(), types.ImagePart{Data: "YQ=="}, "x", false, "21:9")
	if err == nil || !strings.Contains(err.Error(), "unsupported aspect_ratio") {
		t.Fatalf("err = %v", err)
	}
}

func encodeTestPNG(w, h int) ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
