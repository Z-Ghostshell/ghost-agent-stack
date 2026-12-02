package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/actionenv"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/replay"
)

// manifestSlice implements flag.Value for repeatable --manifest flags.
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
	switch cmd {
	case "run":
		if err := runRun(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "replay-cli:", err)
			os.Exit(1)
		}
	default:
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, "usage: replay-cli <command> [flags]")
	fmt.Fprintln(os.Stderr, "")
	fmt.Fprintln(os.Stderr, "commands:")
	fmt.Fprintln(os.Stderr, "  run   Replay an LLM dump from an action-env bundle (or a single dump + links.json)")
}

func runRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	bundle := fs.String("bundle", "", "path to an action-env directory (contains manifest.json)")
	llmPath := fs.String("llm-dump", "", "path to the LLM JSON (default: from bundle: parent of `agent-environment` in --bundle + links.json `llm_relative_path`; else links `prompt_debug_dir` + `llm_relative_path`)")
	remote := fs.String("remote", "", "remote executor URL for toolbox")
	out := fs.String("output", "", "output JSON file path (overrides --output-dir; default: <llm-dump>-replay.json next to the dump)")
	outDir := fs.String("output-dir", "", "directory to write the replay JSON as <llm-basename>-replay.json (avoids writing next to the dump; directory is created if needed)")
	var manifests manifestSlice
	fs.Var(&manifests, "manifest", "toolbox manifest path, repeatable")
	compare := fs.Bool("compare-result", false, "emit comparison report when tool output differs")
	noLLM := fs.Bool("no-llm", false, "never call real LLM after divergence, always use recorded")
	verbose := fs.Bool("verbose", false, "print tool output details")
	provider := fs.String("provider", "gemini", "LLM provider: gemini, openai, anthropic")
	model := fs.String("model", "", "override model for live LLM (after divergence)")
	maxIter := fs.Int("max-iterations", 10, "max tool-call iterations when using live LLM")
	maxRetries := fs.Int("max-retries", 3, "stop after N consecutive same-tool failures in live path")
	_ = fs.Parse(args)

	if *bundle == "" {
		return fmt.Errorf("--bundle is required")
	}
	path := *bundle
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("--bundle must be a directory: %s", path)
	}

	manifestData, err := os.ReadFile(filepath.Join(path, "manifest.json"))
	if err != nil {
		return fmt.Errorf("read manifest.json: %w", err)
	}
	var man actionenv.ManifestV1
	if err := json.Unmarshal(manifestData, &man); err != nil {
		return fmt.Errorf("parse manifest: %w", err)
	}

	linksData, err := os.ReadFile(filepath.Join(path, "links.json"))
	if err != nil {
		return fmt.Errorf("read links.json: %w", err)
	}
	var links actionenv.LinksV1
	if err := json.Unmarshal(linksData, &links); err != nil {
		return fmt.Errorf("parse links: %w", err)
	}

	input := strings.TrimSpace(*llmPath)
	if input == "" {
		rel := strings.TrimSpace(links.LLMRelative)
		if rel == "" {
			return fmt.Errorf("links.json has no llm_relative_path; pass --llm-dump")
		}
		if root, ok := actionenv.PromptDebugRootFromBundlePath(path); ok {
			input = filepath.Join(root, filepath.FromSlash(rel))
		}
		if input == "" && links.PromptDebugDir != "" {
			input = filepath.Join(links.PromptDebugDir, filepath.FromSlash(rel))
		}
	}
	if input == "" {
		return fmt.Errorf("could not resolve LLM dump: pass --llm-dump, or use a bundle under .../agent-environment/<agent_id>/<run_id> with a matching llm/ tree, or a valid prompt_debug_dir in links.json")
	}
	if _, err := os.Stat(input); err != nil {
		return fmt.Errorf("llm dump %q: %w", input, err)
	}

	fmt.Fprintf(os.Stderr, "replay-cli: manifest run_id=%s agent=%s terminal=%s\n", man.RunID, man.AgentID, man.Terminal)
	fmt.Fprintf(os.Stderr, "replay-cli: llm dump %s\n", input)

	return replay.Run(replay.Config{
		InputPath:     input,
		Manifests:     []string(manifests),
		RemoteURL:     *remote,
		OutputPath:    *out,
		OutputDir:     *outDir,
		CompareResult: *compare,
		NoLLM:         *noLLM,
		Verbose:       *verbose,
		ProviderName:  *provider,
		ModelName:     *model,
		MaxIter:       *maxIter,
		MaxRetries:    *maxRetries,
	})
}
