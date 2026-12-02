package extract

import (
	"os"
	"os/exec"
	"time"
)

// Config controls PDF/EPUB extraction and external tool paths.
type Config struct {
	Enabled         bool
	PDFToText       string
	PDFToPPM        string
	PDFInfo         string
	Tesseract       string
	OCRLangs        string
	PDFMaxPages     int
	MinCharsPerPage int
	Timeout         time.Duration
}

func DefaultConfig() Config {
	return Config{
		Enabled:         true,
		PDFToText:       "pdftotext",
		PDFToPPM:        "pdftoppm",
		PDFInfo:         "pdfinfo",
		Tesseract:       "tesseract",
		OCRLangs:        "eng",
		PDFMaxPages:     500,
		MinCharsPerPage: 32,
		Timeout:         10 * time.Minute,
	}
}

// Resolve fills empty binary paths and detects whether PDF tools are on PATH.
func (c *Config) Resolve() Config {
	out := *c
	if out.PDFToText == "" {
		out.PDFToText = "pdftotext"
	}
	if out.PDFToPPM == "" {
		out.PDFToPPM = "pdftoppm"
	}
	if out.PDFInfo == "" {
		out.PDFInfo = "pdfinfo"
	}
	if out.Tesseract == "" {
		out.Tesseract = "tesseract"
	}
	if out.OCRLangs == "" {
		out.OCRLangs = "eng"
	}
	if out.PDFMaxPages <= 0 {
		out.PDFMaxPages = 500
	}
	if out.MinCharsPerPage <= 0 {
		out.MinCharsPerPage = 32
	}
	if out.Timeout <= 0 {
		out.Timeout = 10 * time.Minute
	}
	return out
}

func (c Config) HasPDFTools() bool {
	if !c.Enabled {
		return false
	}
	return executable(c.PDFToText) && executable(c.PDFInfo)
}

func executable(name string) bool {
	if name == "" {
		return false
	}
	if _, err := exec.LookPath(name); err == nil {
		return true
	}
	if path := name; len(path) > 0 && path[0] == '/' {
		_, err := os.Stat(path)
		return err == nil
	}
	return false
}
