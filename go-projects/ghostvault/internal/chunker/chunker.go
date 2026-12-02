package chunker

import (
	"strings"
	"unicode/utf8"
)

type Options struct {
	Size          int
	Overlap       int
	MarkdownAware bool
	MaxBytes      int
}

type Piece struct {
	Ord  int
	Text string
}

func Chunk(text string, opts Options, language string) []Piece {
	if opts.Size <= 0 {
		opts.Size = 1200
	}
	if opts.Overlap < 0 || opts.Overlap >= opts.Size {
		opts.Overlap = opts.Size / 6
	}
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = 32 * 1024
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if opts.MarkdownAware && (language == "markdown" || hasMarkdownHeadings(text)) {
		return chunkMarkdown(text, opts)
	}
	return chunkSliding(text, opts)
}

func chunkSliding(text string, opts Options) []Piece {
	runes := []rune(text)
	var out []Piece
	step := opts.Size - opts.Overlap
	if step <= 0 {
		step = opts.Size
	}
	ord := 0
	for i := 0; i < len(runes); i += step {
		end := i + opts.Size
		if end > len(runes) {
			end = len(runes)
		}
		seg := string(runes[i:end])
		seg = capByBytes(seg, opts.MaxBytes)
		if strings.TrimSpace(seg) != "" {
			out = append(out, Piece{Ord: ord, Text: seg})
			ord++
		}
		if end == len(runes) {
			break
		}
	}
	return out
}

func hasMarkdownHeadings(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "# ") || strings.HasPrefix(t, "## ") || strings.HasPrefix(t, "### ") {
			return true
		}
	}
	return false
}

func chunkMarkdown(text string, opts Options) []Piece {
	var sections []string
	var cur strings.Builder
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimLeft(line, " \t")
		isHeading := strings.HasPrefix(trimmed, "#")
		if isHeading && cur.Len() > 0 {
			sections = append(sections, strings.TrimSpace(cur.String()))
			cur.Reset()
		}
		cur.WriteString(line)
		cur.WriteByte('\n')
	}
	if strings.TrimSpace(cur.String()) != "" {
		sections = append(sections, strings.TrimSpace(cur.String()))
	}

	var out []Piece
	ord := 0
	for _, section := range sections {
		if utf8.RuneCountInString(section) <= opts.Size {
			out = append(out, Piece{Ord: ord, Text: capByBytes(section, opts.MaxBytes)})
			ord++
			continue
		}
		for _, c := range chunkSliding(section, opts) {
			c.Ord = ord
			out = append(out, c)
			ord++
		}
	}
	return out
}

func capByBytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
