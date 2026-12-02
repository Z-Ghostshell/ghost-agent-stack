package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
)

func TestLoadWorld(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	_ = os.WriteFile(filepath.Join(dir, "world.md"), []byte("# World"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "laws.md"), []byte("# Laws"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "ghost-whisper.md"), []byte("# Ghost Whisper"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "tools.md"), []byte("# Tools\nTool reference."), 0o644)

	wc, err := config.LoadWorld(dir)
	if err != nil {
		t.Fatal(err)
	}

	if wc.Name != filepath.Base(dir) {
		t.Errorf("Name = %q, want %q", wc.Name, filepath.Base(dir))
	}
	if wc.WorldMD != "# World" {
		t.Errorf("WorldMD = %q", wc.WorldMD)
	}
	if wc.LawsMD != "# Laws" {
		t.Errorf("LawsMD = %q", wc.LawsMD)
	}
	if wc.GhostWhisperMD != "# Ghost Whisper" {
		t.Errorf("GhostWhisperMD = %q", wc.GhostWhisperMD)
	}
	if wc.ToolsMD != "# Tools\nTool reference." {
		t.Errorf("ToolsMD = %q", wc.ToolsMD)
	}
}

func TestLoadWorld_OptionalMDFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	wc, err := config.LoadWorld(dir)
	if err != nil {
		t.Fatal(err)
	}
	if wc.WorldMD != "" || wc.LawsMD != "" || wc.GhostWhisperMD != "" || wc.ToolsMD != "" {
		t.Error("expected empty MD fields for missing files")
	}
}

func TestLoadWorld_NotADirectory(t *testing.T) {
	t.Parallel()
	f := filepath.Join(t.TempDir(), "file.txt")
	_ = os.WriteFile(f, []byte("not a dir"), 0o644)

	_, err := config.LoadWorld(f)
	if err == nil {
		t.Fatal("expected error for non-directory path")
	}
}

func TestLoadWorld_NonExistent(t *testing.T) {
	t.Parallel()
	_, err := config.LoadWorld("/nonexistent/world")
	if err == nil {
		t.Fatal("expected error for nonexistent path")
	}
}
