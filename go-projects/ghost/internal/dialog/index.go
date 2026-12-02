package dialog

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// indexFileName is the on-disk name of the per-agent volume index.
const indexFileName = "index.json"

// ErrNotFound is returned by Index lookups when no entry matches.
var ErrNotFound = errors.New("dialog: not found")

// ErrInvalidMode is returned when a caller asks to store a mode other than
// note or chat.
var ErrInvalidMode = errors.New("dialog: invalid mode")

// ErrModeLocked is returned when UpdateMode is called after the first turn.
// Chat and note prompts must not mix inside one transcript.
var ErrModeLocked = errors.New("dialog: mode locked after first turn")

// Index is the per-agent dialog registry. All mutations rewrite the JSON file
// atomically (temp file + rename) so a torn write at process death cannot
// leave a half-written index. Concurrent callers within one process are
// serialized via the internal mutex; cross-process writes are not safe and
// not expected (one ghostd per agent).
type Index struct {
	dir     string
	mu      sync.Mutex
	entries map[string]*Entry // id → entry
}

// NewIndex opens (or creates) the index file rooted at dir. The directory is
// created if missing; an empty/malformed file is treated as an empty index.
func NewIndex(dir string) (*Index, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("dialog: mkdir %s: %w", dir, err)
	}
	ix := &Index{dir: dir, entries: map[string]*Entry{}}
	path := filepath.Join(dir, indexFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ix, nil
		}
		return nil, fmt.Errorf("dialog: read %s: %w", path, err)
	}
	if len(data) == 0 {
		return ix, nil
	}
	var loaded struct {
		Entries []*Entry `json:"entries"`
	}
	if err := json.Unmarshal(data, &loaded); err != nil {
		// Treat a malformed index as empty rather than refuse to boot — the
		// authoritative state is in GhostVault; the index is a hot cache.
		return ix, nil
	}
	for _, e := range loaded.Entries {
		if e.ID != "" {
			normalizeEntry(e)
			ix.entries[e.ID] = e
		}
	}
	return ix, nil
}

// Path returns the resolved index.json path (useful for tests and operators).
func (ix *Index) Path() string { return filepath.Join(ix.dir, indexFileName) }

// FindByID returns a copy of the entry with the given id, or ErrNotFound.
// Expired entries are returned so callers can distinguish "gone forever"
// (ErrNotFound) from "expired but still indexed".
func (ix *Index) FindByID(id string) (*Entry, error) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	e, ok := ix.entries[id]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *e
	return &cp, nil
}

// FindByIDAndKind returns a dialog only when it belongs to the requested kind.
// Kind mismatches intentionally return ErrNotFound so callers cannot use this
// method to discover dialogs outside their authorization boundary.
func (ix *Index) FindByIDAndKind(id string, kind Kind) (*Entry, error) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	e, ok := ix.entries[id]
	if !ok || e.Kind != kind {
		return nil, ErrNotFound
	}
	cp := *e
	return &cp, nil
}

// FindBySessionKey returns the most recently updated non-expired entry
// matching (source, sessionKey). Different connections from the same client
// can therefore reuse a dialog across reconnects when their session_key
// remains stable.
func (ix *Index) FindBySessionKey(source, sessionKey string, now time.Time) (*Entry, error) {
	return ix.FindBySessionKeyAndKind(source, sessionKey, KindUser, now)
}

// FindBySessionKeyAndKind returns the newest live entry matching all three
// values. Keeping kind in the lookup prevents a user transport from reusing an
// administrative dialog even if source and session key happen to collide.
func (ix *Index) FindBySessionKeyAndKind(source, sessionKey string, kind Kind, now time.Time) (*Entry, error) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	var best *Entry
	for _, e := range ix.entries {
		if e.Kind != kind || e.Source != source || e.SessionKey != sessionKey {
			continue
		}
		if e.Expired(now) {
			continue
		}
		if best == nil || e.UpdatedAt.After(best.UpdatedAt) {
			best = e
		}
	}
	if best == nil {
		return nil, ErrNotFound
	}
	cp := *best
	return &cp, nil
}

// Create persists a new dialog entry and returns a copy. Caller is responsible
// for generating the id and choosing the source / session_key / expiry.
func (ix *Index) Create(e Entry) (*Entry, error) {
	if e.ID == "" {
		return nil, errors.New("dialog: create: id is required")
	}
	normalizeEntry(&e)
	if e.Kind != KindUser && e.Kind != KindRemoteAdmin {
		return nil, fmt.Errorf("dialog: create: invalid kind %q", e.Kind)
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if _, ok := ix.entries[e.ID]; ok {
		return nil, fmt.Errorf("dialog: create: id %s already exists", e.ID)
	}
	cp := e
	ix.entries[cp.ID] = &cp
	if err := ix.flushLocked(); err != nil {
		delete(ix.entries, cp.ID)
		return nil, err
	}
	out := cp
	return &out, nil
}

// BumpTurn increments the turn counter on the entry, stamps UpdatedAt, and
// slides ExpiresAt to now + TTL (last-activity sliding window). TTL is derived
// from the entry's original (ExpiresAt − CreatedAt); falls back to
// DefaultDialogTTLSeconds when that duration is non-positive.
// Returns the new turn number. Title is populated from firstUserContent when
// the entry has no title and this is the first turn.
func (ix *Index) BumpTurn(id string, firstUserContent string, now time.Time) (int, error) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	e, ok := ix.entries[id]
	if !ok {
		return 0, ErrNotFound
	}
	prevTurn := e.TurnCount
	prevUpdated := e.UpdatedAt
	prevExpires := e.ExpiresAt
	prevTitle := e.Title

	e.TurnCount++
	e.UpdatedAt = now
	ttl := e.ExpiresAt.Sub(e.CreatedAt)
	if ttl <= 0 {
		ttl = time.Duration(DefaultDialogTTLSeconds) * time.Second
	}
	e.ExpiresAt = now.Add(ttl)
	if e.Title == "" && firstUserContent != "" {
		e.Title = truncate(firstUserContent, 80)
	}
	if err := ix.flushLocked(); err != nil {
		// Roll back the in-memory bump so the on-disk and in-memory state
		// stay in sync. The caller is expected to retry on the next turn.
		e.TurnCount = prevTurn
		e.UpdatedAt = prevUpdated
		e.ExpiresAt = prevExpires
		e.Title = prevTitle
		return 0, err
	}
	return e.TurnCount, nil
}

// RevertTurn undoes the most recent BumpTurn when the matching Vault upsert
// failed. Without this, turn_count advances while no turn body exists, and the
// next <active_dialog> load injects "<!-- turn N: read error -->" placeholders
// that erase conversational context (e.g. Remote Dial confirmation of a draft).
//
// UpdatedAt / ExpiresAt / Title are left as BumpTurn set them: a failed persist
// still reflects user activity for TTL and listing. No-op when TurnCount is 0.
func (ix *Index) RevertTurn(id string) error {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	e, ok := ix.entries[id]
	if !ok {
		return ErrNotFound
	}
	if e.TurnCount <= 0 {
		return nil
	}
	prev := e.TurnCount
	e.TurnCount--
	if err := ix.flushLocked(); err != nil {
		e.TurnCount = prev
		return err
	}
	return nil
}

// UpdateMode sets note or chat while the dialog still has no turns.
func (ix *Index) UpdateMode(id, mode string, now time.Time) error {
	if mode != ModeNote && mode != ModeChat {
		return ErrInvalidMode
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	e, ok := ix.entries[id]
	if !ok {
		return ErrNotFound
	}
	if e.TurnCount > 0 {
		return ErrModeLocked
	}
	e.Mode = mode
	e.UpdatedAt = now
	return ix.flushLocked()
}

// UpdateTitle sets the display title and bumps UpdatedAt.
func (ix *Index) UpdateTitle(id, title string, now time.Time) error {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	e, ok := ix.entries[id]
	if !ok {
		return ErrNotFound
	}
	e.Title = title
	e.UpdatedAt = now
	return ix.flushLocked()
}

// Remove deletes the entry from the index. Vault turn bodies must be purged
// separately before or after; this only updates index.json.
func (ix *Index) Remove(id string) error {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if _, ok := ix.entries[id]; !ok {
		return ErrNotFound
	}
	delete(ix.entries, id)
	return ix.flushLocked()
}

// MarkConsolidated stamps the dialog as archived into long-term memory.
// memoryID is informational (best-effort link back to the memories row).
func (ix *Index) MarkConsolidated(id, memoryID string, now time.Time) error {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	e, ok := ix.entries[id]
	if !ok {
		return ErrNotFound
	}
	e.ConsolidatedMemoryID = memoryID
	e.UpdatedAt = now
	return ix.flushLocked()
}

// List returns live user dialogs sorted newest-first by UpdatedAt.
func (ix *Index) List(now time.Time) []*Entry {
	return ix.ListByKind(KindUser, now)
}

// SearchCandidateCount returns an upper bound for indexed turn documents. It
// lets callers preserve their requested top-k after filtering mixed dialog
// kinds from a collection-level Vault search.
func (ix *Index) SearchCandidateCount() int {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	total := 0
	for _, entry := range ix.entries {
		total += entry.TurnCount
	}
	return total
}

// ListByKind returns all non-expired entries of kind sorted newest-first.
func (ix *Index) ListByKind(kind Kind, now time.Time) []*Entry {
	return ix.ListByKinds(now, kind)
}

// ListByKinds returns all non-expired entries of the requested kinds sorted
// newest-first. Unknown kinds simply produce no matches.
func (ix *Index) ListByKinds(now time.Time, kinds ...Kind) []*Entry {
	allowed := make(map[Kind]struct{}, len(kinds))
	for _, kind := range kinds {
		allowed[kind] = struct{}{}
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	out := make([]*Entry, 0, len(ix.entries))
	for _, e := range ix.entries {
		if _, ok := allowed[e.Kind]; !ok || e.Expired(now) {
			continue
		}
		cp := *e
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out
}

// flushLocked rewrites the index file atomically. Caller must hold ix.mu.
func (ix *Index) flushLocked() error {
	type fileShape struct {
		Entries []*Entry `json:"entries"`
	}
	entries := make([]*Entry, 0, len(ix.entries))
	for _, e := range ix.entries {
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].CreatedAt.Before(entries[j].CreatedAt) })
	data, err := json.MarshalIndent(fileShape{Entries: entries}, "", "  ")
	if err != nil {
		return err
	}
	dst := ix.Path()
	tmp, err := os.CreateTemp(ix.dir, ".index-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, dst)
}

func normalizeEntry(e *Entry) {
	if e.Kind == "" {
		e.Kind = KindUser
	}
	e.Mode = EffectiveMode(e.Mode)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
