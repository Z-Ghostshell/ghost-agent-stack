package chunker

import (
	"strings"
	"testing"
)

func TestChunkSliding(t *testing.T) {
	text := strings.Repeat("abcdefghij ", 200)
	pieces := Chunk(text, Options{Size: 100, Overlap: 20}, "")
	if len(pieces) < 5 {
		t.Fatalf("expected several pieces, got %d", len(pieces))
	}
	for i, p := range pieces {
		if p.Ord != i {
			t.Errorf("ord %d != %d", p.Ord, i)
		}
		if strings.TrimSpace(p.Text) == "" {
			t.Errorf("empty piece %d", i)
		}
	}
}

func TestChunkMarkdownHeadings(t *testing.T) {
	text := `# Title

Intro line.

## Section A

Some content for A.
More content.

## Section B

Content for B.`

	pieces := Chunk(text, Options{Size: 1200, Overlap: 100, MarkdownAware: true}, "markdown")
	if len(pieces) != 3 {
		t.Fatalf("expected 3 sections, got %d: %+v", len(pieces), pieces)
	}
	if !strings.Contains(pieces[1].Text, "Section A") {
		t.Errorf("section A missing: %s", pieces[1].Text)
	}
}

func TestChunkEmpty(t *testing.T) {
	if pieces := Chunk("", Options{Size: 100}, ""); pieces != nil {
		t.Fatalf("expected nil, got %v", pieces)
	}
	if pieces := Chunk("   \n\n   ", Options{Size: 100}, ""); pieces != nil {
		t.Fatalf("expected nil for whitespace, got %v", pieces)
	}
}
