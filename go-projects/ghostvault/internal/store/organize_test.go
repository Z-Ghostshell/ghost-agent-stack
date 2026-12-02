package store

import (
	"fmt"
	"testing"
)

func TestValidateOrganizeMoves_conflicts(t *testing.T) {
	existing := map[string]struct{}{
		"a/x.md": {},
		"b/y.md": {},
	}
	conflicts := ValidateOrganizeMoves([]PathMove{
		{From: "a/x.md", To: "b/y.md"},
	}, existing)
	if len(conflicts) != 1 || conflicts[0].Reason != "target_exists" {
		t.Fatalf("expected target_exists, got %v", conflicts)
	}
}

func TestPlanDocumentPathPrefixRename(t *testing.T) {
	existing := make(map[string]struct{}, 205)
	for i := range 201 {
		existing[fmt.Sprintf("foo/nested/%03d.md", i)] = struct{}{}
	}
	existing["foo/.keep"] = struct{}{}
	existing["foo2/control.md"] = struct{}{}

	moves, conflicts := PlanDocumentPathPrefixRename(existing, "foo", "archive/foo")
	if len(conflicts) != 0 {
		t.Fatalf("expected no conflicts, got %v", conflicts)
	}
	if len(moves) != 202 {
		t.Fatalf("expected every descendant to move, got %d", len(moves))
	}
	if moves[0] != (PathMove{From: "foo/.keep", To: "archive/foo/.keep"}) {
		t.Fatalf("expected sorted .keep move first, got %+v", moves[0])
	}
	for _, move := range moves {
		if move.From == "foo2/control.md" {
			t.Fatal("prefix boundary moved foo2/control.md")
		}
	}
}

func TestPlanDocumentPathPrefixRename_conflicts(t *testing.T) {
	tests := []struct {
		name     string
		existing map[string]struct{}
		from     string
		to       string
		reason   string
	}{
		{
			name:     "missing source",
			existing: map[string]struct{}{"other/a.md": {}},
			from:     "foo",
			to:       "bar",
			reason:   "source_not_found",
		},
		{
			name:     "destination folder exists",
			existing: map[string]struct{}{"foo/a.md": {}, "bar/b.md": {}},
			from:     "foo",
			to:       "bar",
			reason:   "target_exists",
		},
		{
			name:     "destination parent is a document",
			existing: map[string]struct{}{"foo/a.md": {}, "archive": {}},
			from:     "foo",
			to:       "archive/foo",
			reason:   "target_exists",
		},
		{
			name:     "destination is inside source",
			existing: map[string]struct{}{"foo/a.md": {}},
			from:     "foo",
			to:       "foo/nested",
			reason:   "target_inside_source",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			moves, conflicts := PlanDocumentPathPrefixRename(tc.existing, tc.from, tc.to)
			if len(moves) != 0 {
				t.Fatalf("expected no moves, got %v", moves)
			}
			if len(conflicts) != 1 || conflicts[0].Reason != tc.reason {
				t.Fatalf("expected %s, got %v", tc.reason, conflicts)
			}
		})
	}
}

func TestPlanDocumentPathPrefixRename_noop(t *testing.T) {
	moves, conflicts := PlanDocumentPathPrefixRename(map[string]struct{}{"foo/a.md": {}}, "foo", "foo")
	if len(moves) != 0 || len(conflicts) != 0 {
		t.Fatalf("expected no-op, got moves=%v conflicts=%v", moves, conflicts)
	}
}

func TestValidateOrganizeMoves_vacatedTarget(t *testing.T) {
	existing := map[string]struct{}{
		"a/x.md": {},
		"b/y.md": {},
	}
	conflicts := ValidateOrganizeMoves([]PathMove{
		{From: "a/x.md", To: "b/y.md"},
		{From: "b/y.md", To: "a/x.md"},
	}, existing)
	if len(conflicts) != 0 {
		t.Fatalf("expected no conflicts for swap, got %v", conflicts)
	}
}

func TestPlanMoveReindex(t *testing.T) {
	markdown := MoveIndexInfo{HasVersion: true, ContentFormat: "markdown", MimeType: "text/markdown"}
	plain := MoveIndexInfo{HasVersion: true, ContentFormat: "plain", MimeType: "text/plain"}

	cases := []struct {
		name string
		from string
		to   string
		cur  MoveIndexInfo
		want MoveReindexPlan
	}{
		{
			name: "pure move keeps the index",
			from: "old/nested.md", to: "new/flat.md",
			cur:  markdown,
			want: MoveReindexPlan{},
		},
		{
			name: "alias extension is the same format",
			from: "a.md", to: "a.markdown",
			cur:  markdown,
			want: MoveReindexPlan{},
		},
		{
			name: "stored mime with charset still compares equal",
			from: "a.md", to: "a.markdown",
			cur:  MoveIndexInfo{HasVersion: true, ContentFormat: "markdown", MimeType: "text/markdown; charset=utf-8"},
			want: MoveReindexPlan{},
		},
		{
			name: "genuine format change reindexes",
			from: "a.md", to: "a.txt",
			cur:  markdown,
			want: MoveReindexPlan{RewriteFormat: true, ContentFormat: "plain", MimeType: "text/plain", Reindex: true},
		},
		{
			name: "extensionless to markdown reindexes",
			from: "abc", to: "abc.md",
			cur:  plain,
			want: MoveReindexPlan{RewriteFormat: true, ContentFormat: "markdown", MimeType: "text/markdown", Reindex: true},
		},
		{
			name: "binary is never extension-driven",
			from: "img", to: "img.md",
			cur:  MoveIndexInfo{HasVersion: true, ContentFormat: "binary", MimeType: "text/plain"},
			want: MoveReindexPlan{},
		},
		{
			name: "no current version",
			from: "a.md", to: "a.txt",
			cur:  MoveIndexInfo{},
			want: MoveReindexPlan{},
		},
		{
			name: "encrypted realigns format but is never indexed",
			from: "s.md", to: "s.txt",
			cur:  MoveIndexInfo{HasVersion: true, ContentFormat: "markdown", MimeType: "text/markdown", IsEncrypted: true},
			want: MoveReindexPlan{RewriteFormat: true, ContentFormat: "plain", MimeType: "text/plain"},
		},
		{
			name: "password entry mime survives a rename",
			from: "entries/a", to: "entries/b.md",
			cur:  MoveIndexInfo{HasVersion: true, ContentFormat: "data", MimeType: "application/vnd.ghost.password+json"},
			want: MoveReindexPlan{},
		},
		{
			name: "explicit content_format override is not clobbered",
			from: "x.txt", to: "x.html",
			cur:  MoveIndexInfo{HasVersion: true, ContentFormat: "code", MimeType: "application/x-python"},
			want: MoveReindexPlan{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := PlanMoveReindex(tc.from, tc.to, tc.cur)
			if got != tc.want {
				t.Fatalf("PlanMoveReindex(%q, %q) = %+v, want %+v", tc.from, tc.to, got, tc.want)
			}
		})
	}
}
