package agent

import (
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// EffectiveBaseFromConfig merges config.md LLM fields with the global patch (when set).
// Mirrors effectiveBaseWithoutPerAgent without an Agent receiver.
func EffectiveBaseFromConfig(cfg types.AgentConfig, global *ModelOverride) ModelOverride {
	prov := cfg.LLMProvider
	mod := cfg.LLMModel
	if global != nil {
		if global.Provider != "" {
			prov = global.Provider
		}
		if global.Model != "" {
			mod = global.Model
		}
	}
	var wh string
	if global != nil && global.WhisperModel != "" {
		wh = global.WhisperModel
	} else if s := strings.TrimSpace(cfg.WhisperModel); s != "" {
		wh = s
	} else {
		wh = mod
	}
	return ModelOverride{Provider: prov, Model: mod, WhisperModel: wh}
}

// MergeModelOverrideLayers applies cur and patch on top of base, matching ApplyModelOverride.
func MergeModelOverrideLayers(base ModelOverride, cur *ModelOverride, patch ModelOverride) ModelOverride {
	merged := base
	if cur != nil {
		if cur.Provider != "" {
			merged.Provider = cur.Provider
		}
		if cur.Model != "" {
			merged.Model = cur.Model
		}
		if cur.WhisperModel != "" {
			merged.WhisperModel = cur.WhisperModel
		}
	}
	if patch.Provider != "" {
		merged.Provider = patch.Provider
	}
	if patch.Model != "" {
		merged.Model = patch.Model
	}
	if patch.WhisperModel != "" {
		merged.WhisperModel = patch.WhisperModel
	}
	return merged
}

// MergeGlobalPatch merges a partial global patch onto cur (may be nil), matching PatchGlobalModel.
func MergeGlobalPatch(cur *ModelOverride, patch ModelOverride) ModelOverride {
	merged := ModelOverride{}
	if cur != nil {
		merged = *cur
	}
	if patch.Provider != "" {
		merged.Provider = patch.Provider
	}
	if patch.Model != "" {
		merged.Model = patch.Model
	}
	if patch.WhisperModel != "" {
		merged.WhisperModel = patch.WhisperModel
	}
	return merged
}
