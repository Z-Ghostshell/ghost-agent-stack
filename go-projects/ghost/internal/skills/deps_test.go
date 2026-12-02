package skills_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/skills"
)

func writeSkillDir(t *testing.T, root, name, body string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestResolveTransitiveDeps(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeSkillDir(t, root, "a", `---
name: a
description: A
requires_skills: [b]
---
`)
	writeSkillDir(t, root, "b", `---
name: b
description: B
requires_skills: [c]
---
`)
	writeSkillDir(t, root, "c", `---
name: c
description: C
---
`)

	catalog, err := skills.LoadCatalogFromDirs(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := catalog.ResolveTransitiveDeps([]string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"c", "b", "a"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func TestResolveTransitiveDepsCycle(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeSkillDir(t, root, "x", `---
name: x
description: X
requires_skills: [y]
---
`)
	writeSkillDir(t, root, "y", `---
name: y
description: Y
requires_skills: [x]
---
`)

	catalog, err := skills.LoadCatalogFromDirs(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.ResolveTransitiveDeps([]string{"x"}); err == nil {
		t.Fatal("expected cycle error")
	}
}
