package skills_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/skills"
)

func TestState_EmptyDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	s, err := skills.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Active()) != 0 {
		t.Errorf("expected no active skills, got %v", s.Active())
	}
	if len(s.All()) != 0 {
		t.Errorf("expected no entries, got %d", len(s.All()))
	}
}

func TestState_AcquireAndPersist(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	s, err := skills.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Acquire("web-search"); err != nil {
		t.Fatal(err)
	}

	active := s.Active()
	if len(active) != 1 || active[0] != "web-search" {
		t.Errorf("Active() = %v, want [web-search]", active)
	}

	// Verify file was written.
	if _, err := os.Stat(filepath.Join(dir, "skills.yaml")); err != nil {
		t.Fatalf("skills.yaml not created: %v", err)
	}

	// Reload from disk and verify persistence.
	s2, err := skills.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	active2 := s2.Active()
	if len(active2) != 1 || active2[0] != "web-search" {
		t.Errorf("after reload: Active() = %v, want [web-search]", active2)
	}
}

func TestState_AcquireDuplicate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	s, err := skills.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Acquire("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := s.Acquire("alpha"); err == nil {
		t.Error("expected error on duplicate acquire")
	}
}

func TestState_DeactivateActivate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	s, err := skills.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Acquire("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := s.Acquire("beta"); err != nil {
		t.Fatal(err)
	}

	if err := s.Deactivate("alpha"); err != nil {
		t.Fatal(err)
	}

	active := s.Active()
	if len(active) != 1 || active[0] != "beta" {
		t.Errorf("Active() = %v, want [beta]", active)
	}

	all := s.All()
	if len(all) != 2 {
		t.Fatalf("All() has %d entries, want 2", len(all))
	}

	if err := s.Activate("alpha"); err != nil {
		t.Fatal(err)
	}
	active = s.Active()
	if len(active) != 2 {
		t.Errorf("Active() = %v, want 2 entries", active)
	}
}

func TestState_Drop(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	s, err := skills.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Acquire("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := s.Acquire("beta"); err != nil {
		t.Fatal(err)
	}

	if err := s.Drop("alpha"); err != nil {
		t.Fatal(err)
	}

	all := s.All()
	if len(all) != 1 || all[0].Name != "beta" {
		t.Errorf("All() = %v, want [beta]", all)
	}

	// Drop non-existent should error.
	if err := s.Drop("gamma"); err == nil {
		t.Error("expected error dropping non-acquired skill")
	}
}

func TestState_ActivateNotAcquired(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	s, err := skills.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Activate("nope"); err == nil {
		t.Error("expected error activating non-acquired skill")
	}
}

func TestState_DeactivateNotAcquired(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	s, err := skills.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Deactivate("nope"); err == nil {
		t.Error("expected error deactivating non-acquired skill")
	}
}
