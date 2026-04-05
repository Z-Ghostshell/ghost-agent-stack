package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ConfigDir returns the directory used to discover world YAML files (GHOST_CONFIG_DIR or "config").
func ConfigDir() string {
	if v := strings.TrimSpace(os.Getenv("GHOST_CONFIG_DIR")); v != "" {
		return filepath.Clean(v)
	}
	return "config"
}

// ResolveConfigFile joins configDir with a relative YAML path and ensures the result stays under configDir.
func ResolveConfigFile(configDir, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", fmt.Errorf("empty config path")
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("absolute paths are not allowed")
	}
	if strings.Contains(rel, "..") {
		return "", fmt.Errorf("path must not contain parent directory references")
	}
	clean := filepath.Clean(rel)
	if strings.HasPrefix(clean, "..") {
		return "", fmt.Errorf("invalid path")
	}
	base := filepath.Clean(configDir)
	full := filepath.Join(base, clean)
	relOut, err := filepath.Rel(base, full)
	if err != nil || strings.HasPrefix(relOut, "..") {
		return "", fmt.Errorf("path escapes config directory")
	}
	lower := strings.ToLower(full)
	if !strings.HasSuffix(lower, ".yaml") && !strings.HasSuffix(lower, ".yml") {
		return "", fmt.Errorf("config file must be .yaml or .yml")
	}
	return full, nil
}
