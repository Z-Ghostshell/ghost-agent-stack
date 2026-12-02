package api

import (
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

func TestRenamePrefixRequestValidation(t *testing.T) {
	valid := []renamePrefixRequest{
		{FromPrefix: "notes", ToPrefix: "archive/notes"},
		{FromPrefix: "100%_notes", ToPrefix: "archive/100%_notes"},
	}
	for _, body := range valid {
		if !validatePath(body.FromPrefix) || !validatePath(body.ToPrefix) {
			t.Fatalf("expected valid request: %+v", body)
		}
	}

	invalid := []renamePrefixRequest{
		{FromPrefix: "", ToPrefix: "archive"},
		{FromPrefix: "notes", ToPrefix: ""},
		{FromPrefix: "/notes", ToPrefix: "archive"},
		{FromPrefix: "notes", ToPrefix: "../archive"},
	}
	for _, body := range invalid {
		if validatePath(body.FromPrefix) && validatePath(body.ToPrefix) {
			t.Fatalf("expected invalid request: %+v", body)
		}
	}
}

func TestCountReindexPending(t *testing.T) {
	markdown := store.MoveIndexInfo{HasVersion: true, ContentFormat: "markdown", MimeType: "text/markdown"}

	cases := []struct {
		name  string
		moves []store.PathMove
		cur   map[string]store.MoveIndexInfo
		want  int
	}{
		{
			name:  "pure move needs no reindex",
			moves: []store.PathMove{{From: "old/nested.md", To: "new/flat.md"}},
			cur:   map[string]store.MoveIndexInfo{"old/nested.md": markdown},
			want:  0,
		},
		{
			name:  "format change needs a reindex",
			moves: []store.PathMove{{From: "a.md", To: "a.txt"}},
			cur:   map[string]store.MoveIndexInfo{"a.md": markdown},
			want:  1,
		},
		{
			name:  "no-op move is skipped",
			moves: []store.PathMove{{From: "a.md", To: "a.md"}},
			cur:   map[string]store.MoveIndexInfo{"a.md": markdown},
			want:  0,
		},
		{
			name:  "path absent from the map",
			moves: []store.PathMove{{From: "gone.md", To: "gone.txt"}},
			cur:   map[string]store.MoveIndexInfo{},
			want:  0,
		},
		{
			name: "mixed batch counts only real format changes",
			moves: []store.PathMove{
				{From: "a.md", To: "b.md"},
				{From: "c.md", To: "c.txt"},
				{From: "d.md", To: "d.markdown"},
				{From: "e.md", To: "e.html"},
			},
			cur: map[string]store.MoveIndexInfo{
				"a.md": markdown, "c.md": markdown, "d.md": markdown, "e.md": markdown,
			},
			want: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := countReindexPending(tc.moves, tc.cur); got != tc.want {
				t.Fatalf("countReindexPending = %d, want %d", got, tc.want)
			}
		})
	}
}
