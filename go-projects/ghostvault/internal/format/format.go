// Package format maps ingest MIME/extension to a stable content_format and chunk strategy.
package format

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

type ContentFormat string

const (
	FormatPlain    ContentFormat = "plain"
	FormatMarkdown ContentFormat = "markdown"
	FormatHTML     ContentFormat = "html"
	FormatCode     ContentFormat = "code"
	FormatData     ContentFormat = "data"
	FormatCSS      ContentFormat = "css"
	FormatPDF      ContentFormat = "pdf"
	FormatEPUB     ContentFormat = "epub"
	// FormatBinary is assigned only by content sniffing (never by extension/MIME).
	// Binary files are stored as retrievable blobs but never chunked, embedded, or
	// full-text indexed. See IsBinary and the indexer short-circuit.
	FormatBinary ContentFormat = "binary"
)

var ErrInvalidFormat = errors.New("invalid content_format")

const (
	// MIMEPasswordEntry marks a password-book entry: JSON whose secret fields are
	// already ciphertext, so only the non-secret fields are indexable.
	MIMEPasswordEntry = "application/vnd.ghost.password+json"
	// MIMEPasswordKeyring marks a password-book keyring. Keyrings are always
	// stored encrypted, so they are never indexed at all.
	MIMEPasswordKeyring = "application/vnd.ghost.keyring+json"
	// MIMEPasswordBundle marks a named group of password-book entries. It holds
	// no secret; only its name and memo are indexable.
	MIMEPasswordBundle = "application/vnd.ghost.password-bundle+json"
)

type SplitMode int

const (
	SplitSliding SplitMode = iota
	SplitMarkdownAware
)

// ExtensionFromPath returns the lowercase extension without dot from a POSIX path.
func ExtensionFromPath(path string) string {
	base := filepath.Base(strings.TrimSpace(path))
	ext := filepath.Ext(base)
	return strings.TrimPrefix(strings.ToLower(ext), ".")
}

// FromExtension maps a file extension to content_format and a default MIME.
//
// Code extensions (content_format=code) — keep this list explicit and in sync
// with fe-projects/*/lib/mime.ts and documentFormat.ts:
//
//	js, mjs, jsx          JavaScript
//	ts, tsx               TypeScript
//	py                    Python
//	go                    Go
//	rs                    Rust
//	java                  Java
//	c, h                  C
//	cpp, cc, cxx, c++     C++
//	hpp, hh, hxx          C++ headers
//	cs                    C#
//	kt, kts               Kotlin
//	swift                 Swift
//	rb                    Ruby
//	php                   PHP
//	lua                   Lua
//	scala                 Scala
//	dart                  Dart
//	sql                   SQL
//	r                     R
//	pl, pm                Perl
//	zig                   Zig
//	sh, bash              Shell
//
// Code is chunked for exact/grep retrieval but is NOT embedding-indexed
// (same policy as CSS — see Embeddable).
func FromExtension(ext string) (ContentFormat, string) {
	ext = strings.ToLower(strings.TrimSpace(ext))
	switch ext {
	case "md", "markdown":
		return FormatMarkdown, "text/markdown"
	case "html", "htm":
		return FormatHTML, "text/html"
	case "json":
		return FormatData, "application/json"
	case "yaml", "yml":
		return FormatData, "application/x-yaml"
	case "toml":
		return FormatData, "application/toml"
	case "js", "mjs", "jsx":
		return FormatCode, "application/javascript"
	case "ts", "tsx":
		return FormatCode, "application/typescript"
	case "go":
		return FormatCode, "application/x-go"
	case "py":
		return FormatCode, "application/x-python"
	case "rs":
		return FormatCode, "application/x-rust"
	case "java":
		return FormatCode, "text/x-java-source"
	case "c", "h":
		return FormatCode, "text/x-c"
	case "cpp", "cc", "cxx", "c++":
		return FormatCode, "text/x-c++src"
	case "hpp", "hh", "hxx":
		return FormatCode, "text/x-c++hdr"
	case "cs":
		return FormatCode, "text/x-csharp"
	case "kt", "kts":
		return FormatCode, "text/x-kotlin"
	case "swift":
		return FormatCode, "text/x-swift"
	case "rb":
		return FormatCode, "text/x-ruby"
	case "php":
		return FormatCode, "application/x-php"
	case "lua":
		return FormatCode, "text/x-lua"
	case "scala":
		return FormatCode, "text/x-scala"
	case "dart":
		return FormatCode, "text/x-dart"
	case "sql":
		return FormatCode, "application/sql"
	case "r":
		return FormatCode, "text/x-r"
	case "pl", "pm":
		return FormatCode, "text/x-perl"
	case "zig":
		return FormatCode, "text/x-zig"
	case "sh", "bash":
		return FormatCode, "application/x-shellscript"
	case "css":
		return FormatCSS, "text/css"
	case "txt", "":
		return FormatPlain, "text/plain"
	case "pdf":
		return FormatPDF, "application/pdf"
	case "epub":
		return FormatEPUB, "application/epub+zip"
	default:
		return FormatPlain, "text/plain"
	}
}

// FromMIME maps a MIME type to content_format.
func FromMIME(mime string) ContentFormat {
	mime = strings.ToLower(strings.TrimSpace(mime))
	mime = strings.Split(mime, ";")[0]
	switch mime {
	case "text/markdown", "text/x-markdown":
		return FormatMarkdown
	case "text/html", "application/xhtml+xml":
		return FormatHTML
	case "application/json", "application/x-yaml", "application/yaml",
		"application/x-toml", "application/toml",
		MIMEPasswordEntry, MIMEPasswordKeyring, MIMEPasswordBundle:
		return FormatData
	case "application/javascript", "application/typescript",
		"application/x-go", "application/x-python", "application/x-rust",
		"application/x-shellscript", "application/x-php", "application/sql",
		"text/x-java-source", "text/x-c", "text/x-c++src", "text/x-c++hdr",
		"text/x-csharp", "text/x-kotlin", "text/x-swift", "text/x-ruby",
		"text/x-lua", "text/x-scala", "text/x-dart", "text/x-r",
		"text/x-perl", "text/x-zig":
		return FormatCode
	case "text/css":
		return FormatCSS
	case "application/pdf":
		return FormatPDF
	case "application/epub+zip":
		return FormatEPUB
	}
	if strings.HasPrefix(mime, "text/x-") {
		return FormatCode
	}
	if mime == "text/plain" || mime == "text" || mime == "" {
		return FormatPlain
	}
	return FormatPlain
}

// DefaultMIME returns a reasonable MIME for a content_format (for ingest when only format is known).
func DefaultMIME(cf ContentFormat) string {
	switch cf {
	case FormatMarkdown:
		return "text/markdown"
	case FormatHTML:
		return "text/html"
	case FormatCode:
		return "text/plain"
	case FormatCSS:
		return "text/css"
	case FormatData:
		return "application/json"
	case FormatPDF:
		return "application/pdf"
	case FormatEPUB:
		return "application/epub+zip"
	default:
		return "text/plain"
	}
}

// Validate checks that cf is a known content_format.
func Validate(cf ContentFormat) error {
	switch cf {
	case FormatPlain, FormatMarkdown, FormatHTML, FormatCode, FormatData, FormatCSS, FormatPDF, FormatEPUB, FormatBinary:
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrInvalidFormat, cf)
	}
}

// Resolve picks content_format and MIME. override is optional query ?content_format=.
func Resolve(mime, ext, override string) (ContentFormat, string, error) {
	if o := strings.TrimSpace(string(override)); o != "" {
		cf := ContentFormat(o)
		if err := Validate(cf); err != nil {
			return "", "", err
		}
		m := strings.TrimSpace(mime)
		if m == "" {
			m = DefaultMIME(cf)
		}
		m = strings.Split(m, ";")[0]
		return cf, m, nil
	}

	ext = strings.ToLower(strings.TrimSpace(ext))
	mime = strings.ToLower(strings.TrimSpace(mime))
	mime = strings.Split(mime, ";")[0]

	if ext != "" {
		cf, defMIME := FromExtension(ext)
		if mime == "" {
			return cf, defMIME, nil
		}
		return cf, mime, nil
	}

	if mime != "" {
		return FromMIME(mime), mime, nil
	}

	return FormatPlain, "text/plain", nil
}

// SelectSplitMode chooses how to split extracted text for indexing.
func SelectSplitMode(cf ContentFormat, collectionMarkdownAware bool) SplitMode {
	switch cf {
	case FormatMarkdown:
		if collectionMarkdownAware {
			return SplitMarkdownAware
		}
		return SplitSliding
	default:
		return SplitSliding
	}
}

// ChunkLanguage returns the language hint passed to chunker.Chunk (extractor language when available).
func ChunkLanguage(cf ContentFormat, extractLanguage string) string {
	if extractLanguage != "" {
		return extractLanguage
	}
	switch cf {
	case FormatMarkdown:
		return "markdown"
	case FormatHTML:
		return "html"
	case FormatCode:
		return "code"
	case FormatCSS:
		return "css"
	default:
		return ""
	}
}

// Embeddable reports whether a content_format should receive vector embeddings.
// Non-embeddable formats are indexed as text chunks only (exact/grep retrieval)
// and are excluded from dense/lexical/hybrid search. Code and CSS stay
// filename-discoverable (@ mentions / vault list) without paying for embeddings.
func Embeddable(cf ContentFormat) bool {
	switch cf {
	case FormatCSS, FormatCode, FormatBinary:
		return false
	default:
		return true
	}
}

// NonEmbeddableFormatStrings returns content_format values excluded from dense/lexical/hybrid search.
func NonEmbeddableFormatStrings() []string {
	return []string{string(FormatCSS), string(FormatCode), string(FormatBinary)}
}
