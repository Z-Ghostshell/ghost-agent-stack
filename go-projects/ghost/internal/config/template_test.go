package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
)

// ---------------------------------------------------------------------------
// TemplateEngine.Expand — passthrough / no-op
// ---------------------------------------------------------------------------

func TestExpand_PlainPassthrough(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")

	raw := &config.MDFiles{
		Soul:   "# Soul\n\nPlain text.\n",
		Goal:   "# Goal\n\nDo things.\n",
		Agent:  "# Agent\nHow to use tools.",
		Config: "provider: gemini\nmodel: flash",
		User:   "user prompt",
	}

	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != raw.Soul {
		t.Errorf("Soul changed")
	}
	if expanded.Goal != raw.Goal {
		t.Errorf("Goal changed")
	}
	if expanded.Agent != raw.Agent {
		t.Errorf("Agent changed")
	}
	if expanded.Config != raw.Config {
		t.Errorf("Config changed")
	}
	if expanded.User != raw.User {
		t.Errorf("User changed")
	}
}

func TestExpand_EmptyFiles(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")

	raw := &config.MDFiles{}
	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "" || expanded.Goal != "" || expanded.Agent != "" || expanded.Config != "" || expanded.User != "" || expanded.Greeting != "" {
		t.Error("expected all fields empty")
	}
}

// ---------------------------------------------------------------------------
// Param substitution
// ---------------------------------------------------------------------------

func TestExpand_ParamSubstitution(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")

	raw := &config.MDFiles{
		Soul: "---\nparams:\n  name: TestAgent\n  domain: testing\n---\n" +
			"name: {{ .Param.name }}\ndomain: {{ .Param.domain }}\n",
	}

	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "name: TestAgent\ndomain: testing\n" {
		t.Errorf("Soul = %q", expanded.Soul)
	}
}

func TestExpand_GreetingTemplateExpansion(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")

	raw := &config.MDFiles{
		Soul:     "---\nparams:\n  name: TestBot\n  role_title: helper\n---\nSoul text\n",
		Greeting: "Hi! I'm {{ .Param.name }}, your {{ .Param.role_title }}.\n",
	}

	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Greeting != "Hi! I'm TestBot, your helper.\n" {
		t.Errorf("Greeting = %q", expanded.Greeting)
	}
}

func TestExpand_EmptyGreeting(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")

	raw := &config.MDFiles{
		Soul: "---\nparams:\n  name: Bot\n---\nSoul: {{ .Param.name }}\n",
	}

	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Greeting != "" {
		t.Errorf("Greeting = %q, want empty", expanded.Greeting)
	}
}

func TestExpand_ParamInMultipleFiles(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")

	raw := &config.MDFiles{
		Soul: "---\nparams:\n  name: Bot\n---\nSoul: {{ .Param.name }}\n",
		Goal: "Goal: {{ .Param.name }}\n",
	}

	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "Soul: Bot\n" {
		t.Errorf("Soul = %q", expanded.Soul)
	}
	if expanded.Goal != "Goal: Bot\n" {
		t.Errorf("Goal = %q", expanded.Goal)
	}
}

func TestExpand_ParamsMergedFromMultipleFiles(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")

	raw := &config.MDFiles{
		Soul:  "---\nparams:\n  name: FromSoul\n---\nSoul: {{ .Param.name }} {{ .Param.domain }}\n",
		Agent: "---\nparams:\n  domain: FromAgent\n  name: ShouldBeIgnored\n---\nAgent: {{ .Param.name }} {{ .Param.domain }}\n",
	}

	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	// soul.md is processed first, so its "name" wins over agent.md's "name"
	if expanded.Soul != "Soul: FromSoul FromAgent\n" {
		t.Errorf("Soul = %q", expanded.Soul)
	}
	if expanded.Agent != "Agent: FromSoul FromAgent\n" {
		t.Errorf("Agent = %q", expanded.Agent)
	}
}

func TestExpand_NoParamsDeclared(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")

	raw := &config.MDFiles{
		Soul: "Name is {{ .Name }}\n",
	}

	dir := filepath.Join(t.TempDir(), "my-archetype")
	_ = os.MkdirAll(dir, 0o755)

	expanded, err := engine.Expand(dir, raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "Name is my-archetype\n" {
		t.Errorf("Soul = %q", expanded.Soul)
	}
}

// ---------------------------------------------------------------------------
// .Name context field
// ---------------------------------------------------------------------------

func TestExpand_NameFromDir(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")

	raw := &config.MDFiles{
		Soul: "I am {{ .Name }}\n",
	}

	expanded, err := engine.Expand("/some/path/business-manager", raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "I am business-manager\n" {
		t.Errorf("Soul = %q", expanded.Soul)
	}
}

// ---------------------------------------------------------------------------
// Built-in template functions
// ---------------------------------------------------------------------------

func TestExpand_FuncLower(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")
	raw := &config.MDFiles{
		Soul: "---\nparams:\n  name: UPPER\n---\n{{ lower .Param.name }}\n",
	}
	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "upper\n" {
		t.Errorf("Soul = %q", expanded.Soul)
	}
}

func TestExpand_FuncUpper(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")
	raw := &config.MDFiles{
		Soul: "---\nparams:\n  name: lower\n---\n{{ upper .Param.name }}\n",
	}
	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "LOWER\n" {
		t.Errorf("Soul = %q", expanded.Soul)
	}
}

func TestExpand_FuncDefault_WithValue(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")
	raw := &config.MDFiles{
		Soul: "---\nparams:\n  role: admin\n---\n{{ .Param.role | default \"guest\" }}\n",
	}
	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "admin\n" {
		t.Errorf("Soul = %q", expanded.Soul)
	}
}

func TestExpand_FuncDefault_Empty(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")
	raw := &config.MDFiles{
		Soul: "---\nparams:\n  role: \"\"\n---\n{{ .Param.role | default \"guest\" }}\n",
	}
	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "guest\n" {
		t.Errorf("Soul = %q", expanded.Soul)
	}
}

func TestExpand_FuncDefault_MissingKey(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")
	raw := &config.MDFiles{
		Soul: "{{ index .Param \"missing\" | default \"fallback\" }}\n",
	}
	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "fallback\n" {
		t.Errorf("Soul = %q", expanded.Soul)
	}
}

// ---------------------------------------------------------------------------
// Extends
// ---------------------------------------------------------------------------

func setupBase(t *testing.T, name string, files map[string]string) string {
	t.Helper()
	basesDir := t.TempDir()
	dir := filepath.Join(basesDir, name)
	_ = os.MkdirAll(dir, 0o755)
	for fname, content := range files {
		_ = os.WriteFile(filepath.Join(dir, fname), []byte(content), 0o644)
	}
	return basesDir
}

func TestExpand_ExtendsBasic(t *testing.T) {
	t.Parallel()
	basesDir := setupBase(t, "mybase", map[string]string{
		"soul.md":   "Base soul for {{ .Param.role }}",
		"goal.md":   "Base goal",
		"agent.md":  "# Agent\nHow to use tools.",
		"config.md": "provider: gemini",
	})

	engine := config.NewTemplateEngine("", basesDir)
	raw := &config.MDFiles{
		Soul: "---\nextends: mybase\nparams:\n  role: tester\n---\n",
	}

	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "Base soul for tester" {
		t.Errorf("Soul = %q", expanded.Soul)
	}
	if expanded.Goal != "Base goal" {
		t.Errorf("Goal = %q", expanded.Goal)
	}
	if expanded.Agent != "# Agent\nHow to use tools." {
		t.Errorf("Agent = %q", expanded.Agent)
	}
	if expanded.Config != "provider: gemini" {
		t.Errorf("Config = %q", expanded.Config)
	}
	if expanded.User != "" {
		t.Errorf("User = %q, want empty", expanded.User)
	}
}

func TestExpand_ExtendsWithOverride(t *testing.T) {
	t.Parallel()
	basesDir := setupBase(t, "base1", map[string]string{
		"soul.md":  "base soul",
		"goal.md":  "base goal",
		"agent.md": "base agent",
	})

	engine := config.NewTemplateEngine("", basesDir)
	raw := &config.MDFiles{
		Soul:  "---\nextends: base1\n---\n",
		Goal:  "custom goal",
		Agent: "custom agent",
	}

	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "base soul" {
		t.Errorf("Soul = %q (derived empty → should use base)", expanded.Soul)
	}
	if expanded.Goal != "custom goal" {
		t.Errorf("Goal = %q (derived non-empty → should override)", expanded.Goal)
	}
	if expanded.Agent != "custom agent" {
		t.Errorf("Agent = %q (derived non-empty → should override)", expanded.Agent)
	}
}

func TestExpand_ExtendsWhitespaceOnlyFallsThrough(t *testing.T) {
	t.Parallel()
	basesDir := setupBase(t, "b", map[string]string{
		"soul.md": "base soul",
		"goal.md": "base goal",
	})

	engine := config.NewTemplateEngine("", basesDir)
	raw := &config.MDFiles{
		Soul: "---\nextends: b\n---\n",
		Goal: "   \n\n  \t  ",
	}

	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Goal != "base goal" {
		t.Errorf("Goal = %q, whitespace-only should fall through to base", expanded.Goal)
	}
}

func TestExpand_ExtendsPartialBase(t *testing.T) {
	t.Parallel()
	basesDir := setupBase(t, "partial", map[string]string{
		"soul.md": "base soul only",
	})

	engine := config.NewTemplateEngine("", basesDir)
	raw := &config.MDFiles{
		Soul: "---\nextends: partial\n---\n",
	}

	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "base soul only" {
		t.Errorf("Soul = %q", expanded.Soul)
	}
	if expanded.Goal != "" {
		t.Errorf("Goal = %q, want empty (not in base)", expanded.Goal)
	}
}

func TestExpand_ExtendsBaseWithFrontMatterStripped(t *testing.T) {
	t.Parallel()
	basesDir := setupBase(t, "withfm", map[string]string{
		"soul.md": "---\nparams:\n  ignored: true\n---\nBase soul content",
	})

	engine := config.NewTemplateEngine("", basesDir)
	raw := &config.MDFiles{
		Soul: "---\nextends: withfm\n---\n",
	}

	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "Base soul content" {
		t.Errorf("Soul = %q, base front-matter should be stripped", expanded.Soul)
	}
}

func TestExpand_ExtendsDeclarationInGoalFile(t *testing.T) {
	t.Parallel()
	basesDir := setupBase(t, "fromgoal", map[string]string{
		"soul.md": "base soul",
		"goal.md": "base goal",
	})

	engine := config.NewTemplateEngine("", basesDir)
	raw := &config.MDFiles{
		Goal: "---\nextends: fromgoal\n---\n",
	}

	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "base soul" {
		t.Errorf("Soul = %q, should inherit from base", expanded.Soul)
	}
	if expanded.Goal != "base goal" {
		t.Errorf("Goal = %q, derived was empty after FM strip → use base", expanded.Goal)
	}
}

// ---------------------------------------------------------------------------
// Extends — error cases
// ---------------------------------------------------------------------------

func TestExpand_ExtendsNonexistentBase(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", t.TempDir())

	raw := &config.MDFiles{
		Soul: "---\nextends: ghost\n---\n",
	}

	_, err := engine.Expand(t.TempDir(), raw)
	if err == nil {
		t.Fatal("expected error for nonexistent base")
	}
	if !strings.Contains(err.Error(), "ghost") {
		t.Errorf("error should mention base name: %v", err)
	}
}

func TestExpand_ExtendsWithNoBasesDir(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")

	raw := &config.MDFiles{
		Soul: "---\nextends: anything\n---\n",
	}

	_, err := engine.Expand(t.TempDir(), raw)
	if err == nil {
		t.Fatal("expected error when basesDir is empty")
	}
	if !strings.Contains(err.Error(), "not configured") {
		t.Errorf("error = %v", err)
	}
}

// ---------------------------------------------------------------------------
// Snippets
// ---------------------------------------------------------------------------

func setupSnippets(t *testing.T, snippets map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range snippets {
		_ = os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644)
	}
	return dir
}

func TestExpand_SnippetBasic(t *testing.T) {
	t.Parallel()
	snippetsDir := setupSnippets(t, map[string]string{
		"greeting.md": "Hello {{ .Param.who }}!",
	})

	engine := config.NewTemplateEngine(snippetsDir, "")
	raw := &config.MDFiles{
		Soul: "---\nparams:\n  who: World\n---\n{{ template \"greeting\" . }}\n",
	}

	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "Hello World!\n" {
		t.Errorf("Soul = %q", expanded.Soul)
	}
}

func TestExpand_MultipleSnippets(t *testing.T) {
	t.Parallel()
	snippetsDir := setupSnippets(t, map[string]string{
		"header.md": "=== {{ .Param.title }} ===",
		"footer.md": "--- end ---",
	})

	engine := config.NewTemplateEngine(snippetsDir, "")
	raw := &config.MDFiles{
		Soul: "---\nparams:\n  title: Test\n---\n{{ template \"header\" . }}\nBody\n{{ template \"footer\" . }}\n",
	}

	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "=== Test ===\nBody\n--- end ---\n" {
		t.Errorf("Soul = %q", expanded.Soul)
	}
}

func TestExpand_SnippetNonMDFilesIgnored(t *testing.T) {
	t.Parallel()
	snippetsDir := setupSnippets(t, map[string]string{
		"valid.md":   "ok",
		"readme.txt": "not a snippet",
		"notes":      "also not a snippet",
	})

	engine := config.NewTemplateEngine(snippetsDir, "")
	raw := &config.MDFiles{
		Soul: "{{ template \"valid\" . }}\n",
	}

	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "ok\n" {
		t.Errorf("Soul = %q", expanded.Soul)
	}
}

func TestExpand_SnippetWithExtends(t *testing.T) {
	t.Parallel()
	snippetsDir := setupSnippets(t, map[string]string{
		"task-loop.md": "1. Check queue for {{ .Param.domain }} tasks",
	})
	basesDir := setupBase(t, "worker", map[string]string{
		"goal.md": "# Goal\n\n{{ template \"task-loop\" . }}\n",
	})

	engine := config.NewTemplateEngine(snippetsDir, basesDir)
	raw := &config.MDFiles{
		Soul: "---\nextends: worker\nparams:\n  domain: marketing\n---\nCustom soul\n",
	}

	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "Custom soul\n" {
		t.Errorf("Soul = %q", expanded.Soul)
	}
	if expanded.Goal != "# Goal\n\n1. Check queue for marketing tasks\n" {
		t.Errorf("Goal = %q", expanded.Goal)
	}
}

func TestExpand_EmptySnippetsDir(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")
	raw := &config.MDFiles{
		Soul: "no snippets used\n",
	}
	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "no snippets used\n" {
		t.Errorf("Soul = %q", expanded.Soul)
	}
}

func TestExpand_NonexistentSnippetsDir(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("/does/not/exist", "")
	raw := &config.MDFiles{
		Soul: "plain text\n",
	}
	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Soul != "plain text\n" {
		t.Errorf("Soul = %q", expanded.Soul)
	}
}

func TestExpand_SnippetWithEscapedBraces(t *testing.T) {
	t.Parallel()
	snippetsDir := setupSnippets(t, map[string]string{
		"repo-howto.md": "Files use {" + "{\"{{PLACEHOLDER}}\"}" + "} vars\n",
	})

	engine := config.NewTemplateEngine(snippetsDir, "")
	raw := &config.MDFiles{
		Agent: "{{ template \"repo-howto\" . }}\n",
	}

	expanded, err := engine.Expand(t.TempDir(), raw)
	if err != nil {
		t.Fatal(err)
	}
	want := "Files use {{PLACEHOLDER}} vars\n\n"
	if expanded.Agent != want {
		t.Errorf("Agent = %q, want %q", expanded.Agent, want)
	}
}

// ---------------------------------------------------------------------------
// Template errors
// ---------------------------------------------------------------------------

func TestExpand_BadTemplateSyntax(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")

	raw := &config.MDFiles{
		Soul: "---\nparams:\n  x: y\n---\n{{ .BadSyntax }\n",
	}

	_, err := engine.Expand(t.TempDir(), raw)
	if err == nil {
		t.Fatal("expected error for bad template syntax")
	}
	if !strings.Contains(err.Error(), "soul.md") {
		t.Errorf("error should identify the file: %v", err)
	}
}

func TestExpand_TemplateErrorInGoal(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")

	raw := &config.MDFiles{
		Soul: "---\nparams:\n  x: y\n---\nOK soul\n",
		Goal: "{{ .Nonexistent.Field }}\n",
	}

	_, err := engine.Expand(t.TempDir(), raw)
	if err == nil {
		t.Fatal("expected error for bad field access")
	}
	if !strings.Contains(err.Error(), "goal.md") {
		t.Errorf("error should identify goal.md: %v", err)
	}
}

func TestExpand_UndefinedSnippet(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")

	raw := &config.MDFiles{
		Soul: "{{ template \"nonexistent\" . }}\n",
	}

	_, err := engine.Expand(t.TempDir(), raw)
	if err == nil {
		t.Fatal("expected error for undefined snippet")
	}
}

// ---------------------------------------------------------------------------
// Loader integration
// ---------------------------------------------------------------------------

func TestLoader_WithTemplateEngine(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "soul.md"),
		[]byte("---\nparams:\n  name: TestBot\n---\nI am {{ .Param.name }}.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "config.md"),
		[]byte("provider: gemini"), 0o644)

	engine := config.NewTemplateEngine("", "")
	loader, err := config.NewLoader(dir, config.WithTemplateEngine(engine))
	if err != nil {
		t.Fatal(err)
	}

	md := loader.Get()
	if md.Soul != "I am TestBot.\n" {
		t.Errorf("Soul = %q", md.Soul)
	}
	if md.Config != "provider: gemini" {
		t.Errorf("Config = %q", md.Config)
	}
}

func TestLoader_WithExtendsEndToEnd(t *testing.T) {
	t.Parallel()

	basesDir := setupBase(t, "testbase", map[string]string{
		"soul.md":   "Hello {{ .Param.who }}",
		"goal.md":   "Do {{ .Param.domain }} work",
		"config.md": "provider: gemini\nmodel: flash",
	})
	snippetsDir := setupSnippets(t, map[string]string{
		"sig.md": "(signed by {{ .Param.who }})",
	})

	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "soul.md"),
		[]byte("---\nextends: testbase\nparams:\n  who: Alice\n  domain: testing\n---\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "user.md"),
		[]byte("{{ template \"sig\" . }}\n"), 0o644)

	engine := config.NewTemplateEngine(snippetsDir, basesDir)
	loader, err := config.NewLoader(dir, config.WithTemplateEngine(engine))
	if err != nil {
		t.Fatal(err)
	}

	md := loader.Get()
	if md.Soul != "Hello Alice" {
		t.Errorf("Soul = %q", md.Soul)
	}
	if md.Goal != "Do testing work" {
		t.Errorf("Goal = %q", md.Goal)
	}
	if md.Config != "provider: gemini\nmodel: flash" {
		t.Errorf("Config = %q", md.Config)
	}
	if md.User != "(signed by Alice)\n" {
		t.Errorf("User = %q", md.User)
	}
}

func TestLoader_EngineErrorFallsBackToRaw(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	raw := "---\nextends: nonexistent\n---\n"
	_ = os.WriteFile(filepath.Join(dir, "soul.md"), []byte(raw), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "config.md"), []byte("provider: gemini"), 0o644)

	engine := config.NewTemplateEngine("", t.TempDir())
	loader, err := config.NewLoader(dir, config.WithTemplateEngine(engine))
	if err != nil {
		t.Fatal(err)
	}

	md := loader.Get()
	if md.Soul != raw {
		t.Errorf("Soul = %q, expected raw content on fallback", md.Soul)
	}
	if md.Config != "provider: gemini" {
		t.Errorf("Config = %q", md.Config)
	}
}

func TestLoader_WithoutEngine_BackwardCompat(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "soul.md"), []byte("plain soul"), 0o644)

	loader, err := config.NewLoader(dir)
	if err != nil {
		t.Fatal(err)
	}
	md := loader.Get()
	if md.Soul != "plain soul" {
		t.Errorf("Soul = %q", md.Soul)
	}
}

// ---------------------------------------------------------------------------
// ExpandText
// ---------------------------------------------------------------------------

func TestExpandText_PlainPassthrough(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")

	out, err := engine.ExpandText("test", "No template syntax here.\n")
	if err != nil {
		t.Fatal(err)
	}
	if out != "No template syntax here.\n" {
		t.Errorf("out = %q", out)
	}
}

func TestExpandText_Empty(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")

	out, err := engine.ExpandText("test", "")
	if err != nil {
		t.Fatal(err)
	}
	if out != "" {
		t.Errorf("out = %q, want empty", out)
	}
}

func TestExpandText_WithSnippet(t *testing.T) {
	t.Parallel()
	snippetsDir := setupSnippets(t, map[string]string{
		"warning.md": "Do not edit files directly.",
	})

	engine := config.NewTemplateEngine(snippetsDir, "")

	input := "# Task\n\n{{ template \"warning\" . }}\n\n## Steps\n"
	out, err := engine.ExpandText("mytask", input)
	if err != nil {
		t.Fatal(err)
	}
	want := "# Task\n\nDo not edit files directly.\n\n## Steps\n"
	if out != want {
		t.Errorf("out = %q, want %q", out, want)
	}
}

func TestExpandText_NoParamContext(t *testing.T) {
	t.Parallel()
	engine := config.NewTemplateEngine("", "")

	out, err := engine.ExpandText("test", "Name: {{ .Name }}\n")
	if err != nil {
		t.Fatal(err)
	}
	if out != "Name: \n" {
		t.Errorf("out = %q, .Name should be empty for ExpandText", out)
	}
}
