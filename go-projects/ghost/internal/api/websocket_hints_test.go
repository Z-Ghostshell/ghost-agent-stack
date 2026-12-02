package api

import (
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestPrependContextHints_PersistCleanRaw(t *testing.T) {
	raw := "add a conclusion"
	got := prependContextHints(raw,
		&types.RepoContext{Name: "myrepo", Branch: "main", Path: "/tmp/r"},
		&types.VaultContext{Collection: "notes", Path: "notes/foo.md", Role: "target", HasDraft: true},
		[]types.NoteRef{{Collection: "inbox", Path: "inbox/bar.md"}},
		[]types.FolderRef{{Collection: "notes", Path: "notes/proj", Files: []string{"a.md"}, TotalFiles: 1, Listed: true}},
	)
	if !strings.HasPrefix(got, "[Repo context:") {
		t.Fatalf("expected repo hint prefix, got %q", got)
	}
	if !strings.Contains(got, "[Vault target: notes/foo.md") {
		t.Fatalf("expected vault hint, got %q", got)
	}
	if !strings.Contains(got, "staged draft exists") {
		t.Fatalf("expected draft note in hint, got %q", got)
	}
	if !strings.Contains(got, "[Note refs: inbox/bar.md (inbox)]") {
		t.Fatalf("expected note refs hint, got %q", got)
	}
	if !strings.Contains(got, "[Folder ref: notes/proj/") {
		t.Fatalf("expected folder refs hint, got %q", got)
	}
	// Hint order: repo -> vault -> notes -> folders -> raw.
	if idx, jdx := strings.Index(got, "[Note refs:"), strings.Index(got, "[Folder ref:"); idx > jdx {
		t.Fatalf("expected note refs before folder refs, got %q", got)
	}
	// Guards the persist-clean-raw invariant: only hints are prepended, so the
	// raw user text stays the suffix and is what gets persisted to the dialog.
	if !strings.HasSuffix(got, raw) {
		t.Fatalf("expected raw content suffix %q, got %q", raw, got)
	}
}

func TestApplyDialogMode_ChatDropsVaultHints(t *testing.T) {
	raw := "what is in my notes?"
	content, groups, mode := applyDialogMode(
		"chat",
		raw,
		&types.RepoContext{Name: "myrepo", Branch: "main", Path: "/tmp/r"},
		&types.VaultContext{Collection: "notes", Path: "notes/foo.md", Role: "target"},
		[]types.NoteRef{{Collection: "inbox", Path: "inbox/bar.md"}},
		[]types.FolderRef{{Collection: "notes", Path: "notes/proj", Listed: true}},
		nil,
	)
	if mode != "chat" {
		t.Fatalf("mode = %q", mode)
	}
	if !strings.Contains(content, "[Repo context:") {
		t.Fatalf("repo hint should stay, got %q", content)
	}
	for _, dropped := range []string{"[Vault target:", "[Note refs:", "[Folder ref:"} {
		if strings.Contains(content, dropped) {
			t.Fatalf("chat mode kept %s in %q", dropped, content)
		}
	}
	if !strings.HasSuffix(content, raw) {
		t.Fatalf("raw suffix missing: %q", content)
	}
	if len(groups) != 1 || groups[0] != "vault" {
		t.Fatalf("groups = %#v", groups)
	}

	noteContent, noteGroups, noteMode := applyDialogMode("note", raw, nil,
		&types.VaultContext{Collection: "notes", Path: "notes/foo.md", Role: "target"},
		nil, nil, []string{"vault"})
	if noteMode != "note" || !strings.Contains(noteContent, "[Vault target:") {
		t.Fatalf("note mode content = %q mode %q", noteContent, noteMode)
	}
	if len(noteGroups) != 1 || noteGroups[0] != "vault" {
		t.Fatalf("note groups = %#v", noteGroups)
	}
}

func TestFormatVaultContextHint_StaleDraft(t *testing.T) {
	got := formatVaultContextHint(&types.VaultContext{
		Collection: "notes",
		Path:       "notes/a.md",
		Role:       "target",
		DraftStale: true,
	})
	if !strings.Contains(got, "stale draft") {
		t.Fatalf("expected stale draft note, got %q", got)
	}
}

func TestFormatNoteRefsHint_Empty(t *testing.T) {
	if formatNoteRefsHint(nil) != "" {
		t.Fatal("expected empty hint for nil refs")
	}
	if formatNoteRefsHint([]types.NoteRef{{Path: "  "}}) != "" {
		t.Fatal("expected empty hint for blank paths")
	}
}

func TestFormatFolderRefsHint_Basic(t *testing.T) {
	got := formatFolderRefsHint([]types.FolderRef{{
		Collection: "notes",
		Path:       "notes/proj",
		Files:      []string{"a.md", "b.md"},
		Subfolders: []string{"sub", "other"},
		TotalFiles: 2,
		Listed:     true,
	}})
	for _, want := range []string{
		"[Folder ref: notes/proj/",
		"collection: notes",
		"2 files: a.md, b.md",
		"2 subfolders (not expanded): sub/, other/",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in %q", want, got)
		}
	}
}

func TestFormatFolderRefsHint_Singular(t *testing.T) {
	got := formatFolderRefsHint([]types.FolderRef{{
		Collection: "notes", Path: "notes/proj",
		Files: []string{"a.md"}, Subfolders: []string{"sub"},
		TotalFiles: 1, Listed: true,
	}})
	for _, want := range []string{"1 file: a.md", "1 subfolder (not expanded): sub/"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in %q", want, got)
		}
	}
}

func TestFormatFolderRefsHint_Empty(t *testing.T) {
	if formatFolderRefsHint(nil) != "" {
		t.Fatal("expected empty hint for nil refs")
	}
	if formatFolderRefsHint([]types.FolderRef{{Path: "   "}}) != "" {
		t.Fatal("expected empty hint for blank path")
	}
	// An empty folder must say so. Silence reads as "nothing to see" and invites
	// the agent to invent contents.
	got := formatFolderRefsHint([]types.FolderRef{{
		Collection: "notes", Path: "notes/void", Listed: true,
	}})
	if !strings.Contains(got, "empty") {
		t.Fatalf("expected explicit empty marker, got %q", got)
	}
}

func TestFormatFolderRefsHint_SubfoldersOnly(t *testing.T) {
	got := formatFolderRefsHint([]types.FolderRef{{
		Collection: "notes", Path: "notes/proj",
		Subfolders: []string{"a", "b"}, Listed: true,
	}})
	if !strings.Contains(got, "0 files") {
		t.Fatalf("expected explicit zero file count, got %q", got)
	}
	if !strings.Contains(got, "2 subfolders (not expanded): a/, b/") {
		t.Fatalf("expected subfolder list, got %q", got)
	}
}

func TestFormatFolderRefsHint_NotListed(t *testing.T) {
	got := formatFolderRefsHint([]types.FolderRef{{
		Collection: "notes", Path: "notes/big",
		TotalFiles: 340, Listed: false,
		// A malformed payload could carry names alongside Listed=false; they
		// must not leak out as a partial list.
		Files: []string{"leaked.md"},
	}})
	if !strings.Contains(got, "340 files not listed") {
		t.Fatalf("expected count + not-listed, got %q", got)
	}
	if !strings.Contains(got, `syscall.vault.list with prefix "notes/big/"`) {
		t.Fatalf("expected tool pointer with prefix, got %q", got)
	}
	if strings.Contains(got, "leaked.md") {
		t.Fatalf("unlisted folder must not inline names, got %q", got)
	}
}

func TestFormatFolderRefsHint_NormalizesTrailingSlash(t *testing.T) {
	a := formatFolderRefsHint([]types.FolderRef{{Collection: "notes", Path: "notes/proj", Listed: true}})
	b := formatFolderRefsHint([]types.FolderRef{{Collection: "notes", Path: "notes/proj/", Listed: true}})
	if a != b {
		t.Fatalf("expected trailing slash to normalize:\n%q\n%q", a, b)
	}
	if strings.Contains(a, "notes/proj//") {
		t.Fatalf("doubled slash in %q", a)
	}
}

func TestFormatFolderRefsHint_Clamps(t *testing.T) {
	many := make([]string, maxFolderNamesPerRef+20)
	for i := range many {
		many[i] = "f.md"
	}
	got := formatFolderRefsHint([]types.FolderRef{{
		Collection: "notes", Path: "notes/proj",
		Files:  append([]string{strings.Repeat("x", maxFolderNameLen+1)}, many...),
		Listed: true,
	}})
	if n := strings.Count(got, "f.md"); n != maxFolderNamesPerRef {
		t.Fatalf("expected %d names after clamp, got %d in %q", maxFolderNamesPerRef, n, got)
	}
	if strings.Contains(got, strings.Repeat("x", maxFolderNameLen+1)) {
		t.Fatalf("expected overlong name dropped, got %q", got)
	}

	refs := make([]types.FolderRef, maxFolderRefsPerMessage+3)
	for i := range refs {
		refs[i] = types.FolderRef{Collection: "notes", Path: "notes/p", Listed: true}
	}
	if n := strings.Count(formatFolderRefsHint(refs), "[Folder ref:"); n != maxFolderRefsPerMessage {
		t.Fatalf("expected %d refs after clamp, got %d", maxFolderRefsPerMessage, n)
	}
}
