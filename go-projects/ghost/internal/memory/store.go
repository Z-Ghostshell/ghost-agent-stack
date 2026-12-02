package memory

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Store manages an agent's memory as a collection of MD files.
// Each memory entry is a timestamped summary of a dialogue turn.
type Store struct {
	dir      string
	maxBytes int64
}

func NewStore(dir string, maxBytes int64) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("memory: create dir %s: %w", dir, err)
	}
	return &Store{dir: dir, maxBytes: maxBytes}, nil
}

// Save writes a memory summary to a new timestamped MD file,
// then prunes oldest files if total size exceeds maxBytes. The source tag is
// rendered as an HTML comment header so the file-backed store keeps parity
// with the PG schema's memories.source column.
func (s *Store) Save(summary string, source Source) error {
	if source == "" {
		source = SourceTurn
	}
	filename := fmt.Sprintf("%s.md", time.Now().UTC().Format("20060102-150405"))
	path := filepath.Join(s.dir, filename)

	content := fmt.Sprintf("<!-- source: %s -->\n# Memory %s\n\n%s\n",
		source, time.Now().UTC().Format(time.RFC3339), summary)

	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("memory: write %s: %w", path, err)
	}

	return s.prune()
}

// Retrieve loads all memory files and returns their concatenated content.
// This is the simple retrieval strategy - grab everything.
func (s *Store) Retrieve() (string, error) {
	entries, err := s.listEntries()
	if err != nil {
		return "", err
	}

	var parts []string
	for _, e := range entries {
		data, err := os.ReadFile(e.path)
		if err != nil {
			slog.Warn("memory: skip unreadable file", "path", e.path, "error", err)
			continue
		}
		parts = append(parts, string(data))
	}

	return strings.Join(parts, "\n---\n\n"), nil
}

// TotalBytes returns the current total size of all memory files.
func (s *Store) TotalBytes() (int64, error) {
	entries, err := s.listEntries()
	if err != nil {
		return 0, err
	}
	var total int64
	for _, e := range entries {
		total += e.size
	}
	return total, nil
}

type memEntry struct {
	path    string
	modTime time.Time
	size    int64
}

func (s *Store) listEntries() ([]memEntry, error) {
	dirEntries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, fmt.Errorf("memory: list %s: %w", s.dir, err)
	}

	var entries []memEntry
	for _, de := range dirEntries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".md") {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		entries = append(entries, memEntry{
			path:    filepath.Join(s.dir, de.Name()),
			modTime: info.ModTime(),
			size:    info.Size(),
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].modTime.Before(entries[j].modTime)
	})

	return entries, nil
}

// Consolidate replaces all entries except the keepRecent most recent with a
// single consolidated file. The file is timestamped 1 second before the
// oldest kept entry so it sorts first on Retrieve.
func (s *Store) Consolidate(consolidated string, keepRecent int) error {
	entries, err := s.listEntries()
	if err != nil {
		return err
	}
	if len(entries) <= keepRecent {
		return nil
	}

	cutoff := len(entries) - keepRecent
	oldestKept := entries[cutoff]

	for _, e := range entries[:cutoff] {
		if err := os.Remove(e.path); err != nil {
			slog.Warn("memory: consolidate: failed to remove", "path", e.path, "error", err)
		}
	}

	ts := oldestKept.modTime.Add(-time.Second)
	filename := fmt.Sprintf("%s.md", ts.UTC().Format("20060102-150405"))
	path := filepath.Join(s.dir, filename)

	content := fmt.Sprintf("# Consolidated Memory %s\n\n%s\n",
		ts.UTC().Format(time.RFC3339), consolidated)

	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("memory: consolidate write %s: %w", path, err)
	}
	if err := os.Chtimes(path, ts, ts); err != nil {
		slog.Warn("memory: consolidate: failed to set mtime", "path", path, "error", err)
	}

	return nil
}

// prune removes oldest memory files until total size is within maxBytes.
func (s *Store) prune() error {
	if s.maxBytes <= 0 {
		return nil
	}

	entries, err := s.listEntries()
	if err != nil {
		return err
	}

	var total int64
	for _, e := range entries {
		total += e.size
	}

	for i := 0; i < len(entries) && total > s.maxBytes; i++ {
		slog.Debug("memory: pruning old entry", "path", entries[i].path, "size", entries[i].size)
		if err := os.Remove(entries[i].path); err != nil {
			slog.Warn("memory: failed to remove", "path", entries[i].path, "error", err)
			continue
		}
		total -= entries[i].size
	}

	return nil
}
