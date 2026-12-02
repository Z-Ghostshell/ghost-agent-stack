package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const (
	defaultOCRModel = "mistral-ocr-4-0"
	ocrRespMaxRead  = 4 << 20 // 4 MB
)

var ocrHTTPClient = &http.Client{Timeout: 120 * time.Second}

func ocrModel() string {
	if m := strings.TrimSpace(os.Getenv("GIS_OCR_MODEL")); m != "" {
		return m
	}
	return defaultOCRModel
}

// OCRConfigured reports whether the llm-router OCR endpoint is reachable.
// OCR is router-only (Azure Mistral Document AI via POST /v1/ocr).
func OCRConfigured() bool {
	return RouterBaseURL() != "" && RouterAPIKey() != ""
}

func ocrURL() string {
	return RouterBaseURL() + "/v1/ocr"
}

// OCRImage runs Mistral Document AI OCR on a single still image and returns
// concatenated page markdown. No agent turn, no side effects.
func OCRImage(ctx context.Context, img types.ImagePart) (string, error) {
	if strings.TrimSpace(img.Data) == "" {
		return "", fmt.Errorf("empty OCR image")
	}
	if !OCRConfigured() {
		return "", fmt.Errorf("OCR not configured (set LLM_ROUTER_BASE_URL and LLM_ROUTER_API_KEY)")
	}
	mime := strings.TrimSpace(img.MimeType)
	if mime == "" {
		mime = "image/png"
	}
	dataURL := "data:" + mime + ";base64," + img.Data
	payload := map[string]any{
		"model": ocrModel(),
		"document": map[string]any{
			"type":      "image_url",
			"image_url": dataURL,
		},
	}
	buf, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ocrURL(), bytes.NewReader(buf))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+RouterAPIKey())

	resp, err := ocrHTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("OCR upstream request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, ocrRespMaxRead))
	if err != nil {
		return "", fmt.Errorf("read OCR response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		msg := string(respBody)
		if len(msg) > 300 {
			msg = msg[:300] + "..."
		}
		return "", fmt.Errorf("OCR HTTP %d: %s", resp.StatusCode, msg)
	}

	var parsed struct {
		Pages []struct {
			Markdown string `json:"markdown"`
		} `json:"pages"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return "", fmt.Errorf("parse OCR response: %w", err)
	}
	var parts []string
	for i, page := range parsed.Pages {
		md := strings.TrimSpace(page.Markdown)
		if md == "" {
			continue
		}
		parts = append(parts, fmt.Sprintf("--- Page %d ---\n%s", i+1, md))
	}
	text := strings.TrimSpace(strings.Join(parts, "\n\n"))
	if text == "" {
		return "", fmt.Errorf("OCR returned no extractable text")
	}
	return text, nil
}

// OCRImages runs OCR on each image and joins the results with image separators.
func OCRImages(ctx context.Context, images []types.ImagePart) (string, error) {
	if len(images) == 0 {
		return "", fmt.Errorf("no images for OCR")
	}
	var parts []string
	for i, img := range images {
		text, err := OCRImage(ctx, img)
		if err != nil {
			return "", fmt.Errorf("image %d: %w", i+1, err)
		}
		if len(images) == 1 {
			parts = append(parts, text)
			continue
		}
		parts = append(parts, fmt.Sprintf("## Image %d\n\n%s", i+1, text))
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n")), nil
}
