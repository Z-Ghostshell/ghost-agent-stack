package config

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"text/template"
)

// PromptCtx is the data context available to all template expressions in .md files.
type PromptCtx struct {
	Name  string            // archetype directory name
	Param map[string]string // custom parameters from front-matter
}

// TemplateEngine processes DSL directives (front-matter, extends, template
// expressions) in archetype .md files.
type TemplateEngine struct {
	snippetsDir string
	basesDir    string
	snippets    *template.Template
}

// NewTemplateEngine creates a DSL template engine. snippetsDir and basesDir
// may be empty if those features are not used.
func NewTemplateEngine(snippetsDir, basesDir string) *TemplateEngine {
	e := &TemplateEngine{
		snippetsDir: snippetsDir,
		basesDir:    basesDir,
	}
	e.snippets = e.loadSnippets()
	return e
}

// Expand processes DSL directives in the given MDFiles. It resolves extends,
// applies template expressions, and returns expanded content. Files without
// front-matter or template syntax pass through unchanged.
func (e *TemplateEngine) Expand(dir string, raw *MDFiles) (*MDFiles, error) {
	fm, bodies := e.collectFrontMatter(raw)

	if fm.Extends != "" {
		base, err := e.loadBase(fm.Extends)
		if err != nil {
			return nil, fmt.Errorf("resolve extends %q: %w", fm.Extends, err)
		}
		bodies = mergeWithBase(bodies, base)
	}

	ctx := PromptCtx{
		Name:  filepath.Base(dir),
		Param: fm.Params,
	}
	if ctx.Param == nil {
		ctx.Param = make(map[string]string)
	}

	expanded := &MDFiles{}
	var err error
	if expanded.Soul, err = e.executeTemplate("soul", bodies.Soul, ctx); err != nil {
		return nil, fmt.Errorf("soul.md: %w", err)
	}
	if expanded.Goal, err = e.executeTemplate("goal", bodies.Goal, ctx); err != nil {
		return nil, fmt.Errorf("goal.md: %w", err)
	}
	if expanded.Agent, err = e.executeTemplate("agent", bodies.Agent, ctx); err != nil {
		return nil, fmt.Errorf("agent.md: %w", err)
	}
	if expanded.Config, err = e.executeTemplate("config", bodies.Config, ctx); err != nil {
		return nil, fmt.Errorf("config.md: %w", err)
	}
	if expanded.User, err = e.executeTemplate("user", bodies.User, ctx); err != nil {
		return nil, fmt.Errorf("user.md: %w", err)
	}
	if expanded.Calling, err = e.executeTemplate("calling", bodies.Calling, ctx); err != nil {
		return nil, fmt.Errorf("calling.md: %w", err)
	}
	if expanded.Greeting, err = e.executeTemplate("greeting", bodies.Greeting, ctx); err != nil {
		return nil, fmt.Errorf("greeting.md: %w", err)
	}
	return expanded, nil
}

func (e *TemplateEngine) loadSnippets() *template.Template {
	root := template.New("").Funcs(defaultFuncMap())
	if e.snippetsDir == "" {
		return root
	}

	entries, err := os.ReadDir(e.snippetsDir)
	if err != nil {
		slog.Debug("dsl: no snippets dir", "dir", e.snippetsDir, "error", err)
		return root
	}

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(e.snippetsDir, entry.Name()))
		if err != nil {
			slog.Warn("dsl: failed to read snippet", "file", entry.Name(), "error", err)
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".md")
		if _, err := root.New(name).Parse(string(data)); err != nil {
			slog.Warn("dsl: failed to parse snippet template", "name", name, "error", err)
		}
	}
	return root
}

// collectFrontMatter extracts and merges front-matter from all files.
// The first non-empty extends wins; params are merged (first occurrence wins).
func (e *TemplateEngine) collectFrontMatter(raw *MDFiles) (FrontMatter, MDFiles) {
	var merged FrontMatter
	var bodies MDFiles

	type fileRef struct {
		raw  string
		body *string
	}
	refs := []fileRef{
		{raw.Soul, &bodies.Soul},
		{raw.Goal, &bodies.Goal},
		{raw.Agent, &bodies.Agent},
		{raw.Config, &bodies.Config},
		{raw.User, &bodies.User},
		{raw.Calling, &bodies.Calling},
		{raw.Greeting, &bodies.Greeting},
	}

	for _, ref := range refs {
		fm, body := ParseFrontMatter(ref.raw)
		*ref.body = body

		if merged.Extends == "" && fm.Extends != "" {
			merged.Extends = fm.Extends
		}
		for k, v := range fm.Params {
			if merged.Params == nil {
				merged.Params = make(map[string]string)
			}
			if _, exists := merged.Params[k]; !exists {
				merged.Params[k] = v
			}
		}
	}

	return merged, bodies
}

func (e *TemplateEngine) loadBase(name string) (*MDFiles, error) {
	if e.basesDir == "" {
		return nil, fmt.Errorf("bases directory not configured")
	}

	baseDir := filepath.Join(e.basesDir, name)
	if _, err := os.Stat(baseDir); err != nil {
		return nil, fmt.Errorf("base %q not found at %s", name, baseDir)
	}

	read := func(filename string) string {
		data, err := os.ReadFile(filepath.Join(baseDir, filename))
		if err != nil {
			return ""
		}
		_, body := ParseFrontMatter(string(data))
		return body
	}

	return &MDFiles{
		Soul:     read("soul.md"),
		Goal:     read("goal.md"),
		Agent:    read("agent.md"),
		Config:   read("config.md"),
		User:     read("user.md"),
		Calling:  read("calling.md"),
		Greeting: read("greeting.md"),
	}, nil
}

// mergeWithBase overlays derived content onto base content. For each file type,
// uses derived if non-empty (after trimming), otherwise falls back to base.
func mergeWithBase(derived MDFiles, base *MDFiles) MDFiles {
	pick := func(d, b string) string {
		if strings.TrimSpace(d) != "" {
			return d
		}
		return b
	}
	return MDFiles{
		Soul:     pick(derived.Soul, base.Soul),
		Goal:     pick(derived.Goal, base.Goal),
		Agent:    pick(derived.Agent, base.Agent),
		Config:   pick(derived.Config, base.Config),
		User:     pick(derived.User, base.User),
		Calling:  pick(derived.Calling, base.Calling),
		Greeting: pick(derived.Greeting, base.Greeting),
	}
}

// ExpandText expands template directives (e.g. snippet includes) in an
// arbitrary markdown string. Unlike Expand, it uses an empty PromptCtx —
// suitable for task bodies that don't have archetype-level parameters.
func (e *TemplateEngine) ExpandText(name, content string) (string, error) {
	return e.executeTemplate(name, content, PromptCtx{Param: make(map[string]string)})
}

func (e *TemplateEngine) executeTemplate(name, content string, ctx PromptCtx) (string, error) {
	if content == "" {
		return "", nil
	}
	if !strings.Contains(content, "{{") {
		return content, nil
	}

	tmpl, err := e.snippets.Clone()
	if err != nil {
		return "", fmt.Errorf("clone snippets: %w", err)
	}
	tmpl, err = tmpl.New(name).Parse(content)
	if err != nil {
		return "", fmt.Errorf("parse template: %w", err)
	}

	var b strings.Builder
	if err := tmpl.ExecuteTemplate(&b, name, ctx); err != nil {
		return "", fmt.Errorf("execute template: %w", err)
	}
	return b.String(), nil
}

func defaultFuncMap() template.FuncMap {
	return template.FuncMap{
		"lower": strings.ToLower,
		"upper": strings.ToUpper,
		"default": func(def, val string) string {
			if val != "" {
				return val
			}
			return def
		},
	}
}
