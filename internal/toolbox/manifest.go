package toolbox

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Manifest represents a toolbox.yaml file that declares the CLI tools
// available in an external workspace.
type Manifest struct {
	Name        string          `yaml:"name"`
	Description string          `yaml:"description"`
	Defaults    DefaultsConfig  `yaml:"defaults"`
	Workspace   WorkspaceConfig `yaml:"workspace"`
	Tools       []ToolEntry     `yaml:"tools"`
}

// DefaultsConfig holds per-invocation defaults sent with each remote exec request.
// These are also used as fallback values for local-mode sandbox config.
type DefaultsConfig struct {
	TimeoutSec     int   `yaml:"timeout_sec"`
	MaxOutputBytes int64 `yaml:"max_output_bytes"`
}

// WorkspaceConfig describes how to set up the sandbox environment for the
// target workspace (working directory, PATH additions, env vars, etc.).
//
// Root is the workspace path used by the toolbox container (e.g. "/repos").
// LocalRoot overrides Root when falling back to a local sandbox on the host.
// Both are optional; when empty the loader checks $WORKSPACE_ROOT.
type WorkspaceConfig struct {
	Root           string            `yaml:"root"`
	LocalRoot      string            `yaml:"local_root"`
	Shell          string            `yaml:"shell"`
	TimeoutSec     int               `yaml:"timeout_sec"`
	MaxOutputBytes int64             `yaml:"max_output_bytes"`
	PathAdd        []string          `yaml:"path_add"`
	EnvFile        string            `yaml:"env_file"`
	Env            map[string]string `yaml:"env"`
}

// TestConfig holds optional smoke-test parameters for a tool.
// When present, tool-cli test uses these instead of the default --help probe.
type TestConfig struct {
	Args         string `yaml:"args"`
	ExpectExit   int    `yaml:"expect_exit"`
	ExpectOutput string `yaml:"expect_output"`
}

// ToolEntry declares a single CLI tool exposed by the workspace.
type ToolEntry struct {
	Name        string      `yaml:"name"`
	Binary      string      `yaml:"binary"`
	Description string      `yaml:"description"`
	Usage       string      `yaml:"usage"`
	Test        *TestConfig `yaml:"test,omitempty"`
}

// LoadManifest reads and parses a toolbox.yaml manifest file.
func LoadManifest(path string) (*Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("toolbox: read manifest %q: %w", path, err)
	}

	var m Manifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("toolbox: parse manifest %q: %w", path, err)
	}

	if m.Name == "" {
		return nil, fmt.Errorf("toolbox: manifest %q missing required 'name' field", path)
	}

	if m.Workspace.Shell == "" {
		m.Workspace.Shell = "/bin/bash"
	}
	if m.Workspace.TimeoutSec == 0 {
		m.Workspace.TimeoutSec = 60
	}
	if m.Workspace.MaxOutputBytes == 0 {
		m.Workspace.MaxOutputBytes = 65536
	}

	if m.Defaults.TimeoutSec == 0 {
		m.Defaults.TimeoutSec = m.Workspace.TimeoutSec
	}
	if m.Defaults.MaxOutputBytes == 0 {
		m.Defaults.MaxOutputBytes = m.Workspace.MaxOutputBytes
	}

	for i, t := range m.Tools {
		if t.Name == "" {
			return nil, fmt.Errorf("toolbox: manifest %q tool[%d] missing 'name'", path, i)
		}
		if t.Binary == "" {
			m.Tools[i].Binary = t.Name
		}
	}

	return &m, nil
}
