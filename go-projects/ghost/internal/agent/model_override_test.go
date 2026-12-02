package agent

import (
	"log/slog"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func newTestAgent(provider, model, whisperModel string) *Agent {
	cfg := types.AgentConfig{
		ID:           "test-agent",
		LLMProvider:  provider,
		LLMModel:     model,
		WhisperModel: whisperModel,
	}
	return &Agent{
		ID:     cfg.ID,
		Config: cfg,
		baseModel: ModelOverride{
			Provider:     cfg.LLMProvider,
			Model:        cfg.LLMModel,
			WhisperModel: cfg.WhisperModel,
		},
		log: slog.Default(),
	}
}

func TestEffectiveLLMProvider_NoOverride(t *testing.T) {
	t.Parallel()
	a := newTestAgent("gemini", "gemini-3-flash", "")
	if got := a.EffectiveLLMProvider(); got != "gemini" {
		t.Errorf("EffectiveLLMProvider() = %q, want %q", got, "gemini")
	}
}

func TestEffectiveLLMProvider_WithOverride(t *testing.T) {
	t.Parallel()
	a := newTestAgent("gemini", "gemini-3-flash", "")
	a.ApplyModelOverride(ModelOverride{Provider: "openai"})
	if got := a.EffectiveLLMProvider(); got != "openai" {
		t.Errorf("EffectiveLLMProvider() = %q, want %q", got, "openai")
	}
}

func TestEffectiveLLMModel_NoOverride(t *testing.T) {
	t.Parallel()
	a := newTestAgent("gemini", "gemini-3-flash", "")
	if got := a.EffectiveLLMModel(); got != "gemini-3-flash" {
		t.Errorf("EffectiveLLMModel() = %q, want %q", got, "gemini-3-flash")
	}
}

func TestEffectiveLLMModel_WithOverride(t *testing.T) {
	t.Parallel()
	a := newTestAgent("gemini", "gemini-3-flash", "")
	a.ApplyModelOverride(ModelOverride{Model: "gpt-5.4"})
	if got := a.EffectiveLLMModel(); got != "gpt-5.4" {
		t.Errorf("EffectiveLLMModel() = %q, want %q", got, "gpt-5.4")
	}
}

func TestEffectiveWhisperModel_FallsBackToLLMModel(t *testing.T) {
	t.Parallel()
	a := newTestAgent("gemini", "gemini-3-flash", "")
	if got := a.EffectiveWhisperModel(); got != "gemini-3-flash" {
		t.Errorf("EffectiveWhisperModel() = %q, want %q", got, "gemini-3-flash")
	}
}

func TestEffectiveWhisperModel_UsesConfigWhisperModel(t *testing.T) {
	t.Parallel()
	a := newTestAgent("gemini", "gemini-3-flash", "gemini-3-flash-lite")
	if got := a.EffectiveWhisperModel(); got != "gemini-3-flash-lite" {
		t.Errorf("EffectiveWhisperModel() = %q, want %q", got, "gemini-3-flash-lite")
	}
}

func TestEffectiveWhisperModel_OverrideTakesPrecedence(t *testing.T) {
	t.Parallel()
	a := newTestAgent("gemini", "gemini-3-flash", "gemini-3-flash-lite")
	a.ApplyModelOverride(ModelOverride{WhisperModel: "gpt-5-mini"})
	if got := a.EffectiveWhisperModel(); got != "gpt-5-mini" {
		t.Errorf("EffectiveWhisperModel() = %q, want %q", got, "gpt-5-mini")
	}
}

func TestResetModelOverride(t *testing.T) {
	t.Parallel()
	a := newTestAgent("gemini", "gemini-3-flash", "")
	a.ApplyModelOverride(ModelOverride{Provider: "openai", Model: "gpt-5.4"})

	if got := a.EffectiveLLMProvider(); got != "openai" {
		t.Errorf("before reset: EffectiveLLMProvider() = %q, want %q", got, "openai")
	}

	a.ResetModelOverride()

	if got := a.EffectiveLLMProvider(); got != "gemini" {
		t.Errorf("after reset: EffectiveLLMProvider() = %q, want %q", got, "gemini")
	}
	if got := a.EffectiveLLMModel(); got != "gemini-3-flash" {
		t.Errorf("after reset: EffectiveLLMModel() = %q, want %q", got, "gemini-3-flash")
	}
}

func TestModelOverrideSnapshot_NilWhenNoOverride(t *testing.T) {
	t.Parallel()
	a := newTestAgent("gemini", "gemini-3-flash", "")
	if got := a.ModelOverrideSnapshot(); got != nil {
		t.Errorf("ModelOverrideSnapshot() = %+v, want nil", got)
	}
}

func TestModelOverrideSnapshot_ReturnsOverride(t *testing.T) {
	t.Parallel()
	a := newTestAgent("gemini", "gemini-3-flash", "")
	a.ApplyModelOverride(ModelOverride{Provider: "anthropic", Model: "claude-sonnet-4"})
	got := a.ModelOverrideSnapshot()
	if got == nil {
		t.Fatal("ModelOverrideSnapshot() = nil, want non-nil")
		return
	}
	if got.Provider != "anthropic" {
		t.Errorf("Provider = %q, want %q", got.Provider, "anthropic")
	}
	if got.Model != "claude-sonnet-4" {
		t.Errorf("Model = %q, want %q", got.Model, "claude-sonnet-4")
	}
}

func TestBaseModelConfig_UnchangedAfterOverride(t *testing.T) {
	t.Parallel()
	a := newTestAgent("gemini", "gemini-3-flash", "gemini-whisper")
	a.ApplyModelOverride(ModelOverride{Provider: "openai", Model: "gpt-5"})

	base := a.BaseModelConfig()
	if base.Provider != "gemini" {
		t.Errorf("BaseModelConfig().Provider = %q, want %q", base.Provider, "gemini")
	}
	if base.Model != "gemini-3-flash" {
		t.Errorf("BaseModelConfig().Model = %q, want %q", base.Model, "gemini-3-flash")
	}
	if base.WhisperModel != "gemini-whisper" {
		t.Errorf("BaseModelConfig().WhisperModel = %q, want %q", base.WhisperModel, "gemini-whisper")
	}
}

func TestApplyModelOverride_MergesWithExisting(t *testing.T) {
	t.Parallel()
	a := newTestAgent("gemini", "gemini-3-flash", "")

	a.ApplyModelOverride(ModelOverride{Provider: "openai"})
	if got := a.EffectiveLLMProvider(); got != "openai" {
		t.Errorf("after first apply: Provider = %q, want %q", got, "openai")
	}
	if got := a.EffectiveLLMModel(); got != "gemini-3-flash" {
		t.Errorf("after first apply: Model = %q, want %q", got, "gemini-3-flash")
	}

	a.ApplyModelOverride(ModelOverride{Model: "gpt-5.4"})
	if got := a.EffectiveLLMProvider(); got != "openai" {
		t.Errorf("after second apply: Provider = %q, want %q", got, "openai")
	}
	if got := a.EffectiveLLMModel(); got != "gpt-5.4" {
		t.Errorf("after second apply: Model = %q, want %q", got, "gpt-5.4")
	}
}

func TestEffectiveProvider_NoOverride_ReturnsBaseProvider(t *testing.T) {
	t.Parallel()
	a := newTestAgent("gemini", "gemini-3-flash", "")
	// llmProvider and llmRegistry are nil in test agent
	p, err := a.effectiveProvider()
	if err != nil {
		t.Errorf("effectiveProvider() err = %v, want nil", err)
	}
	if p != nil {
		t.Errorf("effectiveProvider() = %v, want nil (base provider)", p)
	}
}

func TestEffectiveProvider_OverrideSameProvider_ReturnsBaseProvider(t *testing.T) {
	t.Parallel()
	a := newTestAgent("gemini", "gemini-3-flash", "")
	a.ApplyModelOverride(ModelOverride{Provider: "gemini", Model: "gemini-3-pro"})
	p, err := a.effectiveProvider()
	if err != nil {
		t.Errorf("effectiveProvider() err = %v, want nil", err)
	}
	if p != nil {
		t.Errorf("effectiveProvider() = %v, want nil (same provider)", p)
	}
}

func TestEffectiveLLM_GlobalOnly(t *testing.T) {
	t.Parallel()
	g := &ModelOverride{Model: "gemini-3.1-pro-preview"}
	a := newTestAgent("gemini", "gemini-3-flash", "")
	a.globalModelOverride = func() *ModelOverride { return g }
	if got := a.EffectiveLLMProvider(); got != "gemini" {
		t.Errorf("EffectiveLLMProvider() = %q, want gemini", got)
	}
	if got := a.EffectiveLLMModel(); got != "gemini-3.1-pro-preview" {
		t.Errorf("EffectiveLLMModel() = %q, want gemini-3.1-pro-preview", got)
	}
}

func TestEffectiveLLM_PerAgentBeatsGlobal(t *testing.T) {
	t.Parallel()
	g := &ModelOverride{Provider: "gemini", Model: "gemini-3.1-pro-preview"}
	a := newTestAgent("gemini", "gemini-3-flash", "")
	a.globalModelOverride = func() *ModelOverride { return g }
	a.ApplyModelOverride(ModelOverride{Model: "gemini-3-flash"})
	if got := a.EffectiveLLMModel(); got != "gemini-3-flash" {
		t.Errorf("EffectiveLLMModel() = %q, want gemini-3-flash", got)
	}
}

func TestApplyModelOverride_BaseIncludesGlobal(t *testing.T) {
	t.Parallel()
	g := &ModelOverride{Provider: "gemini", Model: "gemini-3.1-pro-preview"}
	a := newTestAgent("gemini", "gemini-3-flash", "")
	a.globalModelOverride = func() *ModelOverride { return g }
	a.ApplyModelOverride(ModelOverride{Model: "gemini-3-flash"})
	// Second patch only model: provider should stay from merged base (global pro-preview's provider + model chain)
	a.ApplyModelOverride(ModelOverride{Model: "gemini-3-flash-lite"})
	snap := a.ModelOverrideSnapshot()
	if snap == nil {
		t.Fatal("expected per-agent override")
		return
	}
	if snap.Provider != "gemini" {
		t.Errorf("Provider = %q, want gemini", snap.Provider)
	}
	if snap.Model != "gemini-3-flash-lite" {
		t.Errorf("Model = %q, want gemini-3-flash-lite", snap.Model)
	}
}
