package skills

import (
	"context"
	"fmt"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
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
	return s.AcquireWithOrigin(name, OriginAgent)
}

func (s *PGState) AcquireWithOrigin(name string, origin Origin) error {
	return s.ss.AcquireWithOrigin(context.Background(), s.agentID, name, string(origin))
}

func (s *PGState) EnsureCore(name string) error {
	return s.ss.EnsureCore(context.Background(), s.agentID, name)
}

func (s *PGState) Activate(name string) error {
	return s.ss.SetActive(context.Background(), s.agentID, name, true)
}

func (s *PGState) Deactivate(name string) error {
	return s.ss.SetActive(context.Background(), s.agentID, name, false)
}

func (s *PGState) Drop(name string) error {
	origin, ok := s.GetOrigin(name)
	if ok && (origin == OriginCore || origin == OriginUser) {
		return fmt.Errorf("skills: %q is pinned (%s) and cannot be dropped by the agent", name, origin)
	}
	return s.ss.DropIfOrigin(context.Background(), s.agentID, name, string(OriginAgent))
}

func (s *PGState) DropUser(name string) error {
	return s.ss.DropIfOrigin(context.Background(), s.agentID, name, string(OriginUser))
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
		origin := Origin(e.Origin)
		if origin == "" {
			origin = OriginAgent
		}
		out[i] = SkillEntry{
			Name:       e.SkillName,
			Origin:     origin,
			AcquiredAt: e.AcquiredAt,
			Active:     e.Active,
		}
	}
	return out
}

func (s *PGState) ByOrigin(origin Origin) []string {
	var out []string
	for _, e := range s.All() {
		if e.Active && e.Origin == origin {
			out = append(out, e.Name)
		}
	}
	return out
}

func (s *PGState) GetOrigin(name string) (Origin, bool) {
	for _, e := range s.All() {
		if e.Name == name {
			return e.Origin, true
		}
	}
	return "", false
}

func (s *PGState) SetUserSkills(names []string) (added, removed []string, err error) {
	return s.ss.SetUserSkills(context.Background(), s.agentID, names)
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
