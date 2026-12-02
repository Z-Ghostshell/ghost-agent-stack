package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/agent"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/llm"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/toolbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

var defaultModels = config.DefaultModels

// manifestSlice implements flag.Value for repeatable --manifest flags (replay).
type manifestSlice []string

func (s *manifestSlice) String() string { return strings.Join(*s, ", ") }
func (s *manifestSlice) Set(v string) error {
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

	worldDir := fs.String("world", "", "path to world directory (contains world.md, laws.md, ghost-whisper.md)")
	archetypeDir := fs.String("archetype", "", "path to archetype directory (contains soul.md, goal.md, ...)")
	snapshotFile := fs.String("snapshot", "", "path to snapshot JSON file (whisper/tick)")
	provider := fs.String("provider", "gemini", "LLM provider: gemini, openai, anthropic")
	model := fs.String("model", "", "override LLM model")
	whisperModel := fs.String("whisper-model", "", "override LLM model for Ghost Whisper (defaults to --model)")
	remote := fs.String("remote", "", "force remote executor URL for toolbox")
	maxIter := fs.Int("max-iterations", 10, "max tool-call iterations (plan-act/tick/replay)")
	maxRetries := fs.Int("max-retries", 3, "stop after N consecutive failures of the same tool")
	verbose := fs.Bool("verbose", false, "print tool stdout/stderr and intermediate output")
	input := fs.String("input", "", "direct text input (plan-act only)")
	inputFile := fs.String("input-file", "", "file containing instructions (plan-act only)")

	// replay-specific flags
	var manifests manifestSlice
	fs.Var(&manifests, "manifest", "toolbox manifest path, repeatable (replay only)")
	replayOutput := fs.String("output", "", "output JSON file path (replay only; default: <input>-replay.json next to the dump)")
	replayOutputDir := fs.String("output-dir", "", "directory for <input-basename>-replay.json (replay only; use when the dump is read-only)")
	compareResult := fs.Bool("compare-result", false, "emit comparison report after replay")
	noLLM := fs.Bool("no-llm", false, "never call real LLM after divergence, always use recorded (replay only)")

	reordered := reorderArgs(os.Args[2:], fs)
	_ = fs.Parse(reordered)

	switch cmd {
	case "whisper":
		requireFlags(fs, map[string]*string{"world": worldDir, "snapshot": snapshotFile})
		if err := runWhisper(*worldDir, *archetypeDir, *snapshotFile, *provider, *whisperModel, *model, *verbose); err != nil {
			fatal(err)
		}
	case "plan-act":
		requireFlags(fs, map[string]*string{"world": worldDir, "archetype": archetypeDir})
		userInput, err := resolveInput(*input, *inputFile)
		if err != nil {
			fatal(err)
		}
		if userInput == "" {
			fatal(fmt.Errorf("either --input or --input-file is required for plan-act"))
		}
		if err := runPlanAct(*worldDir, *archetypeDir, *provider, *model, *remote, *maxIter, *maxRetries, *verbose, userInput); err != nil {
			fatal(err)
		}
	case "tick":
		requireFlags(fs, map[string]*string{"world": worldDir, "archetype": archetypeDir, "snapshot": snapshotFile})
		if err := runTick(*worldDir, *archetypeDir, *snapshotFile, *provider, *model, *whisperModel, *remote, *maxIter, *maxRetries, *verbose); err != nil {
			fatal(err)
		}
	case "replay":
		args := fs.Args()
		if len(args) < 1 {
			fatal(fmt.Errorf("usage: loop-cli replay [flags] <input.json>"))
		}
		if err := runReplay(args[0], manifests, *remote, *replayOutput, *replayOutputDir, *compareResult, *noLLM, *verbose, *provider, *model, *maxIter, *maxRetries); err != nil {
			fatal(err)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", cmd)
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, "usage: loop-cli <command> [flags]")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "commands:")
	fmt.Fprintln(os.Stderr, "  whisper     Run Ghost Whisper on a snapshot, print verdict")
	fmt.Fprintln(os.Stderr, "  plan-act    Run a single think-act-observe cycle for an archetype")
	fmt.Fprintln(os.Stderr, "  tick        End-to-end: whisper → plan-act (if wake)")
	fmt.Fprintln(os.Stderr, "  replay      Replay a prompt_debug JSON, re-executing toolbox tools")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "common flags:")
	fmt.Fprintln(os.Stderr, "  --world <dir>           World directory (world.md, laws.md, ghost-whisper.md)")
	fmt.Fprintln(os.Stderr, "  --archetype <dir>       Archetype directory (soul.md, goal.md, ...)")
	fmt.Fprintln(os.Stderr, "  --snapshot <file>       Snapshot JSON file (whisper/tick)")
	fmt.Fprintln(os.Stderr, "  --provider <name>       LLM provider: gemini, openai, anthropic (default: gemini)")
	fmt.Fprintln(os.Stderr, "  --model <name>          Override LLM model")
	fmt.Fprintln(os.Stderr, "  --whisper-model <name>  Override model for Ghost Whisper only (defaults to --model)")
	fmt.Fprintln(os.Stderr, "  --remote <url>          Force remote executor URL for toolbox")
	fmt.Fprintln(os.Stderr, "  --max-iterations <n>    Max tool-call iterations (default: 10)")
	fmt.Fprintln(os.Stderr, "  --max-retries <n>       Stop after N consecutive failures (default: 3)")
	fmt.Fprintln(os.Stderr, "  --verbose               Print tool output and intermediate details")
	fmt.Fprintln(os.Stderr, "  --input <text>          Direct text input (plan-act only)")
	fmt.Fprintln(os.Stderr, "  --input-file <path>     File containing instructions (plan-act only)")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "replay flags:")
	fmt.Fprintln(os.Stderr, "  --manifest <path>       Toolbox manifest for tool replay (repeatable)")
	fmt.Fprintln(os.Stderr, "  --output <path>         Output JSON file (default: <input>-replay.json next to the dump)")
	fmt.Fprintln(os.Stderr, "  --output-dir <dir>      Write <input-basename>-replay.json in this directory")
	fmt.Fprintln(os.Stderr, "  --compare-result        Emit comparison report (which steps differed)")
	fmt.Fprintln(os.Stderr, "  --no-llm                Never call real LLM, always use recorded data")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "replay example:")
	fmt.Fprintln(os.Stderr, "  loop-cli replay --manifest toolbox/devtools/toolbox.yaml \\")
	fmt.Fprintln(os.Stderr, "    --remote http://localhost:9090 --compare-result \\")
	fmt.Fprintln(os.Stderr, "    prompt_debug/agent-id/20260319/20260319-015607.758-FAILED.json")
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "error: %v\n", err)
	os.Exit(1)
}

func requireFlags(fs *flag.FlagSet, required map[string]*string) {
	var missing []string
	for name, ptr := range required {
		if *ptr == "" {
			missing = append(missing, "--"+name)
		}
	}
	if len(missing) > 0 {
		fatal(fmt.Errorf("required flags: %s", strings.Join(missing, ", ")))
	}
}

func whisperOrModel(whisperModel, model string) string {
	if whisperModel != "" {
		return whisperModel
	}
	return model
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

// --- snapshot JSON ---

type snapshotJSON struct {
	AgentID   string           `json:"agent_id"`
	AgentName string           `json:"agent_name"`
	Kind      string           `json:"kind"`
	Goal      string           `json:"goal"`
	Tasks     *taskSummaryJSON `json:"tasks"`
	Knowledge string           `json:"knowledge"`
	Memory    string           `json:"memory"`
}

type taskSummaryJSON struct {
	Todo          []taskBriefJSON `json:"todo"`
	Wip           []taskBriefJSON `json:"wip"`
	FinishedToday int             `json:"finished_today"`
}

type taskBriefJSON struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Priority   int    `json:"priority"`
	CreatedAgo string `json:"created_ago"`
}

func loadSnapshot(path string) (*snapshotJSON, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read snapshot: %w", err)
	}
	var s snapshotJSON
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parse snapshot: %w", err)
	}
	return &s, nil
}

func (s *snapshotJSON) toAgentSnapshot() *agent.AgentSnapshot {
	snap := &agent.AgentSnapshot{
		Goal:      s.Goal,
		Knowledge: s.Knowledge,
		Memory:    s.Memory,
	}
	if s.Tasks != nil {
		ts := &agent.TaskSummary{FinishedToday: s.Tasks.FinishedToday}
		for _, t := range s.Tasks.Todo {
			ts.Todo = append(ts.Todo, taskBriefFromJSON(t))
		}
		for _, t := range s.Tasks.Wip {
			ts.Wip = append(ts.Wip, taskBriefFromJSON(t))
		}
		snap.Tasks = ts
	}
	return snap
}

func (s *snapshotJSON) toAgentConfig() types.AgentConfig {
	kind := types.AgentKindPersistent
	if s.Kind == "dynamic" {
		kind = types.AgentKindDynamic
	}
	return types.AgentConfig{
		ID:        s.AgentID,
		Name:      s.AgentName,
		Archetype: s.AgentName,
		Kind:      kind,
	}
}

func mergeWhisperFieldsFromAgentMD(cfg *types.AgentConfig, am config.AgentMD) {
	if am.WhisperContext != "" {
		cfg.WhisperContext = am.WhisperContext
	}
	if am.WhisperFingerprintSkipDisabled {
		cfg.WhisperFingerprintSkipDisabled = true
	}
	if am.WhisperMinIntervalSec > 0 {
		cfg.WhisperMinIntervalSec = am.WhisperMinIntervalSec
	}
}

func taskBriefFromJSON(t taskBriefJSON) agent.TaskBrief {
	created := time.Now()
	if t.CreatedAgo != "" {
		if d, err := time.ParseDuration(t.CreatedAgo); err == nil {
			created = time.Now().Add(-d)
		}
	}
	return agent.TaskBrief{
		ID:       t.ID,
		Title:    t.Title,
		Priority: t.Priority,
		Created:  created,
	}
}

// --- whisper (Ghost Whisper) ---

func runWhisper(worldDir, archetypeDir, snapshotPath, providerName, whisperCLI, modelCLI string, verbose bool) error {
	wc, err := config.LoadWorld(worldDir)
	if err != nil {
		return err
	}
	if wc.GhostWhisperMD == "" {
		return fmt.Errorf("world %s has no ghost-whisper.md — Ghost Whisper cannot run without it", worldDir)
	}

	snap, err := loadSnapshot(snapshotPath)
	if err != nil {
		return err
	}

	cfgWhisper := ""
	// If archetype is provided, use its goal.md to override the snapshot's goal and read whisper fields from config.md.
	if archetypeDir != "" {
		loader, lerr := config.NewLoader(archetypeDir)
		if lerr == nil {
			md := loader.Get()
			if md.Goal != "" {
				snap.Goal = md.Goal
			}
			parsed := config.ParseAgentMD(md.Config)
			cfgWhisper = parsed.WhisperModel
		}
	}

	effectiveModel := whisperOrModel(whisperCLI, whisperOrModel(cfgWhisper, modelCLI))

	provider, effectiveModel, err := buildProvider(providerName, effectiveModel)
	if err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "whisper provider: %s (model: %s)\n", providerName, effectiveModel)
	fmt.Fprintf(os.Stderr, "snapshot: %s (agent: %s, kind: %s)\n", snapshotPath, snap.AgentID, snap.Kind)

	agentSnap := snap.toAgentSnapshot()
	agentCfg := snap.toAgentConfig()
	if archetypeDir != "" {
		if loader, lerr := config.NewLoader(archetypeDir); lerr == nil {
			mergeWhisperFieldsFromAgentMD(&agentCfg, config.ParseAgentMD(loader.Get().Config))
		}
	}
	userMsg := agent.BuildWhisperUserMessage(snap.AgentID, agentCfg, agentSnap)

	if verbose {
		fmt.Fprintf(os.Stderr, "\n--- whisper user message ---\n%s\n--- end ---\n\n", userMsg)
	}

	req := &types.ChatRequest{
		Messages: []types.Message{
			{Role: "system", Content: wc.GhostWhisperMD},
			{Role: "user", Content: userMsg},
		},
		Model:       effectiveModel,
		MaxTokens:   agent.WhisperMaxTokens,
		Temperature: agent.WhisperTemperature,
	}

	resp, err := provider.Chat(context.Background(), req)
	if err != nil {
		return fmt.Errorf("ghost whisper LLM call: %w", err)
	}

	if verbose {
		fmt.Fprintf(os.Stderr, "\n--- raw LLM response (%d bytes) ---\n%s\n--- end ---\n\n", len(resp.Content), resp.Content)
	}

	verdict, err := agent.ParseWhisperVerdict(resp.Content)
	if err != nil {
		return fmt.Errorf("parse whisper verdict: %w", err)
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(verdict)
}

// --- plan-act ---

func runPlanAct(worldDir, archetypeDir, providerName, modelName, remoteURL string, maxIter, maxRetries int, verbose bool, userInput string) error {
	wc, err := config.LoadWorld(worldDir)
	if err != nil {
		return err
	}

	loader, err := config.NewLoader(archetypeDir)
	if err != nil {
		return fmt.Errorf("load archetype from %s: %w", archetypeDir, err)
	}
	mdFiles := loader.Get()

	agentMD := config.ParseAgentMD(mdFiles.Agent)
	if providerName == "gemini" && agentMD.Provider != "" {
		providerName = agentMD.Provider
	}
	if modelName == "" && agentMD.Model != "" {
		modelName = agentMD.Model
	}

	provider, effectiveModel, err := buildProvider(providerName, modelName)
	if err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "provider: %s (model: %s)\n", providerName, effectiveModel)
	fmt.Fprintf(os.Stderr, "archetype: %s\n", archetypeDir)

	registry := tools.NewRegistry()
	var executors []sandbox.Runner

	toolsMD := config.ParseToolsMD(mdFiles.Config)
	for _, ref := range toolsMD.Toolbox {
		lr, lerr := loadToolbox(ref.Source, ref.Tools, remoteURL)
		if lerr != nil {
			fmt.Fprintf(os.Stderr, "warning: toolbox %s failed to load: %v\n", ref.Source, lerr)
			continue
		}
		executors = append(executors, lr.Executor)
		for _, t := range lr.Tools {
			registry.Register(t)
		}
		fmt.Fprintf(os.Stderr, "toolbox: loaded %d tools from %s\n", len(lr.Tools), ref.Source)
	}

	defer func() {
		for _, ex := range executors {
			ex.Shutdown()
		}
	}()

	agentID := "loop-cli"
	worldCtx := agent.WorldContext{
		WorldMD: wc.WorldMD,
		LawsMD:  wc.LawsMD,
	}
	systemPrompt := agent.BuildSystemPrompt(worldCtx)
	userMessage := agent.BuildUserMessage(agentID, mdFiles, nil, nil, "", nil, "", "", userInput, true)

	if verbose {
		fmt.Fprintf(os.Stderr, "\n--- system prompt (%d chars) ---\n%s\n--- end ---\n\n", len(systemPrompt), systemPrompt)
	}

	response, err := chatLoop(context.Background(), provider, registry, effectiveModel, 4096, 0.7, maxIter, maxRetries, verbose, systemPrompt, userMessage)
	if err != nil {
		return err
	}

	fmt.Print(response)
	if response != "" && !strings.HasSuffix(response, "\n") {
		fmt.Println()
	}
	return nil
}

// --- tick (end-to-end) ---

func runTick(worldDir, archetypeDir, snapshotPath, providerName, modelName, whisperModelName, remoteURL string, maxIter, maxRetries int, verbose bool) error {
	wc, err := config.LoadWorld(worldDir)
	if err != nil {
		return err
	}
	if wc.GhostWhisperMD == "" {
		return fmt.Errorf("world %s has no ghost-whisper.md — tick requires Ghost Whisper", worldDir)
	}

	snap, err := loadSnapshot(snapshotPath)
	if err != nil {
		return err
	}

	// Load archetype to get goal and config.
	loader, err := config.NewLoader(archetypeDir)
	if err != nil {
		return fmt.Errorf("load archetype from %s: %w", archetypeDir, err)
	}
	mdFiles := loader.Get()
	if mdFiles.Goal != "" {
		snap.Goal = mdFiles.Goal
	}

	cfgMD := config.ParseAgentMD(mdFiles.Config)
	agentMD := config.ParseAgentMD(mdFiles.Agent)
	if providerName == "gemini" && agentMD.Provider != "" {
		providerName = agentMD.Provider
	}
	if modelName == "" && agentMD.Model != "" {
		modelName = agentMD.Model
	}
	if modelName == "" && cfgMD.Model != "" {
		modelName = cfgMD.Model
	}

	effectiveWhisperModel := whisperOrModel(whisperModelName, whisperOrModel(cfgMD.WhisperModel, modelName))

	// Phase 1: Ghost Whisper
	fmt.Fprintln(os.Stderr, "=== Phase 1: Ghost Whisper ===")

	whisperProvider, whisperEffModel, err := buildProvider(providerName, effectiveWhisperModel)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "whisper provider: %s (model: %s)\n", providerName, whisperEffModel)

	agentSnap := snap.toAgentSnapshot()
	agentCfg := snap.toAgentConfig()
	mergeWhisperFieldsFromAgentMD(&agentCfg, cfgMD)
	userMsg := agent.BuildWhisperUserMessage(snap.AgentID, agentCfg, agentSnap)

	if verbose {
		fmt.Fprintf(os.Stderr, "\n--- whisper user message ---\n%s--- end ---\n\n", userMsg)
	}

	whisperResp, err := whisperProvider.Chat(context.Background(), &types.ChatRequest{
		Messages: []types.Message{
			{Role: "system", Content: wc.GhostWhisperMD},
			{Role: "user", Content: userMsg},
		},
		Model:       whisperEffModel,
		MaxTokens:   agent.WhisperMaxTokens,
		Temperature: agent.WhisperTemperature,
	})
	if err != nil {
		return fmt.Errorf("ghost whisper LLM call: %w", err)
	}

	verdict, err := agent.ParseWhisperVerdict(whisperResp.Content)
	if err != nil {
		return fmt.Errorf("parse whisper verdict: %w", err)
	}

	verdictJSON, _ := json.MarshalIndent(verdict, "", "  ")
	fmt.Fprintf(os.Stderr, "verdict: %s\n", string(verdictJSON))

	switch {
	case verdict.Exit:
		fmt.Println("Whisper verdict: EXIT")
		return nil
	case !verdict.Wake:
		fmt.Println("Whisper verdict: SLEEP")
		return nil
	}

	// Phase 2: Plan-Act (whisper said wake).
	fmt.Fprintf(os.Stderr, "\n=== Phase 2: Plan-Act ===\n")

	actProvider, actEffModel, err := buildProvider(providerName, modelName)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "act provider: %s (model: %s)\n", providerName, actEffModel)

	registry := tools.NewRegistry()
	var executors []sandbox.Runner

	toolsMD := config.ParseToolsMD(mdFiles.Config)
	for _, ref := range toolsMD.Toolbox {
		lr, lerr := loadToolbox(ref.Source, ref.Tools, remoteURL)
		if lerr != nil {
			fmt.Fprintf(os.Stderr, "warning: toolbox %s failed to load: %v\n", ref.Source, lerr)
			continue
		}
		executors = append(executors, lr.Executor)
		for _, t := range lr.Tools {
			registry.Register(t)
		}
	}
	defer func() {
		for _, ex := range executors {
			ex.Shutdown()
		}
	}()

	agentID := snap.AgentID
	if agentID == "" {
		agentID = "loop-cli"
	}
	worldCtx := agent.WorldContext{
		WorldMD: wc.WorldMD,
		LawsMD:  wc.LawsMD,
	}
	systemPrompt := agent.BuildSystemPrompt(worldCtx)

	wakeMsg := "Process your task queue."
	userMessage := agent.BuildUserMessage(agentID, mdFiles, nil, nil, agentSnap.Knowledge, agentSnap.Tasks, agentSnap.Memory, "", wakeMsg, false)

	if verbose {
		fmt.Fprintf(os.Stderr, "\n--- system prompt (%d chars) ---\n%s\n--- end ---\n\n", len(systemPrompt), systemPrompt)
	}

	response, err := chatLoop(context.Background(), actProvider, registry, actEffModel, 4096, 0.7, maxIter, maxRetries, verbose, systemPrompt, userMessage)
	if err != nil {
		return err
	}

	fmt.Print(response)
	if response != "" && !strings.HasSuffix(response, "\n") {
		fmt.Println()
	}
	return nil
}

// --- LLM chat loop (same pattern as skill-cli) ---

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

// --- toolbox loading ---

func loadToolbox(source string, filter []string, remoteURL string) (*toolbox.LoadResult, error) {
	m, err := toolbox.LoadManifest(source)
	if err != nil {
		return nil, err
	}

	var executor sandbox.Runner
	if remoteURL != "" {
		executor = toolbox.NewRemoteExecutor(remoteURL, m.Defaults.TimeoutSec, m.Defaults.MaxOutputBytes)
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

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

func reorderArgs(args []string, fs *flag.FlagSet) []string {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
			name := strings.TrimLeft(a, "-")
			if eqIdx := strings.IndexByte(name, '='); eqIdx >= 0 {
				continue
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
