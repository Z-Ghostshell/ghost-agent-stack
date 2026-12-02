package memory_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/memory"
)

func TestStoreNewStore(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	s, err := memory.NewStore(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}

	total, err := s.TotalBytes()
	if err != nil {
		t.Fatal(err)
	}
	if total != 0 {
		t.Errorf("new store TotalBytes = %d, want 0", total)
	}
}

func TestStoreSaveAndRetrieve(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	s, err := memory.NewStore(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Save("first memory", memory.SourceTurn); err != nil {
		t.Fatal(err)
	}

	// Filenames are second-precision timestamps, so wait to avoid collision.
	time.Sleep(1100 * time.Millisecond)

	if err := s.Save("second memory", memory.SourceTurn); err != nil {
		t.Fatal(err)
	}

	content, err := s.Retrieve()
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(content, "first memory") {
		t.Error("retrieve missing 'first memory'")
	}
	if !strings.Contains(content, "second memory") {
		t.Error("retrieve missing 'second memory'")
	}
	if !strings.Contains(content, "---") {
		t.Error("expected separator between entries")
	}
}

func TestStoreRetrieveEmpty(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	s, err := memory.NewStore(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}

	content, err := s.Retrieve()
	if err != nil {
		t.Fatal(err)
	}
	if content != "" {
		t.Errorf("expected empty string, got %q", content)
	}
}

func TestStoreTotalBytes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	s, err := memory.NewStore(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}

	_ = s.Save("some content", memory.SourceTurn)
	_ = s.Save("more content", memory.SourceTurn)

	total, err := s.TotalBytes()
	if err != nil {
		t.Fatal(err)
	}
	if total <= 0 {
		t.Errorf("TotalBytes = %d, expected > 0", total)
	}
}

func TestStorePrune(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	// Very small limit to force pruning
	s, err := memory.NewStore(dir, 100)
	if err != nil {
		t.Fatal(err)
	}

	for i := range 10 {
		_ = i
		_ = s.Save(strings.Repeat("x", 50), memory.SourceTurn)
	}

	total, err := s.TotalBytes()
	if err != nil {
		t.Fatal(err)
	}

	if total > 100 {
		t.Errorf("TotalBytes = %d after pruning, expected <= 100", total)
	}
}

func TestStorePruneUnlimited(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	// maxBytes=0 means no pruning
	s, err := memory.NewStore(dir, 0)
	if err != nil {
		t.Fatal(err)
	}

	for range 5 {
		_ = s.Save(strings.Repeat("x", 100), memory.SourceTurn)
	}

	total, err := s.TotalBytes()
	if err != nil {
		t.Fatal(err)
	}
	if total == 0 {
		t.Error("expected non-zero total with no pruning")
	}
}

func TestStoreSaveTagsSource(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	s, err := memory.NewStore(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save("from a turn", memory.SourceTurn); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	if err := s.Save("from archive", memory.SourceDialogArchive); err != nil {
		t.Fatal(err)
	}

	content, err := s.Retrieve()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "<!-- source: turn -->") {
		t.Errorf("missing turn header in: %s", content)
	}
	if !strings.Contains(content, "<!-- source: dialog_archive -->") {
		t.Errorf("missing dialog_archive header in: %s", content)
	}
}

func TestConsolidate_FileStore(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	s, err := memory.NewStore(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}

	// Write 6 entries with distinct timestamps.
	for i := range 6 {
		_ = s.Save(strings.Repeat(string(rune('A'+i)), 20), memory.SourceTurn)
		time.Sleep(1100 * time.Millisecond)
	}

	// Consolidate, keeping last 3.
	if err := s.Consolidate("CONSOLIDATED SUMMARY", 3); err != nil {
		t.Fatal(err)
	}

	content, err := s.Retrieve()
	if err != nil {
		t.Fatal(err)
	}

	// The consolidated block should appear.
	if !strings.Contains(content, "CONSOLIDATED SUMMARY") {
		t.Error("consolidated summary not found in retrieved content")
	}

	// The 3 most recent entries should still be present.
	if !strings.Contains(content, strings.Repeat("D", 20)) {
		t.Error("recent entry D not preserved")
	}
	if !strings.Contains(content, strings.Repeat("E", 20)) {
		t.Error("recent entry E not preserved")
	}
	if !strings.Contains(content, strings.Repeat("F", 20)) {
		t.Error("recent entry F not preserved")
	}

	// Old entries should be gone.
	if strings.Contains(content, strings.Repeat("A", 20)) {
		t.Error("old entry A should have been removed")
	}
	if strings.Contains(content, strings.Repeat("B", 20)) {
		t.Error("old entry B should have been removed")
	}
	if strings.Contains(content, strings.Repeat("C", 20)) {
		t.Error("old entry C should have been removed")
	}

	// Consolidated block should appear BEFORE the recent entries.
	consIdx := strings.Index(content, "CONSOLIDATED SUMMARY")
	dIdx := strings.Index(content, strings.Repeat("D", 20))
	if consIdx >= dIdx {
		t.Errorf("consolidated block should appear before recent entries (cons=%d, D=%d)", consIdx, dIdx)
	}
}

func TestConsolidate_NotEnoughEntries(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	s, err := memory.NewStore(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}

	_ = s.Save("only one", memory.SourceTurn)

	// Consolidate with keepRecent=3 should be a no-op when there's only 1 entry.
	if err := s.Consolidate("CONSOLIDATED", 3); err != nil {
		t.Fatal(err)
	}

	content, err := s.Retrieve()
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(content, "CONSOLIDATED") {
		t.Error("should not have written consolidated entry when entries <= keepRecent")
	}
	if !strings.Contains(content, "only one") {
		t.Error("original entry should still be present")
	}
}
