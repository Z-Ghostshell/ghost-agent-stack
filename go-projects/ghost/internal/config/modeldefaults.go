package config

import (
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	ModelTierLite     = "default_lite"
	ModelTierStandard = "default_standard"
	ModelTierHigh     = "default_high"
)

// ModelDefaults maps a provider name to tier name to concrete model id.
// Keys match config.md provider values: openai, gemini, anthropic.
type ModelDefaults map[string]map[string]string

// IsModelTier reports whether s is a tier name rather than a concrete model id.
func IsModelTier(s string) bool {
	switch strings.TrimSpace(s) {
	case ModelTierLite, ModelTierStandard, ModelTierHigh:
		return true
	default:
		return false
	}
}

// LoadModelDefaults reads architect/model-defaults.yaml.
func LoadModelDefaults(path string) (ModelDefaults, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read model defaults %s: %w", path, err)
	}
	var defaults ModelDefaults
	if err := yaml.Unmarshal(data, &defaults); err != nil {
		return nil, fmt.Errorf("parse model defaults %s: %w", path, err)
	}
	return defaults, nil
}

// Resolve maps a tier to the concrete model id for provider.
// Any other value, including empty, is a pin and is returned unchanged.
// A tier with no provider row or an empty id is an error.
func (d ModelDefaults) Resolve(provider, model string) (string, error) {
	model = strings.TrimSpace(model)
	if !IsModelTier(model) {
		return model, nil
	}
	provider = strings.ToLower(strings.TrimSpace(provider))
	if len(d) == 0 {
		return "", fmt.Errorf("model tier %q requires architect/model-defaults.yaml", model)
	}
	row, ok := d[provider]
	if !ok {
		return "", fmt.Errorf("model tier %q has no provider %q in model-defaults.yaml", model, provider)
	}
	got := strings.TrimSpace(row[model])
	if got == "" {
		return "", fmt.Errorf("model tier %q is unset for provider %q in model-defaults.yaml", model, provider)
	}
	return got, nil
}
