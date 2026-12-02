package skills

// StateProvider is the interface for agent skill state.
// Both file-based State and PG-backed PGState implement it.
type StateProvider interface {
	Acquire(name string) error
	AcquireWithOrigin(name string, origin Origin) error
	EnsureCore(name string) error
	Activate(name string) error
	Deactivate(name string) error
	Drop(name string) error
	DropUser(name string) error
	Active() []string
	All() []SkillEntry
	ByOrigin(origin Origin) []string
	GetOrigin(name string) (Origin, bool)
	SetUserSkills(names []string) (added, removed []string, err error)
}
