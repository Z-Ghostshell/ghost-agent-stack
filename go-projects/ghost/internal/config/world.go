package config

import (
	"fmt"
	"os"
	"path/filepath"
)

// WorldConfig holds a parsed world definition from architect/worlds/{world}/.
// Contains world-level metadata only; agents are configured in world-config.yaml
// and resolved from architect/agents/.
type WorldConfig struct {
	Name                  string
	Dir                   string
	WorldMD               string
	LawsMD                string
	GhostWhisperMD        string
	MemoryConsolidationMD string
	ToolsMD               string
}

// LoadWorld reads a world directory and returns its metadata.
// Agent discovery is not performed here — agents are configured
// in world-config.yaml and resolved from the archetypes directory.
func LoadWorld(worldDir string) (*WorldConfig, error) {
	info, err := os.Stat(worldDir)
	if err != nil {
		return nil, fmt.Errorf("config: world dir %s: %w", worldDir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("config: %s is not a directory", worldDir)
	}

	wc := &WorldConfig{
		Name: filepath.Base(worldDir),
		Dir:  worldDir,
	}

	readOptional := func(name string) string {
		data, err := os.ReadFile(filepath.Join(worldDir, name))
		if err != nil {
			return ""
		}
		return string(data)
	}

	wc.WorldMD = readOptional("world.md")
	wc.LawsMD = readOptional("laws.md")
	wc.GhostWhisperMD = readOptional("ghost-whisper.md")
	wc.MemoryConsolidationMD = readOptional("memory-consolidation.md")
	wc.ToolsMD = readOptional("tools.md")

	return wc, nil
}
