package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/llm"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/skills"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/toolbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

var defaultModels = config.DefaultModels

// stringSlice implements flag.Value for repeatable --env KEY=VALUE flags.
type stringSlice []string

func (s *stringSlice) String() string { return strings.Join(*s, ", ") }
func (s *stringSlice) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	skillsDir := fs.String("skills-dir", "", "path to skills catalog directory (required)")
	provider := fs.String("provider", "gemini", "LLM provider: gemini, openai, anthropic")
	model := fs.String("model", "", "override LLM model")
	agentDir := fs.String("agent", "", "agent config directory for context inheritance")
	remote := fs.String("remote", "", "force remote executor URL for toolbox")
	workdir := fs.String("workdir", "", "per-request working directory on remote executor")
	var envFlags stringSlice
	fs.Var(&envFlags, "env", "per-request env var as KEY=VALUE (repeatable)")
	maxIter := fs.Int("max-iterations", 10, "max tool-call iterations")
	maxRetries := fs.Int("max-retries", 3, "stop after N consecutive failures of the same tool")
	verbose := fs.Bool("verbose", false, "print tool stdout/stderr on failure")
	input := fs.String("input", "", "direct text input (instruction for the LLM)")
	inputFile := fs.String("input-file", "", "file containing instructions")
	jsonOut := fs.Bool("json", false, "output test results as JSON")

	// Go's flag package stops at the first non-flag arg, so reorder
	// to ensure flags are parsed regardless of positional arg placement.
	// e.g. "run multimodal-generation --skills-dir ..." works.
	reordered := reorderArgs(os.Args[2:], fs)
	_ = fs.Parse(reordered)

	if *skillsDir == "" {
		fmt.Fprintln(os.Stderr, "error: --skills-dir is required")
		printUsage()
		os.Exit(1)
	}

	envMap := parseEnvFlags(envFlags)

	switch cmd {
	case "list":
		if err := runList(*skillsDir); err != nil {
			fatal(err)
		}
	case "run":
		args := fs.Args()
		if len(args) < 1 {
			fatal(fmt.Errorf("usage: skill-cli run <skill-name> --skills-dir <path> [flags]"))
		}
		skillName := args[0]
		userInput, err := resolveInput(*input, *inputFile)
		if err != nil {
			fatal(err)
		}
		if userInput == "" {
			fatal(fmt.Errorf("either --input or --input-file is required"))
		}
		if err := runSkill(*skillsDir, skillName, *provider, *model, *agentDir, *remote, *workdir, envMap, *maxIter, *maxRetries, *verbose, userInput); err != nil {
			fatal(err)
		}
	case "test":
		skillFilter := ""
		if args := fs.Args(); len(args) > 0 {
			skillFilter = args[0]
		}
		ok, err := runTest(*skillsDir, *provider, *model, *agentDir, *remote, *workdir, envMap, *maxIter, *maxRetries, *verbose, skillFilter, *jsonOut)
		if err != nil {
			fatal(err)
		}
		if !ok {
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", cmd)
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, "usage: skill-cli <command> --skills-dir <path> [flags] [args]")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "commands:")
	fmt.Fprintln(os.Stderr, "  list                          List skills in the catalog")
	fmt.Fprintln(os.Stderr, "  run  <skill-name> [flags]     Invoke a skill with an LLM")
	fmt.Fprintln(os.Stderr, "  test [skill-name]             Smoke-test skills end-to-end")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "flags:")
	fmt.Fprintln(os.Stderr, "  --skills-dir <path>     Path to skills directory (required)")
	fmt.Fprintln(os.Stderr, "  --provider <name>       LLM provider: gemini, openai, anthropic (default: gemini)")
	fmt.Fprintln(os.Stderr, "  --model <name>          Override LLM model")
	fmt.Fprintln(os.Stderr, "  --agent <config-dir>    Agent config directory for context inheritance")
	fmt.Fprintln(os.Stderr, "  --remote <url>          Force remote executor URL for toolbox")
	fmt.Fprintln(os.Stderr, "  --workdir <path>        Per-request working directory on remote executor")
	fmt.Fprintln(os.Stderr, "  --env KEY=VALUE         Per-request env var (repeatable)")
	fmt.Fprintln(os.Stderr, "  --max-iterations <n>    Max tool-call iterations (default: 10)")
	fmt.Fprintln(os.Stderr, "  --max-retries <n>       Stop after N consecutive failures of the same tool (default: 3)")
	fmt.Fprintln(os.Stderr, "  --verbose               Print tool stdout/stderr on failure")
	fmt.Fprintln(os.Stderr, "  --input <text>          Direct text input (run only)")
	fmt.Fprintln(os.Stderr, "  --input-file <path>     File containing instructions (run only)")
	fmt.Fprintln(os.Stderr, "  --json                  Output test results as JSON (test only)")
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "error: %v\n", err)
	os.Exit(1)
}

func resolveInput(direct, file string) (string, error) {
	if direct != "" {
		return direct, nil
	}
	if file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("read input file: %w", err)
		}
		return strings.TrimSpace(string(data)), nil
	}
	return "", nil
}

// --- list ---

func runList(skillsDir string) error {
	catalog, err := skills.LoadCatalogFromDirs(skillsDir)
	if err != nil {
		return err
	}

	allSkills := catalog.List()
	if len(allSkills) == 0 {
		fmt.Println("No skills found.")
		return nil
	}

	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintf(tw, "NAME\tDESCRIPTION\tTOOLS\tTOOLBOX\n")
	for _, sk := range allSkills {
		desc := sk.Description
		if len(desc) > 60 {
			desc = desc[:57] + "..."
		}
		toolStr := "-"
		if len(sk.Tools) > 0 {
			toolStr = strings.Join(sk.Tools, ", ")
		}
		tbx := "no"
		if sk.Toolbox != nil && sk.Toolbox.Source != "" {
			tbx = "yes"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", sk.Name, desc, toolStr, tbx)
	}
	_ = tw.Flush()
	fmt.Printf("\nTotal: %d skills\n", len(allSkills))
	return nil
}

// --- run ---

func runSkill(skillsDir, skillName, providerName, modelName, agentDir, remoteURL, workdir string, envMap map[string]string, maxIter, maxRetries int, verbose bool, userInput string) error {
	catalog, err := skills.LoadCatalogFromDirs(skillsDir)
	if err != nil {
		return err
	}

	sk, found := catalog.Get(skillName)
	if !found {
		return fmt.Errorf("skill %q not found in catalog (available: %s)", skillName, skillNames(catalog))
	}

	// Load agent config if specified (provides defaults and context).
	var mdFiles *config.MDFiles
	if agentDir != "" {
		loader, err := config.NewLoader(agentDir)
		if err != nil {
			return fmt.Errorf("load agent config from %s: %w", agentDir, err)
		}
		mdFiles = loader.Get()

		agentMD := config.ParseAgentMD(mdFiles.Agent)
		if providerName == "gemini" && agentMD.Provider != "" {
			providerName = agentMD.Provider
		}
		if modelName == "" && agentMD.Model != "" {
			modelName = agentMD.Model
		}
	}

	provider, effectiveModel, err := buildProvider(providerName, modelName)
	if err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "provider: %s (model: %s)\n", providerName, effectiveModel)

	// Build tool registry and load skill toolbox.
	registry := tools.NewRegistry()
	var executors []sandbox.Runner

	if sk.Toolbox != nil && sk.Toolbox.Source != "" {
		lr, err := loadSkillToolbox(sk.Toolbox.Source, sk.Toolbox.Tools, remoteURL, workdir, envMap)
		if err != nil {
			return fmt.Errorf("load skill toolbox: %w", err)
		}
		executors = append(executors, lr.Executor)
		for _, t := range lr.Tools {
			registry.Register(t)
		}
		fmt.Fprintf(os.Stderr, "toolbox: loaded %d tools from %s\n", len(lr.Tools), sk.Toolbox.Source)
	}

	// Load agent toolboxes if in agent context.
	if mdFiles != nil {
		toolsMD := config.ParseToolsMD(mdFiles.Config)
		for _, ref := range toolsMD.Toolbox {
			lr, err := loadSkillToolbox(ref.Source, ref.Tools, remoteURL, workdir, envMap)
			if err != nil {
				fmt.Fprintf(os.Stderr, "warning: agent toolbox %s failed to load: %v\n", ref.Source, err)
				continue
			}
			executors = append(executors, lr.Executor)
			for _, t := range lr.Tools {
				registry.Register(t)
			}
		}
	}

	defer func() {
		for _, ex := range executors {
			ex.Shutdown()
		}
	}()

	systemPrompt := buildSystemPrompt(sk, mdFiles)
	fmt.Fprintf(os.Stderr, "skill: %s\n\n", sk.Name)

	response, err := chatLoop(context.Background(), provider, registry, effectiveModel, 4096, 0.7, maxIter, maxRetries, verbose, systemPrompt, userInput)
	if err != nil {
		return err
	}

	fmt.Print(response)
	if response != "" && !strings.HasSuffix(response, "\n") {
		fmt.Println()
	}
	return nil
}

// --- test ---

type testResult struct {
	Skill    string `json:"skill"`
	Status   string `json:"status"`
	Duration string `json:"duration"`
	Output   string `json:"output,omitempty"`
	Error    string `json:"error,omitempty"`
}

type testReport struct {
	SkillsDir string       `json:"skills_dir"`
	Provider  string       `json:"provider"`
	Model     string       `json:"model"`
	Results   []testResult `json:"results"`
	Passed    int          `json:"passed"`
	Failed    int          `json:"failed"`
	Skipped   int          `json:"skipped"`
	Total     string       `json:"total_duration"`
}

func runTest(skillsDir, providerName, modelName, agentDir, remoteURL, workdir string, envMap map[string]string, maxIter, maxRetries int, verbose bool, skillFilter string, jsonOutput bool) (bool, error) {
	catalog, err := skills.LoadCatalogFromDirs(skillsDir)
	if err != nil {
		return false, err
	}

	var mdFiles *config.MDFiles
	if agentDir != "" {
		loader, err := config.NewLoader(agentDir)
		if err != nil {
			return false, fmt.Errorf("load agent config from %s: %w", agentDir, err)
		}
		mdFiles = loader.Get()
		agentMD := config.ParseAgentMD(mdFiles.Agent)
		if providerName == "gemini" && agentMD.Provider != "" {
			providerName = agentMD.Provider
		}
		if modelName == "" && agentMD.Model != "" {
			modelName = agentMD.Model
		}
	}

	provider, effectiveModel, err := buildProvider(providerName, modelName)
	if err != nil {
		return false, err
	}

	report := testReport{
		SkillsDir: skillsDir,
		Provider:  providerName,
		Model:     effectiveModel,
	}

	if !jsonOutput {
		fmt.Printf("Skills: %s\n", skillsDir)
		fmt.Printf("Provider: %s (model: %s)\n\n", providerName, effectiveModel)
	}

	totalStart := time.Now()

	for _, sk := range catalog.List() {
		if skillFilter != "" && sk.Name != skillFilter {
			continue
		}

		tr := probeSkill(sk, provider, effectiveModel, mdFiles, remoteURL, workdir, envMap, maxIter, maxRetries, verbose)
		report.Results = append(report.Results, tr)

		switch tr.Status {
		case "PASS":
			report.Passed++
		case "FAIL":
			report.Failed++
		case "SKIP":
			report.Skipped++
		}

		if !jsonOutput {
			printTestLine(tr)
		}
	}

	report.Total = time.Since(totalStart).Round(time.Millisecond).String()

	if jsonOutput {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(report)
	} else {
		fmt.Printf("\nSummary: %d passed, %d failed, %d skipped (%s total)\n",
			report.Passed, report.Failed, report.Skipped, report.Total)
	}

	return report.Failed == 0, nil
}

func probeSkill(sk *skills.Skill, provider llm.Provider, model string, mdFiles *config.MDFiles, remoteURL, workdir string, envMap map[string]string, maxIter, maxRetries int, verbose bool) testResult {
	tr := testResult{Skill: sk.Name}

	// Determine test prompt.
	testInput := fmt.Sprintf("Explain your capabilities as the %q skill. Be concise.", sk.Name)
	expectOutput := ""
	if sk.Test != nil && sk.Test.Input != "" {
		testInput = sk.Test.Input
		expectOutput = sk.Test.ExpectOutput
	}

	// Build tool registry if skill has a toolbox.
	registry := tools.NewRegistry()
	var executor sandbox.Runner

	if sk.Toolbox != nil && sk.Toolbox.Source != "" {
		lr, err := loadSkillToolbox(sk.Toolbox.Source, sk.Toolbox.Tools, remoteURL, workdir, envMap)
		if err != nil {
			tr.Status = "FAIL"
			tr.Error = fmt.Sprintf("toolbox load failed: %v", err)
			return tr
		}
		executor = lr.Executor
		defer executor.Shutdown()
		for _, t := range lr.Tools {
			registry.Register(t)
		}
	}

	systemPrompt := buildSystemPrompt(sk, mdFiles)

	start := time.Now()
	response, err := chatLoop(context.Background(), provider, registry, model, 2048, 0.3, maxIter, maxRetries, verbose, systemPrompt, testInput)
	tr.Duration = time.Since(start).Round(time.Millisecond).String()

	if err != nil {
		tr.Status = "FAIL"
		tr.Error = err.Error()
		return tr
	}

	tr.Output = truncate(response, 512)

	if expectOutput != "" && !strings.Contains(strings.ToLower(response), strings.ToLower(expectOutput)) {
		tr.Status = "FAIL"
		tr.Error = fmt.Sprintf("expected output to contain %q", expectOutput)
		return tr
	}

	if len(response) < 10 {
		tr.Status = "FAIL"
		tr.Error = "response too short"
		return tr
	}

	tr.Status = "PASS"
	return tr
}

func printTestLine(tr testResult) {
	tag := fmt.Sprintf("[%s]", tr.Status)
	line := fmt.Sprintf("  %-6s %-40s (%s)", tag, tr.Skill, tr.Duration)
	if tr.Error != "" {
		line += "  " + tr.Error
	}
	fmt.Println(line)
}

// --- LLM chat loop ---

func chatLoop(ctx context.Context, provider llm.Provider, registry *tools.Registry,
	model string, maxTokens int, temperature float64, maxIter, maxRetries int,
	verbose bool, systemPrompt, userInput string) (string, error) {

	messages := []types.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userInput},
	}

	toolSpecs := registry.Specs()
	if len(toolSpecs) == 0 {
		toolSpecs = nil
	}

	consecutiveFails := 0
	lastFailedTool := ""
	var lastFailOutput string

	for i := 0; i < maxIter; i++ {
		resp, err := provider.Chat(ctx, &types.ChatRequest{
			Messages:         messages,
			Tools:            toolSpecs,
			Model:            model,
			MaxTokens:        maxTokens,
			Temperature:      temperature,
			StrictToolParams: true,
		})
		if err != nil {
			return "", fmt.Errorf("llm chat (iteration %d): %w", i+1, err)
		}

		if len(resp.ToolCalls) == 0 {
			return resp.Content, nil
		}

		messages = append(messages, types.Message{
			Role:         "assistant",
			Content:      resp.Content,
			ToolCalls:    resp.ToolCalls,
			RawModelTurn: resp.RawModelTurn,
		})

		for _, call := range resp.ToolCalls {
			if verbose {
				if args, ok := call.Params["args"].(string); ok && args != "" {
					fmt.Fprintf(os.Stderr, "  [tool] %s %s\n", call.Name, args)
				} else {
					argsJSON, _ := json.Marshal(call.Params)
					fmt.Fprintf(os.Stderr, "  [tool] %s %s\n", call.Name, string(argsJSON))
				}
			} else {
				fmt.Fprintf(os.Stderr, "  [tool] %s\n", call.Name)
			}

			result := registry.Execute(ctx, call)

			if result.ExitCode != 0 {
				fmt.Fprintf(os.Stderr, "  [tool] %s exit_code=%d\n", call.Name, result.ExitCode)
				if verbose {
					if result.Output != "" {
						fmt.Fprintf(os.Stderr, "%s\n", truncate(result.Output, 2048))
					} else if result.Error != "" {
						fmt.Fprintf(os.Stderr, "%s\n", result.Error)
					} else {
						fmt.Fprintf(os.Stderr, "  [tool] (no output)\n")
					}
				}

				if call.Name == lastFailedTool {
					consecutiveFails++
				} else {
					lastFailedTool = call.Name
					consecutiveFails = 1
				}
				lastFailOutput = result.Output
				if result.Error != "" {
					lastFailOutput = result.Error
				}
			} else {
				consecutiveFails = 0
				lastFailedTool = ""
			}

			messages = append(messages, types.Message{
				Role:     "tool",
				Content:  result.Output,
				ToolName: call.Name,
				CallID:   call.ID,
			})
		}

		if maxRetries > 0 && consecutiveFails >= maxRetries {
			detail := truncate(lastFailOutput, 256)
			return "", fmt.Errorf("tool %s failed %d consecutive times, aborting (last output: %s)", lastFailedTool, consecutiveFails, detail)
		}
	}

	return "", fmt.Errorf("reached max iterations (%d) without final response", maxIter)
}

// --- provider construction ---

func buildProvider(providerName, modelName string) (llm.Provider, string, error) {
	if modelName == "" {
		m, ok := defaultModels[providerName]
		if !ok {
			return nil, "", fmt.Errorf("unknown provider %q (supported: gemini, openai, anthropic)", providerName)
		}
		modelName = m
	}

	var p llm.Provider
	switch providerName {
	case "gemini":
		p = llm.NewGeminiProvider(modelName)
	case "openai":
		p = llm.NewOpenAIProvider(modelName)
	case "anthropic":
		p = llm.NewAnthropicProvider(modelName)
	default:
		return nil, "", fmt.Errorf("unknown provider %q (supported: gemini, openai, anthropic)", providerName)
	}
	return p, modelName, nil
}

// --- system prompt ---

func buildSystemPrompt(sk *skills.Skill, mdFiles *config.MDFiles) string {
	var b strings.Builder

	b.WriteString("# Identity\n\nYou are a skill execution agent.\n\n")

	if mdFiles != nil {
		if mdFiles.Soul != "" {
			b.WriteString(mdFiles.Soul)
			b.WriteString("\n\n")
		}
		if mdFiles.Goal != "" {
			b.WriteString(mdFiles.Goal)
			b.WriteString("\n\n")
		}
		if staticSkills := config.ParseToolsMD(mdFiles.Config).Skills; staticSkills != "" {
			b.WriteString(staticSkills)
			b.WriteString("\n\n")
		}
	}

	// Skill knowledge is always injected.
	if sk.Knowledge != "" {
		b.WriteString("# Active Skill: " + sk.Name + "\n\n")
		b.WriteString(sk.Knowledge)
		b.WriteString("\n\n")
	}

	if mdFiles != nil {
		if mdFiles.Agent != "" {
			b.WriteString(mdFiles.Agent)
			b.WriteString("\n\n")
		}
		if mdFiles.User != "" {
			b.WriteString(mdFiles.User)
			b.WriteString("\n\n")
		}
	}

	return b.String()
}

// --- toolbox loading ---

func loadSkillToolbox(source string, filter []string, remoteURL, workdir string, envMap map[string]string) (*toolbox.LoadResult, error) {
	m, err := toolbox.LoadManifest(source)
	if err != nil {
		return nil, err
	}

	var executor sandbox.Runner
	if remoteURL != "" {
		re := toolbox.NewRemoteExecutor(remoteURL, m.Defaults.TimeoutSec, m.Defaults.MaxOutputBytes)
		if workdir != "" {
			re.SetWorkdir(workdir)
		}
		if len(envMap) > 0 {
			re.SetEnv(envMap)
		}
		executor = re
	} else {
		executor, _ = toolbox.ResolveExecutor(m, source, "")
	}

	filterSet := make(map[string]bool, len(filter))
	for _, name := range filter {
		filterSet[name] = true
	}

	var result toolbox.LoadResult
	result.Executor = executor

	for _, entry := range m.Tools {
		if len(filterSet) > 0 && !filterSet[entry.Name] {
			continue
		}
		prefixedName := m.Name + "." + entry.Name
		desc := tools.BuildToolDescription(entry.Description, entry.Usage)
		wt := tools.NewWorkspaceTool(prefixedName, entry.Binary, desc, executor, "", "")
		result.Tools = append(result.Tools, wt)
	}

	return &result, nil
}

// --- helpers ---

func skillNames(catalog *skills.Catalog) string {
	all := catalog.List()
	names := make([]string, len(all))
	for i, sk := range all {
		names[i] = sk.Name
	}
	return strings.Join(names, ", ")
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

func parseEnvFlags(flags stringSlice) map[string]string {
	m := make(map[string]string, len(flags))
	for _, f := range flags {
		if k, v, ok := strings.Cut(f, "="); ok {
			m[k] = v
		}
	}
	return m
}

// reorderArgs moves flag arguments before positional arguments so that
// Go's flag.FlagSet (which stops at the first non-flag arg) parses all
// flags. Flags that take a value (registered in fs) consume the next arg.
func reorderArgs(args []string, fs *flag.FlagSet) []string {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
			// If this flag takes a value (not a bool flag), consume the next arg too.
			name := strings.TrimLeft(a, "-")
			if eqIdx := strings.IndexByte(name, '='); eqIdx >= 0 {
				continue // value is inline: --flag=value
			}
			if f := fs.Lookup(name); f != nil {
				if _, isBool := f.Value.(interface{ IsBoolFlag() bool }); !isBool {
					if i+1 < len(args) {
						i++
						flags = append(flags, args[i])
					}
				}
			}
		} else {
			positional = append(positional, a)
		}
	}
	return append(flags, positional...)
}
