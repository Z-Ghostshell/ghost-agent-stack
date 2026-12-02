package extract

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

var ErrExtractUnavailable = errors.New("pdf extraction tools not available")

type pdfExtractor struct {
	cfg Config
}

func (p pdfExtractor) Supports(mime string) bool {
	return mime == "application/pdf"
}

func (p pdfExtractor) Extract(data []byte, mime string) (Result, error) {
	return p.extractCtx(context.Background(), data, mime)
}

func (p pdfExtractor) extractCtx(ctx context.Context, data []byte, _ string) (Result, error) {
	if !p.cfg.HasPDFTools() {
		return Result{}, ErrExtractUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, p.cfg.Timeout)
	defer cancel()

	dir, err := os.MkdirTemp("", "gv-pdf-*")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(dir)

	pdfPath := filepath.Join(dir, "doc.pdf")
	if err := os.WriteFile(pdfPath, data, 0600); err != nil {
		return Result{}, err
	}

	pages, err := pdfPageCount(ctx, p.cfg.PDFInfo, pdfPath)
	if err != nil {
		return Result{}, err
	}
	if pages > p.cfg.PDFMaxPages {
		pages = p.cfg.PDFMaxPages
	}
	if pages < 1 {
		pages = 1
	}

	var parts []string
	ocrPages := 0
	for n := 1; n <= pages; n++ {
		pageText, err := pdfPageText(ctx, p.cfg.PDFToText, pdfPath, n)
		if err != nil {
			return Result{}, fmt.Errorf("page %d: %w", n, err)
		}
		trimmed := strings.TrimSpace(pageText)
		if len(trimmed) < p.cfg.MinCharsPerPage {
			ocrText, err := pdfPageOCR(ctx, p.cfg, dir, pdfPath, n)
			if err != nil {
				return Result{}, fmt.Errorf("page %d ocr: %w", n, err)
			}
			trimmed = strings.TrimSpace(ocrText)
			if trimmed != "" {
				ocrPages++
			}
		}
		if trimmed != "" {
			parts = append(parts, fmt.Sprintf("--- Page %d ---\n\n%s", n, trimmed))
		}
	}

	full := strings.TrimSpace(strings.Join(parts, "\n\n"))
	if full == "" {
		return Result{}, fmt.Errorf("pdf: no extractable text from %d pages", pages)
	}

	return Result{
		Text:     full,
		Language: "pdf",
		Stats: &ExtractStats{
			Engine:   "poppler+tesseract",
			Pages:    pages,
			OCRPages: ocrPages,
			Chars:    len(full),
		},
	}, nil
}

func pdfPageCount(ctx context.Context, pdfinfo, pdfPath string) (int, error) {
	out, err := runCmd(ctx, pdfinfo, pdfPath)
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Pages:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				n, err := strconv.Atoi(fields[1])
				if err == nil {
					return n, nil
				}
			}
		}
	}
	return 0, fmt.Errorf("pdfinfo: could not parse page count")
}

func pdfPageText(ctx context.Context, pdftotext, pdfPath string, page int) (string, error) {
	out, err := runCmd(ctx, pdftotext, "-f", strconv.Itoa(page), "-l", strconv.Itoa(page), "-layout", pdfPath, "-")
	if err != nil {
		return "", err
	}
	return out, nil
}

func pdfPageOCR(ctx context.Context, cfg Config, dir, pdfPath string, page int) (string, error) {
	if !executable(cfg.PDFToPPM) || !executable(cfg.Tesseract) {
		return "", nil
	}
	prefix := filepath.Join(dir, fmt.Sprintf("page-%d", page))
	if _, err := runCmd(ctx, cfg.PDFToPPM, "-f", strconv.Itoa(page), "-l", strconv.Itoa(page), "-png", "-singlefile", pdfPath, prefix); err != nil {
		return "", err
	}
	img := prefix + ".png"
	if _, err := os.Stat(img); err != nil {
		// some poppler versions use page-01.png
		matches, _ := filepath.Glob(prefix + "*.png")
		if len(matches) == 0 {
			return "", fmt.Errorf("pdftoppm: no png output")
		}
		img = matches[0]
	}
	out, err := runCmd(ctx, cfg.Tesseract, img, "stdout", "-l", cfg.OCRLangs)
	if err != nil {
		return "", err
	}
	return out, nil
}

func runCmd(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	b, err := cmd.CombinedOutput()
	if err != nil {
		if len(b) > 0 {
			return "", fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(b)))
		}
		return "", fmt.Errorf("%s: %w", name, err)
	}
	return string(b), nil
}
