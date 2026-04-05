package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveConfigFile(t *testing.T) {
	dir := t.TempDir()
	okFile := filepath.Join(dir, "world.yaml")
	if err := os.WriteFile(okFile, []byte("world: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ResolveConfigFile(dir, "world.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if got != okFile {
		t.Fatalf("got %q want %q", got, okFile)
	}
	if _, err := ResolveConfigFile(dir, "../x.yaml"); err == nil {
		t.Fatal("expected error for ..")
	}
	if _, err := ResolveConfigFile(dir, "/etc/passwd"); err == nil {
		t.Fatal("expected error for absolute")
	}
	if _, err := ResolveConfigFile(dir, "nope.txt"); err == nil {
		t.Fatal("expected error for non-yaml")
	}
}
