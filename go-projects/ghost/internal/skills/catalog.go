package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
)

// TestConfig holds optional test parameters for a skill.
// When present, skill-cli test uses these instead of a default probe prompt.
type TestConfig struct {
	Input        string // test prompt to send to the LLM
	ExpectOutput string // expected substring in the LLM response
}

// Skill is a single skill definition loaded from a SKILL.md file.
type Skill struct {
	Name           string
	Description    string
	Knowledge      string             // markdown body injected into system prompt
	Tools          []string           // tool names this skill requires/grants
	RequiresSkills []string           // other catalog skills that must be acquired first
	Toolbox        *config.ToolboxRef // optional toolbox that provides the tools
	Dir            string             // path to skill directory (for support files)
	Test           *TestConfig        // optional test config from frontmatter
}

// Catalog holds all available skill definitions, loaded from one or more skills roots.
// It is read-only after construction and safe for concurrent use.
type Catalog struct {
	skills map[string]*Skill
}

// CatalogRoot is one skills directory with optional filtering of subdirectory names
// (the folder name, which usually matches the skill name in SKILL.md frontmatter).
// Include and Exclude apply only to this root. When Include is non-empty, only those
// names are considered; Exclude removes names after that (or from all subdirs when Include is empty).
type CatalogRoot struct {
	Path    string
	Include []string
	Exclude []string
}

// LoadCatalogFromDirs scans unfiltered directories in order (backward-compatible helper).
// Later directories take precedence over earlier ones when the same skill name appears twice.
func LoadCatalogFromDirs(dirs ...string) (*Catalog, error) {
	roots := make([]CatalogRoot, 0, len(dirs))
	for _, d := range dirs {
		roots = append(roots, CatalogRoot{Path: d})
	}
	return LoadCatalog(roots...)
}

// LoadCatalog scans one or more catalog roots for subdirectories containing SKILL.md files.
// Later roots take precedence over earlier ones when the same skill name appears twice.
// Missing directories are skipped (same as task template loading).
func LoadCatalog(roots ...CatalogRoot) (*Catalog, error) {
	c := &Catalog{skills: make(map[string]*Skill)}

	for _, root := range roots {
		skillsDir := strings.TrimSpace(root.Path)
		if skillsDir == "" {
			continue
		}
		entries, err := os.ReadDir(skillsDir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("skills: read catalog dir %q: %w", skillsDir, err)
		}

		includeSet := stringSliceSet(root.Include)
		excludeSet := stringSliceSet(root.Exclude)

		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			if len(includeSet) > 0 && !includeSet[name] {
				continue
			}
			if len(excludeSet) > 0 && excludeSet[name] {
				continue
			}
			skillPath := filepath.Join(skillsDir, name, "SKILL.md")
			sk, err := parseSkillMD(skillPath, filepath.Join(skillsDir, name))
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

func stringSliceSet(ss []string) map[string]bool {
	if len(ss) == 0 {
		return nil
	}
	m := make(map[string]bool, len(ss))
	for _, s := range ss {
		s = strings.TrimSpace(s)
		if s != "" {
			m[s] = true
		}
	}
	if len(m) == 0 {
		return nil
	}
	return m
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
	return parseSkillContent(string(data), dir)
}

func parseSkillContent(content, dir string) (*Skill, error) {
	fm, body := splitFrontmatter(content)

	sk := &Skill{
		Name:      filepath.Base(dir),
		Knowledge: strings.TrimSpace(body),
		Dir:       dir,
	}

	fmLines := strings.Split(fm, "\n")
	for i := 0; i < len(fmLines); i++ {
		line := fmLines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed == "---" {
			continue
		}

		idx := strings.IndexByte(trimmed, ':')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(trimmed[:idx])
		value := strings.TrimSpace(trimmed[idx+1:])

		switch key {
		case "name":
			sk.Name = value
		case "description":
			if isYAMLBlockScalarHeader(value) {
				cont, next := parseIndentedScalarLines(fmLines, i+1)
				i = next - 1 // loop will i++
				sk.Description = joinBlockScalar(value, cont)
			} else {
				sk.Description = value
			}
		case "tools":
			sk.Tools = parseBracketList(value)
		case "requires_skills":
			sk.RequiresSkills = parseBracketList(value)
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

// isYAMLBlockScalarHeader reports whether the value after "description:" starts
// a YAML block scalar (| or >, optionally with chomping indicators).
func isYAMLBlockScalarHeader(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" {
		return false
	}
	if v[0] != '|' && v[0] != '>' {
		return false
	}
	// "|", "|-", "|+", ">", ">-", ">+", or multi-line indicator alone
	for _, r := range v[1:] {
		if r != '-' && r != '+' && r != ' ' && r != '\t' {
			return false
		}
	}
	return true
}

// parseIndentedScalarLines collects YAML block-scalar continuation lines (more
// indented than the document root) until a non-indented line or EOF.
func parseIndentedScalarLines(lines []string, start int) (content []string, nextIndex int) {
	i := start
	for i < len(lines) {
		raw := lines[i]
		if raw == "" {
			i++
			continue
		}
		if strings.HasPrefix(raw, "  ") || strings.HasPrefix(raw, "\t") {
			content = append(content, strings.TrimSpace(raw))
			i++
			continue
		}
		break
	}
	return content, i
}

// joinBlockScalar folds literal (|) or folded (>) block content into a single
// briefing string. Matches common SKILL.md usage: folded paragraphs join with a
// space; literal blocks join with newlines (rare for descriptions).
func joinBlockScalar(header string, parts []string) string {
	header = strings.TrimSpace(header)
	sep := " "
	if strings.HasPrefix(header, "|") {
		sep = "\n"
	}
	return strings.TrimSpace(strings.Join(parts, sep))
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
