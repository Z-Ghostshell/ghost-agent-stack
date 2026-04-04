package skills

import (
	"context"
	"fmt"

	"github.com/Z-Ghostshell/ghost/internal/store"
)

// PGState wraps a store.SkillStore to implement StateProvider.
// configDefaults are the skills declared in the agent's config.md;
// Active() falls back to them when the DB has no rows yet.
type PGState struct {
	agentID        string
	ss             store.SkillStore
	configDefaults []string
}

func NewPGState(agentID string, ss store.SkillStore, configDefaults []string) *PGState {
	return &PGState{agentID: agentID, ss: ss, configDefaults: configDefaults}
}

func (s *PGState) Acquire(name string) error {
	return s.ss.Acquire(context.Background(), s.agentID, name)
}

func (s *PGState) Activate(name string) error {
	return s.ss.SetActive(context.Background(), s.agentID, name, true)
}

func (s *PGState) Deactivate(name string) error {
	return s.ss.SetActive(context.Background(), s.agentID, name, false)
}

func (s *PGState) Drop(name string) error {
	return s.ss.Drop(context.Background(), s.agentID, name)
}

func (s *PGState) Active() []string {
	names, err := s.ss.Active(context.Background(), s.agentID)
	if err != nil || len(names) == 0 {
		if len(s.configDefaults) > 0 {
			return s.configDefaults
		}
		return nil
	}
	return names
}

func (s *PGState) All() []SkillEntry {
	entries, err := s.ss.All(context.Background(), s.agentID)
	if err != nil {
		return nil
	}
	out := make([]SkillEntry, len(entries))
	for i, e := range entries {
		out[i] = SkillEntry{
			Name:       e.SkillName,
			AcquiredAt: e.AcquiredAt,
			Active:     e.Active,
		}
	}
	return out
}

var _ StateProvider = (*PGState)(nil)
var _ StateProvider = (*State)(nil)

// LoadPGState loads the initial state from the database, returning a PGState.
// configDefaults are the skills from config.md that Active() falls back to
// when no rows exist in the DB.
func LoadPGState(agentID string, ss store.SkillStore, configDefaults []string) (*PGState, error) {
	_, err := ss.All(context.Background(), agentID)
	if err != nil {
		return nil, fmt.Errorf("skills: load pg state for %q: %w", agentID, err)
	}
	return NewPGState(agentID, ss, configDefaults), nil
}
