package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
)

func TestModelDefaultsResolve(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "model-defaults.yaml")
	body := []byte(`
openai:
  default_lite: gpt-6-luna
  default_standard: gpt-6-sol
  default_high: gpt-6-astra
gemini:
  default_lite: gemini-3-flash-preview
`)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	defaults, err := config.LoadModelDefaults(path)
	if err != nil {
		t.Fatal(err)
	}

	got, err := defaults.Resolve("openai", "default_lite")
	if err != nil {
		t.Fatal(err)
	}
	if got != "gpt-6-luna" {
		t.Errorf("Resolve(openai, default_lite) = %q, want gpt-6-luna", got)
	}

	got, err = defaults.Resolve("openai", "gpt-6-sol")
	if err != nil {
		t.Fatal(err)
	}
	if got != "gpt-6-sol" {
		t.Errorf("pin = %q, want gpt-6-sol", got)
	}

	if _, err := defaults.Resolve("anthropic", "default_high"); err == nil {
		t.Fatal("missing provider row: want error")
	}
	if _, err := defaults.Resolve("gemini", "default_high"); err == nil {
		t.Fatal("unset tier: want error")
	}

	var empty config.ModelDefaults
	if _, err := empty.Resolve("openai", "default_lite"); err == nil {
		t.Fatal("empty map: want error")
	}
	got, err = empty.Resolve("openai", "gpt-6-luna")
	if err != nil {
		t.Fatal(err)
	}
	if got != "gpt-6-luna" {
		t.Errorf("empty map pin = %q, want gpt-6-luna", got)
	}
}
