package skills

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseSkillMD_DescriptionSingleLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "SKILL.md")
	content := `---
name: test-skill
description: One line summary for the agent. Use when testing.
---

# Body
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	sk, err := parseSkillMD(path, dir)
	if err != nil {
		t.Fatal(err)
	}
	want := "One line summary for the agent. Use when testing."
	if sk.Description != want {
		t.Fatalf("description = %q, want %q", sk.Description, want)
	}
}

func TestParseSkillMD_DescriptionFoldedBlock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "SKILL.md")
	content := `---
name: test-skill
description: >
  First line of folded text.
  Second line continues here.
---

# Body
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	sk, err := parseSkillMD(path, dir)
	if err != nil {
		t.Fatal(err)
	}
	want := "First line of folded text. Second line continues here."
	if sk.Description != want {
		t.Fatalf("description = %q, want %q", sk.Description, want)
	}
}

func TestParseSkillMD_DescriptionLiteralBlock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "SKILL.md")
	content := `---
name: test-skill
description: |
  Line A
  Line B
---

# Body
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	sk, err := parseSkillMD(path, dir)
	if err != nil {
		t.Fatal(err)
	}
	want := "Line A\nLine B"
	if sk.Description != want {
		t.Fatalf("description = %q, want %q", sk.Description, want)
	}
}

func TestLoadCatalog_IncludeExclude(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"keep-a", "drop-b", "drop-c"} {
		d := filepath.Join(dir, name)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		body := "---\nname: " + name + "\ndescription: x\n---\n"
		if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cat, err := LoadCatalog(CatalogRoot{
		Path:    dir,
		Include: []string{"keep-a", "drop-b"},
		Exclude: []string{"drop-b"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cat.Get("keep-a"); !ok {
		t.Fatal("expected keep-a in catalog")
	}
	if _, ok := cat.Get("drop-b"); ok {
		t.Fatal("drop-b should be excluded")
	}
	if _, ok := cat.Get("drop-c"); ok {
		t.Fatal("drop-c should be filtered by include")
	}
}
