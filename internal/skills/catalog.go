package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Z-Ghostshell/ghost/internal/config"
)

// TestConfig holds optional test parameters for a skill.
// When present, skill-cli test uses these instead of a default probe prompt.
type TestConfig struct {
	Input        string // test prompt to send to the LLM
	ExpectOutput string // expected substring in the LLM response
}

// Skill is a single skill definition loaded from a SKILL.md file.
type Skill struct {
	Name        string
	Description string
	Knowledge   string             // markdown body injected into system prompt
	Tools       []string           // tool names this skill requires/grants
	Toolbox     *config.ToolboxRef // optional toolbox that provides the tools
	Dir         string             // path to skill directory (for support files)
	Test        *TestConfig        // optional test config from frontmatter
}

// Catalog holds all available skill definitions, loaded from one or more skills roots.
// It is read-only after construction and safe for concurrent use.
type Catalog struct {
	skills map[string]*Skill
}

// LoadCatalog scans one or more directories for subdirectories containing SKILL.md files.
// Later directories take precedence over earlier ones when the same skill name appears twice.
// Missing directories are skipped (same as task template loading).
func LoadCatalog(dirs ...string) (*Catalog, error) {
	c := &Catalog{skills: make(map[string]*Skill)}

	for _, skillsDir := range dirs {
		if strings.TrimSpace(skillsDir) == "" {
			continue
		}
		entries, err := os.ReadDir(skillsDir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("skills: read catalog dir %q: %w", skillsDir, err)
		}

		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			skillPath := filepath.Join(skillsDir, e.Name(), "SKILL.md")
			sk, err := parseSkillMD(skillPath, filepath.Join(skillsDir, e.Name()))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("skills: parse %q: %w", skillPath, err)
			}
			c.skills[sk.Name] = sk
		}
	}

	return c, nil
}

// Get returns a skill by name, or false if not found.
func (c *Catalog) Get(name string) (*Skill, bool) {
	sk, ok := c.skills[name]
	return sk, ok
}

// List returns all skills in the catalog.
func (c *Catalog) List() []*Skill {
	out := make([]*Skill, 0, len(c.skills))
	for _, sk := range c.skills {
		out = append(out, sk)
	}
	return out
}

// parseSkillMD reads a SKILL.md file and extracts YAML frontmatter + markdown body.
// Frontmatter is delimited by "---" lines. Supported fields:
//
//	name, description, tools (list), toolbox.source, toolbox.tools (list)
func parseSkillMD(path, dir string) (*Skill, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	content := string(data)
	fm, body := splitFrontmatter(content)

	sk := &Skill{
		Name:      filepath.Base(dir),
		Knowledge: strings.TrimSpace(body),
		Dir:       dir,
	}

	for _, line := range strings.Split(fm, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line == "---" {
			continue
		}

		idx := strings.IndexByte(line, ':')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		value := strings.TrimSpace(line[idx+1:])

		switch key {
		case "name":
			sk.Name = value
		case "description":
			sk.Description = value
		case "tools":
			sk.Tools = parseBracketList(value)
		case "toolbox":
			// nested block; will be filled by subsequent source/tools keys
			if sk.Toolbox == nil {
				sk.Toolbox = &config.ToolboxRef{}
			}
		case "source":
			if sk.Toolbox == nil {
				sk.Toolbox = &config.ToolboxRef{}
			}
			sk.Toolbox.Source = value
		}
	}

	// Parse indented sub-keys (toolbox.tools, test.input, test.expect_output)
	var parentKey string
	for _, line := range strings.Split(fm, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed == "---" {
			continue
		}

		indented := strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t")
		idx := strings.IndexByte(trimmed, ':')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(trimmed[:idx])
		value := strings.TrimSpace(trimmed[idx+1:])

		if !indented {
			if key == "toolbox" || key == "test" {
				parentKey = key
			} else {
				parentKey = ""
			}
			continue
		}

		switch parentKey {
		case "toolbox":
			if key == "tools" && sk.Toolbox != nil {
				sk.Toolbox.Tools = parseBracketList(value)
			}
		case "test":
			if sk.Test == nil {
				sk.Test = &TestConfig{}
			}
			switch key {
			case "input":
				sk.Test.Input = value
			case "expect_output":
				sk.Test.ExpectOutput = value
			}
		}
	}

	return sk, nil
}

// splitFrontmatter splits content delimited by "---" into frontmatter and body.
func splitFrontmatter(content string) (string, string) {
	if !strings.HasPrefix(strings.TrimSpace(content), "---") {
		return "", content
	}

	// Find the opening "---"
	start := strings.Index(content, "---")
	rest := content[start+3:]

	// Find the closing "---"
	end := strings.Index(rest, "---")
	if end < 0 {
		return "", content
	}

	fm := rest[:end]
	body := rest[end+3:]
	return fm, body
}

// parseBracketList parses "[a, b, c]" into ["a", "b", "c"].
func parseBracketList(s string) []string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "[")
	s = strings.TrimSuffix(s, "]")
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
