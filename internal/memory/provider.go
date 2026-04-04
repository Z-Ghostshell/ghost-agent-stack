package memory

// Provider is the interface the agent depends on for memory operations.
// Both file-based Store and PG-backed PGProvider implement it.
type Provider interface {
	Save(summary string) error
	Retrieve() (string, error)
	TotalBytes() (int64, error)
	// Consolidate replaces all entries except the keepRecent most recent
	// with a single consolidated entry. The consolidated entry is ordered
	// before the kept entries so Retrieve returns it first.
	Consolidate(consolidated string, keepRecent int) error
}
