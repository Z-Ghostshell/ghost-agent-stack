package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// SkillEntry records a single skill's acquisition state for an agent.
type SkillEntry struct {
	Name       string    `yaml:"name"`
	Origin     Origin    `yaml:"origin,omitempty"`
	AcquiredAt time.Time `yaml:"acquired_at"`
	Active     bool      `yaml:"active"`
}

// skillsFile is the on-disk YAML structure.
type skillsFile struct {
	Skills []SkillEntry `yaml:"skills"`
}

// State tracks which skills an agent has acquired and whether they are active.
// Mutations are persisted to skills.yaml in the agent's data directory.
type State struct {
	path   string
	mu     sync.RWMutex
	skills []SkillEntry
}

// LoadState reads skills.yaml from dataDir. If the file does not exist,
// returns an empty state that will create the file on first mutation.
func LoadState(dataDir string) (*State, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("skills: create state dir: %w", err)
	}

	s := &State{path: filepath.Join(dataDir, "skills.yaml")}

	data, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("skills: read state %q: %w", s.path, err)
	}

	var f skillsFile
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("skills: parse state %q: %w", s.path, err)
	}
	for i := range f.Skills {
		if f.Skills[i].Origin == "" {
			f.Skills[i].Origin = OriginAgent
		}
	}
	s.skills = f.Skills
	return s, nil
}

func (s *State) Acquire(name string) error {
	return s.AcquireWithOrigin(name, OriginAgent)
}

func (s *State) AcquireWithOrigin(name string, origin Origin) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, e := range s.skills {
		if e.Name == name {
			return fmt.Errorf("skills: %q already acquired", name)
		}
	}

	s.skills = append(s.skills, SkillEntry{
		Name:       name,
		Origin:     origin,
		AcquiredAt: time.Now().UTC(),
		Active:     true,
	})
	return s.persist()
}

func (s *State) EnsureCore(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.skills {
		if s.skills[i].Name == name {
			s.skills[i].Active = true
			if s.skills[i].Origin != OriginUser {
				s.skills[i].Origin = OriginCore
			}
			return s.persist()
		}
	}
	s.skills = append(s.skills, SkillEntry{
		Name:       name,
		Origin:     OriginCore,
		AcquiredAt: time.Now().UTC(),
		Active:     true,
	})
	return s.persist()
}

func (s *State) Activate(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.skills {
		if s.skills[i].Name == name {
			s.skills[i].Active = true
			return s.persist()
		}
	}
	return fmt.Errorf("skills: %q not acquired", name)
}

func (s *State) Deactivate(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.skills {
		if s.skills[i].Name == name {
			s.skills[i].Active = false
			return s.persist()
		}
	}
	return fmt.Errorf("skills: %q not acquired", name)
}

func (s *State) Drop(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.skills {
		if s.skills[i].Name == name {
			if e := s.skills[i]; e.Origin == OriginCore || e.Origin == OriginUser {
				return fmt.Errorf("skills: %q is pinned (%s) and cannot be dropped by the agent", name, e.Origin)
			}
			s.skills = append(s.skills[:i], s.skills[i+1:]...)
			return s.persist()
		}
	}
	return fmt.Errorf("skills: %q not acquired", name)
}

func (s *State) DropUser(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.skills {
		if s.skills[i].Name == name && s.skills[i].Origin == OriginUser {
			s.skills = append(s.skills[:i], s.skills[i+1:]...)
			return s.persist()
		}
	}
	return fmt.Errorf("skills: %q not a user skill", name)
}

func (s *State) Active() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var out []string
	for _, e := range s.skills {
		if e.Active {
			out = append(out, e.Name)
		}
	}
	return out
}

func (s *State) All() []SkillEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]SkillEntry, len(s.skills))
	copy(out, s.skills)
	return out
}

func (s *State) ByOrigin(origin Origin) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var out []string
	for _, e := range s.skills {
		if e.Active && e.Origin == origin {
			out = append(out, e.Name)
		}
	}
	return out
}

func (s *State) GetOrigin(name string) (Origin, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, e := range s.skills {
		if e.Name == name {
			return e.Origin, true
		}
	}
	return "", false
}

func (s *State) SetUserSkills(names []string) (added, removed []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current := make(map[string]struct{})
	for _, e := range s.skills {
		if e.Active && e.Origin == OriginUser {
			current[e.Name] = struct{}{}
		}
	}
	desired := make(map[string]struct{}, len(names))
	for _, name := range names {
		desired[name] = struct{}{}
	}

	for name := range current {
		if _, ok := desired[name]; !ok {
			for i := range s.skills {
				if s.skills[i].Name == name && s.skills[i].Origin == OriginUser {
					s.skills = append(s.skills[:i], s.skills[i+1:]...)
					break
				}
			}
			removed = append(removed, name)
		}
	}

	for name := range desired {
		if _, ok := current[name]; ok {
			continue
		}
		found := false
		for i := range s.skills {
			if s.skills[i].Name == name {
				if s.skills[i].Origin == OriginCore {
					continue
				}
				s.skills[i].Origin = OriginUser
				s.skills[i].Active = true
				found = true
				break
			}
		}
		if !found {
			s.skills = append(s.skills, SkillEntry{
				Name:       name,
				Origin:     OriginUser,
				AcquiredAt: time.Now().UTC(),
				Active:     true,
			})
		}
		added = append(added, name)
	}

	if err := s.persist(); err != nil {
		return nil, nil, err
	}
	return added, removed, nil
}

func (s *State) persist() error {
	f := skillsFile{Skills: s.skills}
	data, err := yaml.Marshal(&f)
	if err != nil {
		return fmt.Errorf("skills: marshal state: %w", err)
	}

	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("skills: write state: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return fmt.Errorf("skills: rename state: %w", err)
	}
	return nil
}
