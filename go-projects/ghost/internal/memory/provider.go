package memory

import "github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"

// Source re-exports store.MemorySource so callers in agent/control don't need
// to import store just to tag a save. See store.MemorySource for semantics.
type Source = store.MemorySource

const (
	SourceTurn          = store.MemorySourceTurn
	SourceDialogArchive = store.MemorySourceDialogArchive
)

// Provider is the interface the agent depends on for memory operations.
// Both file-based Store and PG-backed PGProvider implement it.
type Provider interface {
	// Save persists a memory summary tagged by source. Use SourceTurn for the
	// default per-activation save in agent.saveMemory; use SourceDialogArchive
	// from syscall.dialog.consolidate_mark to mark a dialog as archived.
	Save(summary string, source Source) error
	Retrieve() (string, error)
	TotalBytes() (int64, error)
	// Consolidate replaces all entries except the keepRecent most recent
	// with a single consolidated entry. The consolidated entry is ordered
	// before the kept entries so Retrieve returns it first.
	Consolidate(consolidated string, keepRecent int) error
}
