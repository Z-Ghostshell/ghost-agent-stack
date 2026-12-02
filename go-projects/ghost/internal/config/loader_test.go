package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
)

func TestNewLoader(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	_ = os.WriteFile(filepath.Join(dir, "soul.md"), []byte("I am the soul"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "config.md"), []byte("provider: anthropic"), 0o644)

	loader, err := config.NewLoader(dir)
	if err != nil {
		t.Fatal(err)
	}

	md := loader.Get()
	if md.Soul != "I am the soul" {
		t.Errorf("Soul = %q, want 'I am the soul'", md.Soul)
	}
	if md.Config != "provider: anthropic" {
		t.Errorf("Config = %q", md.Config)
	}
}

func TestNewLoader_EmptyDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	loader, err := config.NewLoader(dir)
	if err != nil {
		t.Fatal(err)
	}

	md := loader.Get()
	if md.Soul != "" || md.Goal != "" || md.Agent != "" || md.Config != "" || md.User != "" || md.Greeting != "" {
		t.Error("expected all fields empty for empty dir")
	}
}

func TestNewLoader_AllFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	files := map[string]string{
		"soul.md":   "soul",
		"goal.md":   "goal",
		"agent.md":  "agent",
		"config.md": "config",
		"user.md":   "user",
	}
	for name, content := range files {
		_ = os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644)
	}

	loader, err := config.NewLoader(dir)
	if err != nil {
		t.Fatal(err)
	}

	md := loader.Get()
	if md.Soul != "soul" {
		t.Errorf("Soul = %q", md.Soul)
	}
	if md.Goal != "goal" {
		t.Errorf("Goal = %q", md.Goal)
	}
	if md.Agent != "agent" {
		t.Errorf("Agent = %q", md.Agent)
	}
	if md.Config != "config" {
		t.Errorf("Config = %q", md.Config)
	}
	if md.User != "user" {
		t.Errorf("User = %q", md.User)
	}
}

func TestNewLoader_NonexistentDir(t *testing.T) {
	t.Parallel()
	// All individual file reads treat not-found as empty, so a missing dir
	// yields an empty MDFiles rather than an error.
	loader, err := config.NewLoader("/nonexistent/dir")
	if err != nil {
		t.Fatal(err)
	}
	md := loader.Get()
	if md.Soul != "" || md.Agent != "" || md.Greeting != "" {
		t.Error("expected all fields empty for nonexistent dir")
	}
}

func TestNewLoader_GreetingFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	_ = os.WriteFile(filepath.Join(dir, "greeting.md"), []byte("Hello, welcome!"), 0o644)

	loader, err := config.NewLoader(dir)
	if err != nil {
		t.Fatal(err)
	}

	md := loader.Get()
	if md.Greeting != "Hello, welcome!" {
		t.Errorf("Greeting = %q, want 'Hello, welcome!'", md.Greeting)
	}
}

func TestNewLoader_NoGreetingFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	_ = os.WriteFile(filepath.Join(dir, "soul.md"), []byte("soul"), 0o644)

	loader, err := config.NewLoader(dir)
	if err != nil {
		t.Fatal(err)
	}

	md := loader.Get()
	if md.Greeting != "" {
		t.Errorf("Greeting = %q, want empty", md.Greeting)
	}
}

func TestLoaderOnChange(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	loader, err := config.NewLoader(dir)
	if err != nil {
		t.Fatal(err)
	}

	called := false
	loader.OnChange(func(md *config.MDFiles) {
		called = true
	})

	// OnChange only fires via Watch(), which we don't exercise here.
	// Just verify registration doesn't panic.
	if called {
		t.Error("callback should not have been invoked yet")
	}
}
