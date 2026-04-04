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
	s.skills = f.Skills
	return s, nil
}

// Acquire adds a skill as active. Returns an error if already acquired.
func (s *State) Acquire(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, e := range s.skills {
		if e.Name == name {
			return fmt.Errorf("skills: %q already acquired", name)
		}
	}

	s.skills = append(s.skills, SkillEntry{
		Name:       name,
		AcquiredAt: time.Now().UTC(),
		Active:     true,
	})
	return s.persist()
}

// Activate sets an already-acquired skill to active.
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

// Deactivate sets an acquired skill to inactive without removing it.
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

// Drop removes a skill entirely from the agent's state.
func (s *State) Drop(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.skills {
		if s.skills[i].Name == name {
			s.skills = append(s.skills[:i], s.skills[i+1:]...)
			return s.persist()
		}
	}
	return fmt.Errorf("skills: %q not acquired", name)
}

// Active returns the names of all currently active skills.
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

// All returns a copy of every skill entry.
func (s *State) All() []SkillEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]SkillEntry, len(s.skills))
	copy(out, s.skills)
	return out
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
