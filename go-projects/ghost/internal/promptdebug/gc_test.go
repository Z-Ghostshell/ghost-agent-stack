package promptdebug

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRetentionDaysFromEnv(t *testing.T) {
	t.Setenv(EnvRetentionDays, "")
	if RetentionDaysFromEnv() != 0 {
		t.Fatal("empty env should disable")
	}
	t.Setenv(EnvRetentionDays, "7")
	if RetentionDaysFromEnv() != 7 {
		t.Fatal("expected 7")
	}
	t.Setenv(EnvRetentionDays, "-1")
	if RetentionDaysFromEnv() != 0 {
		t.Fatal("negative should disable")
	}
	t.Setenv(EnvRetentionDays, "nope")
	if RetentionDaysFromEnv() != 0 {
		t.Fatal("garbage should disable")
	}
}

func TestSweepDeletesOldKeepsRecent(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.Local)
	mustWrite(t, filepath.Join(root, LLMSubdir, "agent-a", "20260901", "old.json"), "{}")
	mustWrite(t, filepath.Join(root, LLMSubdir, "agent-a", "20260914", "keep.json"), "{}")
	mustWrite(t, filepath.Join(root, CursorCLISubdir, "agent-a", "20260901", "old.json"), "{}")
	mustWrite(t, filepath.Join(root, AgentEnvironmentSubdir, "agent-a", "20260901-150405.000", "manifest.json"), "{}")
	mustWrite(t, filepath.Join(root, AgentEnvironmentSubdir, "agent-a", "20260914-010203.000", "manifest.json"), "{}")
	mustWrite(t, filepath.Join(root, "legacy-agent", "20260901", "old.json"), "{}")
	mustWrite(t, filepath.Join(root, "legacy-agent", "20260914", "keep.json"), "{}")

	res, err := Sweep(root, SweepOptions{Now: now, RetentionDays: 7, MinInterval: time.Nanosecond})
	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped || res.CutoffDay != "20260908" || res.DeletedDirs != 4 {
		t.Fatalf("unexpected result: %+v", res)
	}
	assertMissing(t, filepath.Join(root, LLMSubdir, "agent-a", "20260901"))
	assertExists(t, filepath.Join(root, LLMSubdir, "agent-a", "20260914", "keep.json"))
	assertMissing(t, filepath.Join(root, CursorCLISubdir, "agent-a", "20260901"))
	assertMissing(t, filepath.Join(root, AgentEnvironmentSubdir, "agent-a", "20260901-150405.000"))
	assertExists(t, filepath.Join(root, AgentEnvironmentSubdir, "agent-a", "20260914-010203.000", "manifest.json"))
	assertMissing(t, filepath.Join(root, "legacy-agent", "20260901"))
	assertExists(t, filepath.Join(root, "legacy-agent", "20260914", "keep.json"))
}

func TestSweepSkipsWithin24h(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	mustWrite(t, filepath.Join(root, LLMSubdir, "a", "20260901", "old.json"), "{}")
	opt := SweepOptions{Now: now, RetentionDays: 7}
	if _, err := Sweep(root, opt); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(root, LLMSubdir, "a", "20260801", "later.json"), "{}")
	res, err := Sweep(root, SweepOptions{Now: now.Add(time.Hour), RetentionDays: 7})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Skipped {
		t.Fatal("expected skip within 24h")
	}
	assertExists(t, filepath.Join(root, LLMSubdir, "a", "20260801", "later.json"))
}

func TestSweepDisabled(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, LLMSubdir, "a", "20260901", "old.json"), "{}")
	res, err := Sweep(root, SweepOptions{Now: time.Now(), RetentionDays: 0})
	if err != nil || !res.Skipped {
		t.Fatalf("expected skip, got %+v err=%v", res, err)
	}
	assertExists(t, filepath.Join(root, LLMSubdir, "a", "20260901", "old.json"))
}

func TestSweepSkipsSymlinkDayDir(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	mustWrite(t, filepath.Join(outside, "secret.json"), "nope")
	day := filepath.Join(root, LLMSubdir, "a", "20260901")
	if err := os.MkdirAll(filepath.Dir(day), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, day); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.Local)
	if _, err := Sweep(root, SweepOptions{Now: now, RetentionDays: 7, MinInterval: time.Nanosecond}); err != nil {
		t.Fatal(err)
	}
	assertExists(t, filepath.Join(outside, "secret.json"))
}

func mustWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected %s to exist: %v", path, err)
	}
}

func assertMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected %s missing, err=%v", path, err)
	}
}
