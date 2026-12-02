package types_test

import (
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestEffectiveMaxTokens(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		maxTokens int
		want      int
	}{
		{"zero returns default", 0, 4096},
		{"negative returns default", -1, 4096},
		{"positive returns value", 8192, 8192},
		{"one returns value", 1, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := types.AgentConfig{MaxTokens: tt.maxTokens}
			if got := cfg.EffectiveMaxTokens(); got != tt.want {
				t.Errorf("EffectiveMaxTokens() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestEffectiveTemperature(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		temp float64
		want float64
	}{
		{"zero returns default", 0, 0.7},
		{"negative returns default", -0.5, 0.7},
		{"positive returns value", 1.0, 1.0},
		{"small positive returns value", 0.1, 0.1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := types.AgentConfig{Temperature: tt.temp}
			if got := cfg.EffectiveTemperature(); got != tt.want {
				t.Errorf("EffectiveTemperature() = %f, want %f", got, tt.want)
			}
		})
	}
}
