package world

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// State is a thread-safe key-value store backed by a JSON file.
// It provides shared world state accessible to all agents via tools.
type State struct {
	mu   sync.RWMutex
	data map[string]string
	path string
}

// NewState creates a state store. If the backing file exists it is loaded;
// otherwise an empty store is created. dir is the directory where state.json
// will live.
func NewState(dir string) (*State, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("world state: create dir: %w", err)
	}
	s := &State{
		data: make(map[string]string),
		path: filepath.Join(dir, "state.json"),
	}
	if _, err := os.Stat(s.path); err == nil {
		if err := s.load(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Get returns the value for a key. The second return is false if the key
// does not exist.
func (s *State) Get(key string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.data[key]
	return v, ok
}

// Set writes a key-value pair and persists to disk.
func (s *State) Set(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[key] = value
	return s.persist()
}

// SetIfAbsent writes and persists a key only when it does not already exist.
// The existence check and write are atomic within this State instance.
func (s *State) SetIfAbsent(key, value string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.data[key]; exists {
		return false, nil
	}
	s.data[key] = value
	if err := s.persist(); err != nil {
		delete(s.data, key)
		return false, err
	}
	return true, nil
}

// Delete removes a key and persists to disk.
func (s *State) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, key)
	return s.persist()
}

// GetAll returns a snapshot of all key-value pairs.
func (s *State) GetAll() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := make(map[string]string, len(s.data))
	for k, v := range s.data {
		cp[k] = v
	}
	return cp
}

// Populate merges the given map into state without overwriting existing keys.
// Useful for seeding initial world state from config.
func (s *State) Populate(initial map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range initial {
		if _, exists := s.data[k]; !exists {
			s.data[k] = v
		}
	}
	return s.persist()
}

func (s *State) load() error {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return fmt.Errorf("world state: read: %w", err)
	}
	return json.Unmarshal(raw, &s.data)
}

func (s *State) persist() error {
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return fmt.Errorf("world state: marshal: %w", err)
	}
	return os.WriteFile(s.path, raw, 0o644)
}
