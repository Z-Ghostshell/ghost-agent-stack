package skills_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost/internal/skills"
)

func TestLoadCatalog_Empty(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	cat, err := skills.LoadCatalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.List()) != 0 {
		t.Errorf("expected empty catalog, got %d skills", len(cat.List()))
	}
}

func TestLoadCatalog_MissingDir(t *testing.T) {
	t.Parallel()
	cat, err := skills.LoadCatalog("/nonexistent/path")
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.List()) != 0 {
		t.Errorf("expected empty catalog for missing dir, got %d", len(cat.List()))
	}
}

func TestLoadCatalog_ParsesSkill(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	skillDir := filepath.Join(dir, "web-search")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := `---
name: web-search
description: Search the web for information
tools: [tool.browser, workspace.read]
---

# Web Search

Use tool.browser to search the web.

## Techniques

- Use specific queries
- Cross-reference results
`
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cat, err := skills.LoadCatalog(dir)
	if err != nil {
		t.Fatal(err)
	}

	if len(cat.List()) != 1 {
		t.Fatalf("expected 1 skill, got %d", len(cat.List()))
	}

	sk, ok := cat.Get("web-search")
	if !ok {
		t.Fatal("skill 'web-search' not found")
	}

	if sk.Name != "web-search" {
		t.Errorf("Name = %q, want 'web-search'", sk.Name)
	}
	if sk.Description != "Search the web for information" {
		t.Errorf("Description = %q", sk.Description)
	}
	if len(sk.Tools) != 2 || sk.Tools[0] != "tool.browser" || sk.Tools[1] != "workspace.read" {
		t.Errorf("Tools = %v, want [tool.browser workspace.read]", sk.Tools)
	}
	if sk.Knowledge == "" {
		t.Error("expected non-empty Knowledge")
	}
	if sk.Dir != skillDir {
		t.Errorf("Dir = %q, want %q", sk.Dir, skillDir)
	}
}

func TestLoadCatalog_SkipsDirsWithoutSkillMD(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	// Create a directory without SKILL.md
	if err := os.MkdirAll(filepath.Join(dir, "empty-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Create a regular file (not a directory)
	if err := os.WriteFile(filepath.Join(dir, "not-a-dir.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	cat, err := skills.LoadCatalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.List()) != 0 {
		t.Errorf("expected 0 skills, got %d", len(cat.List()))
	}
}

func TestLoadCatalog_FallbackName(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	skillDir := filepath.Join(dir, "my-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Frontmatter without a name field -- should fall back to directory name.
	content := `---
description: A skill with no name field
---

Knowledge body here.
`
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cat, err := skills.LoadCatalog(dir)
	if err != nil {
		t.Fatal(err)
	}

	sk, ok := cat.Get("my-skill")
	if !ok {
		t.Fatal("skill 'my-skill' not found (should use dir name as fallback)")
	}
	if sk.Name != "my-skill" {
		t.Errorf("Name = %q, want 'my-skill'", sk.Name)
	}
}

func TestLoadCatalog_LaterDirOverrides(t *testing.T) {
	t.Parallel()
	dir1 := t.TempDir()
	dir2 := t.TempDir()

	writeSkill := func(base, folder, name, desc, body string) {
		t.Helper()
		skillDir := filepath.Join(base, folder)
		if err := os.MkdirAll(skillDir, 0o755); err != nil {
			t.Fatal(err)
		}
		content := fmt.Sprintf(`---
name: %s
description: %s
---

%s`, name, desc, body)
		if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writeSkill(dir1, "skill-a", "alpha", "from first", "body a")
	writeSkill(dir2, "skill-b", "beta", "from second", "body b")
	writeSkill(dir1, "dup1", "dup", "first dup", "knowledge from dir1")
	dup2 := filepath.Join(dir2, "dup2")
	writeSkill(dir2, "dup2", "dup", "second dup", "knowledge from dir2")

	cat, err := skills.LoadCatalog(dir1, dir2)
	if err != nil {
		t.Fatal(err)
	}

	sk, ok := cat.Get("dup")
	if !ok {
		t.Fatal("expected dup skill")
	}
	if sk.Description != "second dup" {
		t.Errorf("Description = %q, want second override", sk.Description)
	}
	if !strings.Contains(sk.Knowledge, "knowledge from dir2") {
		t.Errorf("Knowledge should be from second root, got %q", sk.Knowledge)
	}
	if sk.Dir != dup2 {
		t.Errorf("Dir = %q, want %q", sk.Dir, dup2)
	}

	_, ok = cat.Get("alpha")
	if !ok {
		t.Error("expected alpha from first root")
	}
	_, ok = cat.Get("beta")
	if !ok {
		t.Error("expected beta from second root")
	}
}

func TestLoadCatalog_MissingSecondDirNoError(t *testing.T) {
	t.Parallel()
	dir1 := t.TempDir()
	skillDir := filepath.Join(dir1, "only")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := `---
name: lone
description: only skill
---

body
`
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cat, err := skills.LoadCatalog(dir1, filepath.Join(dir1, "does-not-exist"))
	if err != nil {
		t.Fatal(err)
	}
	sk, ok := cat.Get("lone")
	if !ok {
		t.Fatal("expected lone skill")
	}
	if sk.Description != "only skill" {
		t.Errorf("Description = %q", sk.Description)
	}
}

func TestLoadCatalog_WithToolbox(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	skillDir := filepath.Join(dir, "marketer")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := `---
name: marketer
description: Marketing automation
tools: [universe.bot-marketer]
toolbox:
  source: /workspace/toolbox.yaml
  tools: [bot-marketer]
---

Use bot-marketer to run campaigns.
`
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cat, err := skills.LoadCatalog(dir)
	if err != nil {
		t.Fatal(err)
	}

	sk, ok := cat.Get("marketer")
	if !ok {
		t.Fatal("skill 'marketer' not found")
	}
	if sk.Toolbox == nil {
		t.Fatal("expected non-nil Toolbox")
	}
	if sk.Toolbox.Source != "/workspace/toolbox.yaml" {
		t.Errorf("Toolbox.Source = %q", sk.Toolbox.Source)
	}
	if len(sk.Toolbox.Tools) != 1 || sk.Toolbox.Tools[0] != "bot-marketer" {
		t.Errorf("Toolbox.Tools = %v", sk.Toolbox.Tools)
	}
}
