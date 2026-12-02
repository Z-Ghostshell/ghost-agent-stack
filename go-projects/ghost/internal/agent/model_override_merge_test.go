package agent

import (
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestEffectiveBaseFromConfig_WithGlobal(t *testing.T) {
	t.Parallel()
	cfg := types.AgentConfig{
		LLMProvider: "gemini",
		LLMModel:    "gemini-3-flash",
	}
	g := &ModelOverride{Model: "gemini-3-pro"}
	got := EffectiveBaseFromConfig(cfg, g)
	if got.Model != "gemini-3-pro" || got.Provider != "gemini" {
		t.Fatalf("EffectiveBaseFromConfig() = %+v", got)
	}
}

func TestMergeModelOverrideLayers(t *testing.T) {
	t.Parallel()
	base := ModelOverride{Provider: "gemini", Model: "m1", WhisperModel: "w1"}
	cur := &ModelOverride{Model: "m2"}
	patch := ModelOverride{WhisperModel: "w3"}
	got := MergeModelOverrideLayers(base, cur, patch)
	if got.Provider != "gemini" || got.Model != "m2" || got.WhisperModel != "w3" {
		t.Fatalf("MergeModelOverrideLayers() = %+v", got)
	}
}

func TestMergeGlobalPatch(t *testing.T) {
	t.Parallel()
	cur := &ModelOverride{Provider: "openai", Model: "gpt-5"}
	got := MergeGlobalPatch(cur, ModelOverride{Model: "gpt-5-mini"})
	if got.Provider != "openai" || got.Model != "gpt-5-mini" {
		t.Fatalf("MergeGlobalPatch() = %+v", got)
	}
}
