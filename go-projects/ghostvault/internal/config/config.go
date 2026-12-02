package config

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	DatabaseURL string
	BlobRoot    string
	ListenAddr  string
	AdminKey    string

	OpenAIBaseURL string
	OpenAIAPIKey  string

	Embedding EmbeddingConfig
	Chunker   ChunkerConfig
	Worker    WorkerConfig
	Search    SearchConfig
	Quota     QuotaConfig
	Retention RetentionConfig
	Extract   ExtractConfig
}

type ExtractConfig struct {
	Enabled         bool          `yaml:"enabled"`
	PDFToText       string        `yaml:"pdftotext"`
	PDFToPPM        string        `yaml:"pdftoppm"`
	PDFInfo         string        `yaml:"pdfinfo"`
	Tesseract       string        `yaml:"tesseract"`
	OCRLangs        string        `yaml:"ocr_langs"`
	PDFMaxPages     int           `yaml:"pdf_max_pages"`
	MinCharsPerPage int           `yaml:"min_chars_per_page"`
	Timeout         time.Duration `yaml:"timeout"`
}

type EmbeddingConfig struct {
	Model string `yaml:"model"`
	Dim   int    `yaml:"dim"`
}

type ChunkerConfig struct {
	Size          int  `yaml:"size"`
	Overlap       int  `yaml:"overlap"`
	MarkdownAware bool `yaml:"markdown_aware"`
	MaxChunkBytes int  `yaml:"max_chunk_bytes"`
}

type WorkerConfig struct {
	Concurrency int           `yaml:"concurrency"`
	MaxAttempts int           `yaml:"max_attempts"`
	PollPeriod  time.Duration `yaml:"poll_period"`
	WaitTimeout time.Duration `yaml:"wait_timeout"`
}

type SearchConfig struct {
	HybridWeights HybridWeights `yaml:"hybrid_weights"`
	DefaultK      int           `yaml:"default_k"`
	MaxK          int           `yaml:"max_k"`
}

type HybridWeights struct {
	Dense   float64 `yaml:"dense"`
	Lexical float64 `yaml:"lexical"`
}

type QuotaConfig struct {
	DefaultBytes int64 `yaml:"default_bytes"`
}

type RetentionConfig struct {
	KeepLastNDefault   int           `yaml:"keep_last_n_default"`
	GCInterval         time.Duration `yaml:"gc_interval"`
	GCGrace            time.Duration `yaml:"gc_grace"`
	StuckJobTimeout    time.Duration `yaml:"stuck_job_timeout"`
	ForgetTickInterval time.Duration `yaml:"forget_tick_interval"`
}

type extractYAML struct {
	Enabled         *bool         `yaml:"enabled"`
	PDFToText       string        `yaml:"pdftotext"`
	PDFToPPM        string        `yaml:"pdftoppm"`
	PDFInfo         string        `yaml:"pdfinfo"`
	Tesseract       string        `yaml:"tesseract"`
	OCRLangs        string        `yaml:"ocr_langs"`
	PDFMaxPages     int           `yaml:"pdf_max_pages"`
	MinCharsPerPage int           `yaml:"min_chars_per_page"`
	Timeout         time.Duration `yaml:"timeout"`
}

type fileConfig struct {
	Embedding EmbeddingConfig `yaml:"embedding"`
	Chunker   ChunkerConfig   `yaml:"chunker"`
	Worker    WorkerConfig    `yaml:"worker"`
	Search    SearchConfig    `yaml:"search"`
	Quota     QuotaConfig     `yaml:"quota"`
	Retention RetentionConfig `yaml:"retention"`
	Extract   extractYAML     `yaml:"extract"`
	Blob      struct {
		Root string `yaml:"root"`
	} `yaml:"blob"`
}

func Defaults() Config {
	return Config{
		ListenAddr: ":8080",
		BlobRoot:   "/mnt/vault",
		Embedding:  EmbeddingConfig{Model: "text-embedding-3-small", Dim: 1536},
		Chunker:    ChunkerConfig{Size: 1200, Overlap: 200, MarkdownAware: true, MaxChunkBytes: 32 * 1024},
		Worker:     WorkerConfig{Concurrency: 4, MaxAttempts: 5, PollPeriod: 2 * time.Second, WaitTimeout: 30 * time.Second},
		Search:     SearchConfig{HybridWeights: HybridWeights{Dense: 0.6, Lexical: 0.4}, DefaultK: 20, MaxK: 200},
		Quota:      QuotaConfig{DefaultBytes: 5 << 30},
		Retention:  RetentionConfig{KeepLastNDefault: 10, GCInterval: 15 * time.Minute, GCGrace: 24 * time.Hour, StuckJobTimeout: 2 * time.Hour, ForgetTickInterval: time.Hour},
		Extract: ExtractConfig{
			Enabled:         true,
			PDFToText:       "pdftotext",
			PDFToPPM:        "pdftoppm",
			PDFInfo:         "pdfinfo",
			Tesseract:       "tesseract",
			OCRLangs:        "eng",
			PDFMaxPages:     500,
			MinCharsPerPage: 32,
			Timeout:         10 * time.Minute,
		},
	}
}

func Load(path string) (Config, error) {
	cfg := Defaults()

	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return cfg, fmt.Errorf("read config %s: %w", path, err)
		}
		var fc fileConfig
		if err := yaml.Unmarshal(raw, &fc); err != nil {
			return cfg, fmt.Errorf("parse config %s: %w", path, err)
		}
		mergeFile(&cfg, fc)
	}

	cfg.DatabaseURL = envDefault("GV_DATABASE_URL", os.Getenv("DATABASE_URL"))
	cfg.BlobRoot = envDefault("GV_BLOB_ROOT", cfg.BlobRoot)
	cfg.ListenAddr = envDefault("GV_LISTEN_ADDR", cfg.ListenAddr)
	cfg.AdminKey = os.Getenv("GV_ADMIN_KEY")
	cfg.OpenAIBaseURL = envDefault("GV_OPENAI_BASE_URL", os.Getenv("OPENAI_BASE_URL"))
	cfg.OpenAIAPIKey = envDefault("GV_OPENAI_API_KEY", os.Getenv("OPENAI_API_KEY"))

	if v := os.Getenv("GV_EMBEDDING_MODEL"); v != "" {
		cfg.Embedding.Model = v
	}
	if v := os.Getenv("GV_EMBEDDING_DIM"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.Embedding.Dim = n
		}
	}

	if cfg.DatabaseURL == "" {
		return cfg, fmt.Errorf("GV_DATABASE_URL (or DATABASE_URL) is required")
	}
	if cfg.AdminKey == "" {
		return cfg, fmt.Errorf("GV_ADMIN_KEY is required")
	}

	if v := os.Getenv("GV_EXTRACT_ENABLED"); v == "0" || v == "false" {
		cfg.Extract.Enabled = false
	}

	if v := os.Getenv("GV_RETENTION_FORGET_TICK_INTERVAL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			cfg.Retention.ForgetTickInterval = d
		}
	}

	return cfg, nil
}

func mergeFile(cfg *Config, fc fileConfig) {
	if fc.Embedding.Model != "" {
		cfg.Embedding.Model = fc.Embedding.Model
	}
	if fc.Embedding.Dim != 0 {
		cfg.Embedding.Dim = fc.Embedding.Dim
	}
	if fc.Chunker.Size != 0 {
		cfg.Chunker.Size = fc.Chunker.Size
	}
	if fc.Chunker.Overlap != 0 {
		cfg.Chunker.Overlap = fc.Chunker.Overlap
	}
	if fc.Chunker.MaxChunkBytes != 0 {
		cfg.Chunker.MaxChunkBytes = fc.Chunker.MaxChunkBytes
	}
	cfg.Chunker.MarkdownAware = fc.Chunker.MarkdownAware || cfg.Chunker.MarkdownAware
	if fc.Worker.Concurrency != 0 {
		cfg.Worker.Concurrency = fc.Worker.Concurrency
	}
	if fc.Worker.MaxAttempts != 0 {
		cfg.Worker.MaxAttempts = fc.Worker.MaxAttempts
	}
	if fc.Worker.PollPeriod != 0 {
		cfg.Worker.PollPeriod = fc.Worker.PollPeriod
	}
	if fc.Worker.WaitTimeout != 0 {
		cfg.Worker.WaitTimeout = fc.Worker.WaitTimeout
	}
	if fc.Search.HybridWeights.Dense != 0 || fc.Search.HybridWeights.Lexical != 0 {
		cfg.Search.HybridWeights = fc.Search.HybridWeights
	}
	if fc.Search.DefaultK != 0 {
		cfg.Search.DefaultK = fc.Search.DefaultK
	}
	if fc.Search.MaxK != 0 {
		cfg.Search.MaxK = fc.Search.MaxK
	}
	if fc.Quota.DefaultBytes != 0 {
		cfg.Quota.DefaultBytes = fc.Quota.DefaultBytes
	}
	if fc.Retention.KeepLastNDefault != 0 {
		cfg.Retention.KeepLastNDefault = fc.Retention.KeepLastNDefault
	}
	if fc.Retention.GCInterval != 0 {
		cfg.Retention.GCInterval = fc.Retention.GCInterval
	}
	if fc.Retention.GCGrace != 0 {
		cfg.Retention.GCGrace = fc.Retention.GCGrace
	}
	if fc.Retention.StuckJobTimeout != 0 {
		cfg.Retention.StuckJobTimeout = fc.Retention.StuckJobTimeout
	}
	if fc.Retention.ForgetTickInterval != 0 {
		cfg.Retention.ForgetTickInterval = fc.Retention.ForgetTickInterval
	}
	if fc.Blob.Root != "" {
		cfg.BlobRoot = fc.Blob.Root
	}
	mergeExtract(&cfg.Extract, fc.Extract)
}

func mergeExtract(dst *ExtractConfig, src extractYAML) {
	if src.Enabled != nil {
		dst.Enabled = *src.Enabled
	}
	if src.PDFToText != "" {
		dst.PDFToText = src.PDFToText
	}
	if src.PDFToPPM != "" {
		dst.PDFToPPM = src.PDFToPPM
	}
	if src.PDFInfo != "" {
		dst.PDFInfo = src.PDFInfo
	}
	if src.Tesseract != "" {
		dst.Tesseract = src.Tesseract
	}
	if src.OCRLangs != "" {
		dst.OCRLangs = src.OCRLangs
	}
	if src.PDFMaxPages != 0 {
		dst.PDFMaxPages = src.PDFMaxPages
	}
	if src.MinCharsPerPage != 0 {
		dst.MinCharsPerPage = src.MinCharsPerPage
	}
	if src.Timeout != 0 {
		dst.Timeout = src.Timeout
	}
}

func envDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
