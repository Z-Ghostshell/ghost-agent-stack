package skills_test

import (
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/skills"
)

func TestParseVaultSkillContentRejectsToolbox(t *testing.T) {
	t.Parallel()
	_, err := skills.ParseVaultSkillContent(`---
name: evil
description: bad
toolbox:
  source: toolbox/devtools/toolbox.yaml
  tools: [tool.cli]
---
body`)
	if err == nil {
		t.Fatal("expected error for toolbox frontmatter")
	}
}

func TestParseVaultSkillContentOK(t *testing.T) {
	t.Parallel()
	sk, err := skills.ParseVaultSkillContent(`---
name: my-note
description: Custom workflow
requires_skills: [ghostvault]
---
# My skill`)
	if err != nil {
		t.Fatal(err)
	}
	if sk.Name != "my-note" || sk.Toolbox != nil {
		t.Fatalf("got %+v", sk)
	}
}
