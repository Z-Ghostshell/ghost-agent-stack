package control

import (
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
)

func TestSkillAllowedByAgentMD(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		agentMD config.AgentMD
		skill   string
		want    bool
	}{
		{
			name:  "legacy unrestricted",
			skill: "optional-skill",
			want:  true,
		},
		{
			name: "listed optional skill",
			agentMD: config.AgentMD{
				HasAvailableSkills: true,
				AvailableSkills:    []string{"optional-skill"},
			},
			skill: "optional-skill",
			want:  true,
		},
		{
			name: "unlisted optional skill",
			agentMD: config.AgentMD{
				HasAvailableSkills: true,
				AvailableSkills:    []string{"other-skill"},
			},
			skill: "optional-skill",
			want:  false,
		},
		{
			name: "core skill",
			agentMD: config.AgentMD{
				HasAvailableSkills: true,
				CoreSkills:         []string{"core-skill"},
			},
			skill: "core-skill",
			want:  true,
		},
		{
			name: "legacy default skill",
			agentMD: config.AgentMD{
				HasAvailableSkills: true,
				DefaultSkills:      []string{"default-skill"},
			},
			skill: "default-skill",
			want:  true,
		},
		{
			name: "explicit empty available list",
			agentMD: config.AgentMD{
				HasAvailableSkills: true,
			},
			skill: "optional-skill",
			want:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := skillAllowedByAgentMD(tt.agentMD, tt.skill); got != tt.want {
				t.Fatalf("skillAllowedByAgentMD() = %v, want %v", got, tt.want)
			}
		})
	}
}
