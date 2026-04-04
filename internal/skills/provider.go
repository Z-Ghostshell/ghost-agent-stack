package skills

// StateProvider is the interface for agent skill state.
// Both file-based State and PG-backed PGState implement it.
type StateProvider interface {
	Acquire(name string) error
	Activate(name string) error
	Deactivate(name string) error
	Drop(name string) error
	Active() []string
	All() []SkillEntry
}
