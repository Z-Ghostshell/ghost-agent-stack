package extract

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

var ErrUnsupportedMime = errors.New("unsupported mime type")

type ExtractStats struct {
	Engine   string `json:"engine"`
	Pages    int    `json:"pages"`
	OCRPages int    `json:"ocr_pages"`
	Chars    int    `json:"chars"`
}

type Result struct {
	Text     string
	Language string
	Stats    *ExtractStats
}

type Extractor interface {
	Extract(data []byte, mime string) (Result, error)
	Supports(mime string) bool
}

type contextExtractor interface {
	Extractor
	extractCtx(ctx context.Context, data []byte, mime string) (Result, error)
}

type Registry struct {
	extractors []Extractor
	cfg        Config
}

func NewRegistry(cfg Config) *Registry {
	cfg = cfg.Resolve()
	var extractors []Extractor
	extractors = append(extractors, epubExtractor{})
	if cfg.Enabled {
		extractors = append(extractors, pdfExtractor{cfg: cfg})
	}
	extractors = append(extractors,
		passwordExtractor{},
		plainExtractor{},
		markdownExtractor{},
		htmlExtractor{},
		codeExtractor{},
	)
	return &Registry{extractors: extractors, cfg: cfg}
}

func (r *Registry) HasPDFTools() bool {
	return r.cfg.HasPDFTools()
}

func (r *Registry) Supports(mime string) bool {
	mime = normalizeMIME(mime)
	if mime == "application/pdf" && !r.cfg.Enabled {
		return false
	}
	if mime == "application/pdf" && !r.HasPDFTools() {
		return false
	}
	for _, e := range r.extractors {
		if e.Supports(mime) {
			return true
		}
	}
	return false
}

func (r *Registry) Extract(data []byte, mime string) (Result, error) {
	return r.ExtractWithContext(context.Background(), data, mime)
}

func (r *Registry) ExtractWithContext(ctx context.Context, data []byte, mime string) (Result, error) {
	mime = normalizeMIME(mime)
	if mime == "application/pdf" {
		if !r.cfg.Enabled {
			return Result{}, ErrExtractUnavailable
		}
		if !r.HasPDFTools() {
			return Result{}, ErrExtractUnavailable
		}
	}
	for _, e := range r.extractors {
		if !e.Supports(mime) {
			continue
		}
		if ce, ok := e.(contextExtractor); ok {
			return ce.extractCtx(ctx, data, mime)
		}
		return e.Extract(data, mime)
	}
	return Result{}, fmt.Errorf("%w: %s", ErrUnsupportedMime, mime)
}

func normalizeMIME(mime string) string {
	return strings.ToLower(strings.TrimSpace(mime))
}

type plainExtractor struct{}

func (plainExtractor) Supports(mime string) bool {
	return mime == "text/plain" || mime == "text" || mime == ""
}

func (plainExtractor) Extract(data []byte, _ string) (Result, error) {
	return Result{Text: string(data)}, nil
}

type markdownExtractor struct{}

func (markdownExtractor) Supports(mime string) bool {
	return mime == "text/markdown" || mime == "text/x-markdown"
}

func (markdownExtractor) Extract(data []byte, _ string) (Result, error) {
	return Result{Text: string(data), Language: "markdown"}, nil
}

type htmlExtractor struct{}

func (htmlExtractor) Supports(mime string) bool {
	return mime == "text/html" || mime == "application/xhtml+xml"
}

func (htmlExtractor) Extract(data []byte, _ string) (Result, error) {
	return Result{Text: StripHTML(data), Language: "html"}, nil
}

type codeExtractor struct{}

func (codeExtractor) Supports(mime string) bool {
	if strings.HasPrefix(mime, "text/x-") {
		return true
	}
	switch mime {
	case "application/json", "application/x-yaml", "application/yaml",
		"application/x-toml", "application/toml",
		"application/javascript", "application/typescript",
		"application/x-go", "application/x-python", "application/x-rust",
		"application/x-shellscript", "application/x-php", "application/sql",
		"text/x-java-source", "text/x-c", "text/x-c++src", "text/x-c++hdr",
		"text/x-csharp", "text/x-kotlin", "text/x-swift", "text/x-ruby",
		"text/x-lua", "text/x-scala", "text/x-dart", "text/x-r",
		"text/x-perl", "text/x-zig", "text/css":
		return true
	}
	return false
}

func (codeExtractor) Extract(data []byte, mime string) (Result, error) {
	if mime == "text/css" {
		return Result{Text: string(data), Language: "css"}, nil
	}
	lang := strings.TrimPrefix(mime, "text/x-")
	lang = strings.TrimPrefix(lang, "application/x-")
	if lang == "" {
		lang = "code"
	}
	return Result{Text: string(data), Language: lang}, nil
}
