package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const (
	defaultImageEditModel   = "gpt-image-2"
	defaultImageEditQuality = "medium"
	defaultImageEditTimeout = 10 * time.Minute
	imageEditMaxRespBytes   = 32 << 20

	// gpt-image-2 size constraints (OpenAI docs). Soft caps keep edits fast/reliable.
	gptImage2MaxEdgeSoft = 1536
	gptImage2MaxEdgeHard = 3840
	gptImage2MinPixels   = 655360
	gptImage2MaxPixels   = 3686400 // ~2560x1440; above this is experimental
	gptImage2MaxRatio    = 3.0
)

var imageEditHTTPClient = &http.Client{Timeout: defaultImageEditTimeout}

// ImageEditResult is the edited image plus optional revised_prompt text.
type ImageEditResult struct {
	Image types.ImagePart
	Text  string
}

func imageEditModel() string {
	if m := strings.TrimSpace(os.Getenv("GIS_IMAGE_EDIT_MODEL")); m != "" {
		return m
	}
	return defaultImageEditModel
}

func imageEditTimeout() time.Duration {
	if v := strings.TrimSpace(os.Getenv("GIS_IMAGE_EDIT_TIMEOUT")); v != "" {
		sec, err := strconv.Atoi(v)
		if err == nil && sec > 0 {
			return time.Duration(sec) * time.Second
		}
	}
	return defaultImageEditTimeout
}

func imageEditConfigured() bool {
	return RouterBaseURL() != "" && RouterAPIKey() != ""
}

func composeImageEditPrompt(userPrompt string, hasAnnotations bool) string {
	user := strings.TrimSpace(userPrompt)
	if hasAnnotations {
		return "You are editing an image. The input includes user markup (strokes, boxes, text overlays).\n" +
			"Treat visible annotations as edit instructions and apply them together with the user request.\n" +
			"User request:\n" + user
	}
	return "You are editing an image based on the user request below.\n" +
		"User request:\n" + user
}

func imageEditFilename(mimeType string) (filename, contentType string) {
	m := strings.ToLower(strings.TrimSpace(mimeType))
	switch m {
	case "image/jpeg", "image/jpg":
		return "image.jpg", "image/jpeg"
	case "image/webp":
		return "image.webp", "image/webp"
	case "image/gif":
		return "image.gif", "image/gif"
	default:
		return "image.png", "image/png"
	}
}

func roundMultiple16(n int) int {
	if n < 16 {
		return 16
	}
	return (n / 16) * 16
}

// gptImage2SizeFromDims picks a WIDTHxHEIGHT for gpt-image-2 from the source
// aspect ratio. Constraints: edges multiple of 16, ratio ≤ 3:1, pixels in
// [655360, 8294400], soft-cap max edge at 1536 for edit latency/cost.
func gptImage2SizeFromDims(srcW, srcH int) string {
	if srcW < 1 {
		srcW = 1
	}
	if srcH < 1 {
		srcH = 1
	}
	w := float64(srcW)
	h := float64(srcH)

	if w/h > gptImage2MaxRatio {
		h = w / gptImage2MaxRatio
	} else if h/w > gptImage2MaxRatio {
		w = h / gptImage2MaxRatio
	}

	maxEdge := math.Max(w, h)
	if maxEdge > float64(gptImage2MaxEdgeSoft) {
		s := float64(gptImage2MaxEdgeSoft) / maxEdge
		w *= s
		h *= s
	}

	pixels := w * h
	if pixels < float64(gptImage2MinPixels) {
		s := math.Sqrt(float64(gptImage2MinPixels) / pixels)
		w *= s
		h *= s
	}
	pixels = w * h
	if pixels > float64(gptImage2MaxPixels) {
		s := math.Sqrt(float64(gptImage2MaxPixels) / pixels)
		w *= s
		h *= s
	}

	maxEdge = math.Max(w, h)
	if maxEdge > float64(gptImage2MaxEdgeHard) {
		s := float64(gptImage2MaxEdgeHard) / maxEdge
		w *= s
		h *= s
	}

	iw := roundMultiple16(int(math.Round(w)))
	ih := roundMultiple16(int(math.Round(h)))
	if iw < 16 {
		iw = 16
	}
	if ih < 16 {
		ih = 16
	}
	// Re-check min pixels after rounding down to 16.
	for iw*ih < gptImage2MinPixels {
		if iw <= ih {
			iw += 16
		} else {
			ih += 16
		}
	}
	return fmt.Sprintf("%dx%d", iw, ih)
}

func imageConfigSize(data []byte) (w, h int, ok bool) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 {
		return 0, 0, false
	}
	return cfg.Width, cfg.Height, true
}

// Allowed gpt-image-2 aspect ratios for smart edit (plus "auto").
var gptImage2AspectRatios = map[string][2]int{
	"16:9": {16, 9},
	"1:1":  {1, 1},
	"9:16": {9, 16},
	"4:3":  {4, 3},
	"3:4":  {3, 4},
}

// NormalizeImageEditAspectRatio accepts "auto"/empty or a supported W:H ratio.
// Returns ("auto", true) for source-derived sizing; (ratio, true) for fixed;
// ("", false) when invalid.
func NormalizeImageEditAspectRatio(aspectRatio string) (string, bool) {
	ar := strings.TrimSpace(strings.ToLower(aspectRatio))
	if ar == "" || ar == "auto" {
		return "auto", true
	}
	if _, ok := gptImage2AspectRatios[ar]; ok {
		return ar, true
	}
	return "", false
}

// gptImage2SizeFromAspectRatio maps a fixed ratio (e.g. "16:9") to a WxH size
// using the same soft-edge / min-pixel constraints as gptImage2SizeFromDims.
func gptImage2SizeFromAspectRatio(aspectRatio string) (string, bool) {
	ar, ok := NormalizeImageEditAspectRatio(aspectRatio)
	if !ok || ar == "auto" {
		return "", false
	}
	dims := gptImage2AspectRatios[ar]
	return gptImage2SizeFromDims(dims[0], dims[1]), true
}

func resolveImageEditSize(data []byte, aspectRatio string) string {
	if size, ok := gptImage2SizeFromAspectRatio(aspectRatio); ok {
		return size
	}
	size := "1024x1024"
	if w, h, ok := imageConfigSize(data); ok {
		size = gptImage2SizeFromDims(w, h)
	}
	return size
}

// SmartEditImage calls llm-router POST /v1/images/edits with gpt-image-2
// (or GIS_IMAGE_EDIT_MODEL). hasAnnotations selects the system prompt template.
// aspectRatio is "auto" (derive from source dims) or a fixed ratio like "16:9".
func SmartEditImage(ctx context.Context, img types.ImagePart, userPrompt string, hasAnnotations bool, aspectRatio string) (ImageEditResult, error) {
	if !imageEditConfigured() {
		return ImageEditResult{}, fmt.Errorf("image edit not configured (set LLM_ROUTER_BASE_URL and LLM_ROUTER_API_KEY)")
	}
	userPrompt = strings.TrimSpace(userPrompt)
	if userPrompt == "" {
		return ImageEditResult{}, fmt.Errorf("prompt is required")
	}
	ar, ok := NormalizeImageEditAspectRatio(aspectRatio)
	if !ok {
		return ImageEditResult{}, fmt.Errorf("unsupported aspect_ratio %q", aspectRatio)
	}

	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(img.Data))
	if err != nil {
		return ImageEditResult{}, fmt.Errorf("decode image: %w", err)
	}
	if len(data) == 0 {
		return ImageEditResult{}, fmt.Errorf("empty image")
	}

	size := resolveImageEditSize(data, ar)

	filename, contentType := imageEditFilename(img.MimeType)
	prompt := composeImageEditPrompt(userPrompt, hasAnnotations)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	// CreateFormFile always sets application/octet-stream; Azure/OpenAI reject that.
	partHeader := make(textproto.MIMEHeader)
	partHeader.Set(
		"Content-Disposition",
		fmt.Sprintf(`form-data; name="image"; filename="%s"`, filename),
	)
	partHeader.Set("Content-Type", contentType)
	fw, err := mw.CreatePart(partHeader)
	if err != nil {
		return ImageEditResult{}, err
	}
	if _, err := fw.Write(data); err != nil {
		return ImageEditResult{}, err
	}
	_ = mw.WriteField("model", imageEditModel())
	_ = mw.WriteField("prompt", prompt)
	_ = mw.WriteField("n", "1")
	_ = mw.WriteField("size", size)
	_ = mw.WriteField("quality", defaultImageEditQuality)
	if err := mw.Close(); err != nil {
		return ImageEditResult{}, err
	}

	base := strings.TrimRight(RouterBaseURL(), "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/images/edits", &body)
	if err != nil {
		return ImageEditResult{}, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+RouterAPIKey())

	client := imageEditHTTPClient
	if to := imageEditTimeout(); to != client.Timeout {
		client = &http.Client{Timeout: to}
	}

	resp, err := client.Do(req)
	if err != nil {
		return ImageEditResult{}, fmt.Errorf("image edit upstream request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, imageEditMaxRespBytes))
	if err != nil {
		return ImageEditResult{}, fmt.Errorf("read image edit response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		msg := string(respBody)
		if len(msg) > 300 {
			msg = msg[:300] + "..."
		}
		return ImageEditResult{}, fmt.Errorf("image edit HTTP %d: %s", resp.StatusCode, msg)
	}

	var parsed struct {
		Data []struct {
			B64JSON       string `json:"b64_json"`
			RevisedPrompt string `json:"revised_prompt"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return ImageEditResult{}, fmt.Errorf("parse image edit response: %w", err)
	}
	if len(parsed.Data) == 0 || strings.TrimSpace(parsed.Data[0].B64JSON) == "" {
		return ImageEditResult{}, fmt.Errorf("image edit produced no image")
	}
	first := parsed.Data[0]
	return ImageEditResult{
		Image: types.ImagePart{
			Data:     strings.TrimSpace(first.B64JSON),
			MimeType: "image/png",
		},
		Text: strings.TrimSpace(first.RevisedPrompt),
	}, nil
}
