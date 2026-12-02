package tools

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// A canvas is a virtual client view that is not backed by a single vault
// document — the agent updates it while an assist scenario runs and the app
// renders it live. Nothing is stored server-side: these tools validate payloads
// and return JSON; the agent loop broadcasts typed envelopes (see
// internal/agent/agent.go), the same pattern as syscall.vault.propose ->
// vault_proposal.
//
// Two shapes:
//   - syscall.canvas.push  → append cards (memory-recall, concept-grounding); envelope canvas_card
//   - syscall.canvas.set   → replace a document canvas (markdown + optional code); envelope canvas_doc

// DefaultCanvasID is used when the agent omits `canvas` on card push.
const DefaultCanvasID = "memory-recall"

// DefaultDocCanvasID is used when the agent omits `canvas` on markdown set.
const DefaultDocCanvasID = "problem-solve"

// maxCanvasCards caps one push. The point of the canvas is a glanceable set of
// cards during a live conversation, so a long list is a bug, not a feature.
const maxCanvasCards = 5

// canvasFieldLimits caps each card string so one oversized push cannot flood
// the client or the persisted dialog turn.
const (
	canvasTitleMax    = 200
	canvasSummaryMax  = 600
	canvasPathMax     = 1024
	canvasURLMax      = 2048
	canvasAskMax      = 2000
	canvasMarkdownMax = 64 * 1024
)

type canvasCard struct {
	Title      string `json:"title"`
	Summary    string `json:"summary"`
	Collection string `json:"collection,omitempty"`
	Path       string `json:"path,omitempty"`
	// URL is the source a web-grounded card points at (concept-grounding). A
	// card can carry a vault address or a URL or neither, so long as it has
	// some action — see the guard in Execute.
	URL string `json:"url,omitempty"`
	// Ask is a fully-formed prompt the app sends into the user's chat when they
	// click the card's action, encoded as a ghost://ask/ link on the client.
	Ask   string  `json:"ask,omitempty"`
	Score float64 `json:"score,omitempty"`
}

type canvasPushResult struct {
	Canvas string       `json:"canvas"`
	Cards  []canvasCard `json:"cards"`
}

type canvasSetResult struct {
	Canvas   string `json:"canvas"`
	Markdown string `json:"markdown"`
	// Optional code pad payload (coding-interview). Omitted when empty.
	Code     string `json:"code,omitempty"`
	Language string `json:"language,omitempty"`
}

// --- syscall.canvas.push ---

type SyscallCanvasPushTool struct{}

func NewSyscallCanvasPushTool() *SyscallCanvasPushTool { return &SyscallCanvasPushTool{} }

func (t *SyscallCanvasPushTool) Name() string { return "syscall.canvas.push" }
func (t *SyscallCanvasPushTool) Description() string {
	return "Push cards onto a live canvas in the user's app. Use during an assist scenario to surface notes or grounded concepts without interrupting the user. Every card must be actionable: give it a vault address (collection + path), a source url, or an ask prompt."
}

func (t *SyscallCanvasPushTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"canvas": map[string]any{
					"type":        "string",
					"description": "Canvas id to append to (default \"" + DefaultCanvasID + "\")",
				},
				"cards": map[string]any{
					"type": "array",
					"description": "Cards to append, most relevant first (max 5). Every card needs at least one action, " +
						"or it is dropped: a vault address (both collection and path), a url, or an ask prompt. " +
						"Vault cards come from a search hit; grounded cards from the web carry url and ask instead.",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"title":      map[string]any{"type": "string", "description": "Short human label for the card"},
							"summary":    map[string]any{"type": "string", "description": "Why this matters to what was just said — not a generic abstract"},
							"collection": map[string]any{"type": "string", "description": "Vault collection name (required when path is set)"},
							"path":       map[string]any{"type": "string", "description": "Vault document path"},
							"url":        map[string]any{"type": "string", "description": "Source URL for a web-grounded card, copied from a search result"},
							"ask":        map[string]any{"type": "string", "description": "A complete prompt, as the user would type it, sent to the chat when they click the card's action"},
							"score":      map[string]any{"type": "number", "description": "Relevance 0..1"},
						},
						"required": []string{"title", "summary"},
					},
				},
			},
			"required": []string{"cards"},
		},
	}
}

func (t *SyscallCanvasPushTool) Execute(_ context.Context, params map[string]any) (*types.ToolResult, error) {
	canvas := strings.TrimSpace(stringParam(params, "canvas"))
	if canvas == "" {
		canvas = DefaultCanvasID
	}

	raw, _ := params["cards"].([]any)
	if len(raw) == 0 {
		return &types.ToolResult{Output: "cards is required and must be a non-empty array", ExitCode: 1}, nil
	}
	if len(raw) > maxCanvasCards {
		raw = raw[:maxCanvasCards]
	}

	cards := make([]canvasCard, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		card := canvasCard{
			Title:      clip(strings.TrimSpace(stringParam(m, "title")), canvasTitleMax),
			Summary:    clip(strings.TrimSpace(stringParam(m, "summary")), canvasSummaryMax),
			Collection: clip(strings.TrimSpace(stringParam(m, "collection")), canvasPathMax),
			Path:       clip(strings.TrimSpace(stringParam(m, "path")), canvasPathMax),
			URL:        clip(strings.TrimSpace(stringParam(m, "url")), canvasURLMax),
			Ask:        clip(strings.TrimSpace(stringParam(m, "ask")), canvasAskMax),
		}
		// A card the user cannot act on is noise — the whole point is
		// click-through. A vault address, a source url, or an ask prompt each
		// count; a card with none of them is dropped.
		if card.Title == "" || (card.Path == "" && card.URL == "" && card.Ask == "") {
			continue
		}
		// Paths are not unique across collections, so a path without its
		// collection is a dead link. Drop the address but keep the card if it
		// still has another action.
		if card.Path != "" && card.Collection == "" {
			card.Path = ""
			if card.URL == "" && card.Ask == "" {
				continue
			}
		}
		if v, ok := m["score"].(float64); ok {
			card.Score = v
		}
		cards = append(cards, card)
	}
	if len(cards) == 0 {
		return &types.ToolResult{Output: "no valid cards: each card needs a title plus at least one action — a vault path with its collection, a url, or an ask prompt", ExitCode: 1}, nil
	}

	b, err := json.Marshal(canvasPushResult{Canvas: canvas, Cards: cards})
	if err != nil {
		return &types.ToolResult{Output: "canvas: " + err.Error(), ExitCode: 1}, nil
	}
	return &types.ToolResult{Output: string(b), ExitCode: 0}, nil
}

func stringParam(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// --- syscall.canvas.set ---

type SyscallCanvasSetTool struct{}

func NewSyscallCanvasSetTool() *SyscallCanvasSetTool { return &SyscallCanvasSetTool{} }

func (t *SyscallCanvasSetTool) Name() string { return "syscall.canvas.set" }
func (t *SyscallCanvasSetTool) Description() string {
	return "Replace the live document on a canvas in the user's app. Use during an assist scenario to refresh problem/solution markdown and optional code without interrupting the user."
}

func (t *SyscallCanvasSetTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"canvas": map[string]any{
					"type":        "string",
					"description": "Canvas id to replace (default \"" + DefaultDocCanvasID + "\")",
				},
				"markdown": map[string]any{
					"type":        "string",
					"description": "Full markdown body for the canvas (replaces any previous content)",
				},
				"code": map[string]any{
					"type":        "string",
					"description": "Optional code-pad source (coding-interview). Replaces the previous code pad when set; omit to leave code unchanged only if the client merges — prefer sending both markdown and code together each update.",
				},
				"language": map[string]any{
					"type":        "string",
					"description": "Optional programming language tag for the code pad (e.g. python, typescript)",
				},
			},
			"required": []string{"markdown"},
		},
	}
}

func (t *SyscallCanvasSetTool) Execute(_ context.Context, params map[string]any) (*types.ToolResult, error) {
	canvas := strings.TrimSpace(stringParam(params, "canvas"))
	if canvas == "" {
		canvas = DefaultDocCanvasID
	}

	markdown, _ := params["markdown"].(string)
	markdown = strings.TrimSpace(markdown)
	if markdown == "" {
		return &types.ToolResult{Output: "markdown is required and must be non-empty", ExitCode: 1}, nil
	}
	markdown = clip(markdown, canvasMarkdownMax)

	code := clip(strings.TrimSpace(stringParam(params, "code")), canvasMarkdownMax)
	language := clip(strings.TrimSpace(stringParam(params, "language")), 64)

	b, err := json.Marshal(canvasSetResult{
		Canvas:   canvas,
		Markdown: markdown,
		Code:     code,
		Language: language,
	})
	if err != nil {
		return &types.ToolResult{Output: "canvas: " + err.Error(), ExitCode: 1}, nil
	}
	return &types.ToolResult{Output: string(b), ExitCode: 0}, nil
}
