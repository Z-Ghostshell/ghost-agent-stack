package tasks

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// IntakeField describes a single structured field in an intake schema.
type IntakeField struct {
	Name        string `json:"name"`
	Type        string `json:"type"` // "string", "string[]", "number", "boolean"
	Required    bool   `json:"required"`
	Prompt      string `json:"prompt,omitempty"` // question to ask the user
	Description string `json:"description,omitempty"`
}

// TaskTemplate is a single task template loaded from a task.md file.
type TaskTemplate struct {
	Name        string
	Description string
	Body        string // markdown body returned by task.get
	Dir         string // path to template directory
	MaxAttempts int    // 0 means use system default

	HasIntake    bool           // true when intake.md exists in the template directory
	IntakeFields []*IntakeField // structured fields parsed from intake.md frontmatter
	IntakeBody   string         // markdown body of intake.md (agent-facing guidance)
}

// RequiredIntakeFields returns the names of required intake fields.
func (t *TaskTemplate) RequiredIntakeFields() []string {
	var names []string
	for _, f := range t.IntakeFields {
		if f.Required {
			names = append(names, f.Name)
		}
	}
	return names
}

// MissingIntakeFields returns required field names not present in the given data.
func (t *TaskTemplate) MissingIntakeFields(data map[string]any) []string {
	var missing []string
	for _, f := range t.IntakeFields {
		if !f.Required {
			continue
		}
		v, ok := data[f.Name]
		if !ok || v == nil {
			missing = append(missing, f.Name)
			continue
		}
		if s, isStr := v.(string); isStr && s == "" {
			missing = append(missing, f.Name)
		}
	}
	return missing
}

// Catalog holds all available task template definitions.
// It is read-only after construction and safe for concurrent use.
type Catalog struct {
	templates map[string]*TaskTemplate
}

// LoadCatalog scans one or more directories for subdirectories containing
// task.md files. Later directories take precedence over earlier ones
// (per-world overrides global).
func LoadCatalog(dirs ...string) (*Catalog, error) {
	c := &Catalog{templates: make(map[string]*TaskTemplate)}

	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("tasks: read catalog dir %q: %w", dir, err)
		}

		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			taskDir := filepath.Join(dir, e.Name())
			tmplPath := filepath.Join(taskDir, "task.md")
			t, err := parseTaskMD(tmplPath, taskDir)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("tasks: parse %q: %w", tmplPath, err)
			}

			intakePath := filepath.Join(taskDir, "intake.md")
			if fields, body, iErr := parseIntakeMD(intakePath); iErr == nil {
				t.HasIntake = true
				t.IntakeFields = fields
				t.IntakeBody = body
			} else if !os.IsNotExist(iErr) {
				return nil, fmt.Errorf("tasks: parse intake %q: %w", intakePath, iErr)
			}

			c.templates[t.Name] = t
		}
	}

	return c, nil
}

// Get returns a task template by name, or false if not found.
func (c *Catalog) Get(name string) (*TaskTemplate, bool) {
	t, ok := c.templates[name]
	return t, ok
}

// BodyExpander transforms a task body string, e.g. by expanding template
// directives. The name argument identifies the task for error reporting.
type BodyExpander func(name, content string) (string, error)

// ExpandBodies applies expand to every template's Body (and IntakeBody).
// Call once after loading to resolve snippet includes.
func (c *Catalog) ExpandBodies(expand BodyExpander) error {
	for name, t := range c.templates {
		body, err := expand(name, t.Body)
		if err != nil {
			return fmt.Errorf("task %q body: %w", name, err)
		}
		t.Body = body

		if t.IntakeBody != "" {
			ib, err := expand(name+"/intake", t.IntakeBody)
			if err != nil {
				return fmt.Errorf("task %q intake: %w", name, err)
			}
			t.IntakeBody = ib
		}
	}
	return nil
}

// List returns all task templates in the catalog.
func (c *Catalog) List() []*TaskTemplate {
	out := make([]*TaskTemplate, 0, len(c.templates))
	for _, t := range c.templates {
		out = append(out, t)
	}
	return out
}

// parseTaskMD reads a task.md file and extracts optional YAML frontmatter + markdown body.
func parseTaskMD(path, dir string) (*TaskTemplate, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	content := string(data)
	fm, body := splitFrontmatter(content)

	t := &TaskTemplate{
		Name: filepath.Base(dir),
		Body: strings.TrimSpace(body),
		Dir:  dir,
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
			t.Name = value
		case "description":
			t.Description = value
		case "max_attempts":
			if n, err := strconv.Atoi(value); err == nil && n > 0 {
				t.MaxAttempts = n
			}
		}
	}

	return t, nil
}

// splitFrontmatter splits content delimited by "---" into frontmatter and body.
func splitFrontmatter(content string) (string, string) {
	if !strings.HasPrefix(strings.TrimSpace(content), "---") {
		return "", content
	}

	start := strings.Index(content, "---")
	rest := content[start+3:]

	end := strings.Index(rest, "---")
	if end < 0 {
		return "", content
	}

	fm := rest[:end]
	body := rest[end+3:]
	return fm, body
}

// parseIntakeMD reads an intake.md file and extracts the field schema from
// YAML frontmatter. The frontmatter uses a simple line-based format:
//
//	---
//	fields:
//	  - name: style
//	    type: string
//	    required: true
//	    prompt: "What visual style do you want?"
//	  - name: notes
//	    type: string
//	    required: false
//	---
//
// Returns the parsed fields, the markdown body, or an error.
func parseIntakeMD(path string) ([]*IntakeField, string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}

	fm, body := splitFrontmatter(string(data))
	fields := parseIntakeFields(fm)
	return fields, strings.TrimSpace(body), nil
}

// parseIntakeFields parses a simple YAML-like frontmatter block for intake fields.
// Each field is introduced by "  - name:" and subsequent indented lines set
// type, required, prompt, and description.
func parseIntakeFields(fm string) []*IntakeField {
	var fields []*IntakeField
	var cur *IntakeField

	for _, line := range strings.Split(fm, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed == "fields:" {
			continue
		}

		if strings.HasPrefix(trimmed, "- name:") {
			if cur != nil {
				fields = append(fields, cur)
			}
			cur = &IntakeField{
				Name: strings.TrimSpace(strings.TrimPrefix(trimmed, "- name:")),
				Type: "string",
			}
			continue
		}

		if cur == nil {
			continue
		}

		if idx := strings.IndexByte(trimmed, ':'); idx > 0 {
			key := strings.TrimSpace(trimmed[:idx])
			value := strings.TrimSpace(trimmed[idx+1:])
			value = strings.Trim(value, "\"'")

			switch key {
			case "type":
				cur.Type = value
			case "required":
				cur.Required = value == "true"
			case "prompt":
				cur.Prompt = value
			case "description":
				cur.Description = value
			}
		}
	}
	if cur != nil {
		fields = append(fields, cur)
	}
	return fields
}
