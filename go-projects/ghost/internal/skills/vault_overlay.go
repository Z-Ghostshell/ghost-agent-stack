package skills

import (
	"fmt"
	"strings"
)

const VaultUserSkillsCollection = "__user_skills"

// OverlayVaultSkills returns a catalog copy with vault-authored skills merged in.
// File-catalog skills win on name collision.
func OverlayVaultSkills(base *Catalog, vaultSkills []*Skill) *Catalog {
	if base == nil {
		base = &Catalog{skills: map[string]*Skill{}}
	}
	out := &Catalog{skills: make(map[string]*Skill, len(base.skills)+len(vaultSkills))}
	for name, sk := range base.skills {
		out.skills[name] = sk
	}
	for _, sk := range vaultSkills {
		if sk == nil || sk.Name == "" {
			continue
		}
		if _, exists := out.skills[sk.Name]; exists {
			continue
		}
		out.skills[sk.Name] = sk
	}
	return out
}

// ParseVaultSkillContent parses SKILL.md content from a vault document and
// rejects tool-granting frontmatter (knowledge-only vault skills).
func ParseVaultSkillContent(content string) (*Skill, error) {
	fm, _ := splitFrontmatter(content)
	lower := strings.ToLower(fm)
	if strings.Contains(lower, "toolbox:") || strings.Contains(lower, "tools:") {
		return nil, fmt.Errorf("vault skills cannot declare toolbox or tools frontmatter")
	}
	sk, err := parseSkillContent(content, "vault")
	if err != nil {
		return nil, err
	}
	sk.Tools = nil
	sk.Toolbox = nil
	if sk.Name == "" {
		return nil, fmt.Errorf("vault skill requires a name")
	}
	if strings.TrimSpace(sk.Description) == "" {
		return nil, fmt.Errorf("vault skill %q requires a description", sk.Name)
	}
	return sk, nil
}
