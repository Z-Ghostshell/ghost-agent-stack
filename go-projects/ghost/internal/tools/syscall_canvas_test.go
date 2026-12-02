package tools_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

type canvasOut struct {
	Canvas string `json:"canvas"`
	Cards  []struct {
		Title      string  `json:"title"`
		Summary    string  `json:"summary"`
		Collection string  `json:"collection"`
		Path       string  `json:"path"`
		URL        string  `json:"url"`
		Ask        string  `json:"ask"`
		Score      float64 `json:"score"`
	} `json:"cards"`
}

func execCanvas(t *testing.T, params map[string]any) *canvasOut {
	t.Helper()
	res, err := tools.NewSyscallCanvasPushTool().Execute(context.Background(), params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("expected success, got exit %d: %s", res.ExitCode, res.Output)
	}
	var out canvasOut
	if err := json.Unmarshal([]byte(res.Output), &out); err != nil {
		t.Fatalf("output is not JSON: %v (%s)", err, res.Output)
	}
	return &out
}

func card(title, path string) map[string]any {
	return map[string]any{"title": title, "summary": "why it matters", "collection": "notes", "path": path}
}

func TestCanvasPush_DefaultsCanvasAndPassesCards(t *testing.T) {
	t.Parallel()
	out := execCanvas(t, map[string]any{
		"cards": []any{
			map[string]any{
				"title":      "Acme renewal",
				"summary":    "They pushed back on price last quarter",
				"collection": "notes",
				"path":       "clients/acme.md",
				"score":      0.82,
			},
		},
	})
	if out.Canvas != tools.DefaultCanvasID {
		t.Errorf("canvas = %q, want %q", out.Canvas, tools.DefaultCanvasID)
	}
	if len(out.Cards) != 1 {
		t.Fatalf("expected 1 card, got %d", len(out.Cards))
	}
	c := out.Cards[0]
	if c.Title != "Acme renewal" || c.Path != "clients/acme.md" || c.Collection != "notes" {
		t.Errorf("card mis-parsed: %+v", c)
	}
	if c.Score != 0.82 {
		t.Errorf("score = %v, want 0.82", c.Score)
	}
}

func TestCanvasPush_HonorsExplicitCanvas(t *testing.T) {
	t.Parallel()
	out := execCanvas(t, map[string]any{
		"canvas": "some-other",
		"cards":  []any{card("A", "a.md")},
	})
	if out.Canvas != "some-other" {
		t.Errorf("canvas = %q, want %q", out.Canvas, "some-other")
	}
}

func TestCanvasPush_CapsCardCount(t *testing.T) {
	t.Parallel()
	many := make([]any, 0, 9)
	for i := 0; i < 9; i++ {
		many = append(many, card("t", "p.md"))
	}
	out := execCanvas(t, map[string]any{"cards": many})
	if len(out.Cards) != 5 {
		t.Errorf("expected cards capped at 5, got %d", len(out.Cards))
	}
}

func TestCanvasPush_DropsUnactionableCards(t *testing.T) {
	t.Parallel()
	// A card the user cannot act on cannot be clicked through, which is the
	// entire point — it must be dropped, not rendered. An action is a vault
	// address, a url, or an ask prompt.
	out := execCanvas(t, map[string]any{
		"cards": []any{
			map[string]any{"title": "no action at all", "summary": "s", "collection": "notes"},
			map[string]any{"summary": "s", "path": "no-title.md", "collection": "notes"},
			card("good", "good.md"),
		},
	})
	if len(out.Cards) != 1 || out.Cards[0].Title != "good" {
		t.Fatalf("expected only the actionable card to survive, got %+v", out.Cards)
	}
}

func TestCanvasPush_KeepsWebGroundedCards(t *testing.T) {
	t.Parallel()
	// concept-grounding cards have no vault address — a url and/or an ask is
	// action enough.
	out := execCanvas(t, map[string]any{
		"canvas": "concept-grounding",
		"cards": []any{
			map[string]any{"title": "url only", "summary": "s", "url": "https://example.com/rag"},
			map[string]any{"title": "ask only", "summary": "s", "ask": "Research RAG in depth."},
			map[string]any{
				"title":   "both",
				"summary": "s",
				"url":     "https://example.com/x",
				"ask":     "Research X in depth.",
			},
		},
	})
	if len(out.Cards) != 3 {
		t.Fatalf("expected 3 web cards to survive, got %+v", out.Cards)
	}
	if out.Cards[0].URL != "https://example.com/rag" {
		t.Errorf("url = %q, want the source url", out.Cards[0].URL)
	}
	if out.Cards[1].Ask != "Research RAG in depth." {
		t.Errorf("ask = %q, want the prompt", out.Cards[1].Ask)
	}
}

func TestCanvasPush_DropsPathWithoutCollectionButKeepsOtherActions(t *testing.T) {
	t.Parallel()
	// Paths are not unique across collections, so a bare path is a dead link.
	// It is stripped; the card survives only if it has another way in.
	out := execCanvas(t, map[string]any{
		"cards": []any{
			map[string]any{"title": "bare path", "summary": "s", "path": "x.md"},
			map[string]any{"title": "path plus url", "summary": "s", "path": "y.md", "url": "https://example.com/y"},
		},
	})
	if len(out.Cards) != 1 {
		t.Fatalf("expected 1 surviving card, got %+v", out.Cards)
	}
	if out.Cards[0].Title != "path plus url" {
		t.Errorf("wrong card survived: %+v", out.Cards[0])
	}
	if out.Cards[0].Path != "" {
		t.Errorf("path = %q, want it stripped without a collection", out.Cards[0].Path)
	}
}

func TestCanvasPush_ClipsOverlongURLAndAsk(t *testing.T) {
	t.Parallel()
	out := execCanvas(t, map[string]any{
		"cards": []any{
			map[string]any{
				"title":   "long",
				"summary": "s",
				"url":     "https://e.com/" + strings.Repeat("u", 3000),
				"ask":     strings.Repeat("a", 4000),
			},
		},
	})
	if got := len(out.Cards[0].URL); got != 2048 {
		t.Errorf("url length = %d, want 2048", got)
	}
	if got := len(out.Cards[0].Ask); got != 2000 {
		t.Errorf("ask length = %d, want 2000", got)
	}
}

func TestCanvasPush_ClipsOverlongFields(t *testing.T) {
	t.Parallel()
	out := execCanvas(t, map[string]any{
		"cards": []any{
			map[string]any{
				"title":      strings.Repeat("x", 500),
				"summary":    strings.Repeat("y", 2000),
				"collection": "notes",
				"path":       "a.md",
			},
		},
	})
	if got := len(out.Cards[0].Title); got != 200 {
		t.Errorf("title length = %d, want 200", got)
	}
	if got := len(out.Cards[0].Summary); got != 600 {
		t.Errorf("summary length = %d, want 600", got)
	}
}

func TestCanvasPush_ErrorsOnEmptyOrAllInvalid(t *testing.T) {
	t.Parallel()
	for name, params := range map[string]map[string]any{
		"missing cards": {},
		"empty cards":   {"cards": []any{}},
		"all invalid":   {"cards": []any{map[string]any{"summary": "s"}}},
	} {
		res, err := tools.NewSyscallCanvasPushTool().Execute(context.Background(), params)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", name, err)
		}
		if res.ExitCode == 0 {
			t.Errorf("%s: expected non-zero exit, got output %q", name, res.Output)
		}
	}
}

type canvasSetOut struct {
	Canvas   string `json:"canvas"`
	Markdown string `json:"markdown"`
	Code     string `json:"code,omitempty"`
	Language string `json:"language,omitempty"`
}

func execCanvasSet(t *testing.T, params map[string]any) *canvasSetOut {
	t.Helper()
	res, err := tools.NewSyscallCanvasSetTool().Execute(context.Background(), params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("expected success, got exit %d: %s", res.ExitCode, res.Output)
	}
	var out canvasSetOut
	if err := json.Unmarshal([]byte(res.Output), &out); err != nil {
		t.Fatalf("output is not JSON: %v (%s)", err, res.Output)
	}
	return &out
}

func TestCanvasSet_DefaultsCanvasAndPassesMarkdown(t *testing.T) {
	t.Parallel()
	body := "# Problem solving\n\n## Detected problem\n\nRate limiting.\n\n## Solution\n\nToken bucket.\n"
	out := execCanvasSet(t, map[string]any{"markdown": body})
	if out.Canvas != tools.DefaultDocCanvasID {
		t.Errorf("canvas = %q, want %q", out.Canvas, tools.DefaultDocCanvasID)
	}
	if out.Markdown != strings.TrimSpace(body) {
		t.Errorf("markdown mismatch: %q", out.Markdown)
	}
}

func TestCanvasSet_HonorsExplicitCanvas(t *testing.T) {
	t.Parallel()
	out := execCanvasSet(t, map[string]any{
		"canvas":   "other-doc",
		"markdown": "## Detected problem\n\nHi",
	})
	if out.Canvas != "other-doc" {
		t.Errorf("canvas = %q, want other-doc", out.Canvas)
	}
}

func TestCanvasSet_ClipsOverlongMarkdown(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 70*1024)
	out := execCanvasSet(t, map[string]any{"markdown": long})
	if got := len(out.Markdown); got != 64*1024 {
		t.Errorf("markdown length = %d, want %d", got, 64*1024)
	}
}

func TestCanvasSet_ErrorsOnEmptyMarkdown(t *testing.T) {
	t.Parallel()
	for name, params := range map[string]map[string]any{
		"missing": {},
		"empty":   {"markdown": ""},
		"spaces":  {"markdown": "   \n  "},
	} {
		res, err := tools.NewSyscallCanvasSetTool().Execute(context.Background(), params)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", name, err)
		}
		if res.ExitCode == 0 {
			t.Errorf("%s: expected non-zero exit, got output %q", name, res.Output)
		}
	}
}

func TestCanvasSet_PassesOptionalCodeAndLanguage(t *testing.T) {
	t.Parallel()
	out := execCanvasSet(t, map[string]any{
		"canvas":   "coding-interview",
		"markdown": "## Detected problem\n\nTwo sum.\n\n## Approach\n\nHash map.\n",
		"code":     "def two_sum(nums, target):\n    seen = {}\n",
		"language": "python",
	})
	if out.Canvas != "coding-interview" {
		t.Errorf("canvas = %q, want coding-interview", out.Canvas)
	}
	if out.Language != "python" {
		t.Errorf("language = %q, want python", out.Language)
	}
	if !strings.Contains(out.Code, "two_sum") {
		t.Errorf("code missing body: %q", out.Code)
	}
}
