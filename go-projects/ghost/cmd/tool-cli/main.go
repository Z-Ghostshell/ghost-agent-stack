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

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/toolbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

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
	manifest := fs.String("manifest", "", "path to toolbox.yaml manifest (required)")
	remote := fs.String("remote", "", "force remote executor URL (e.g. http://localhost:9090)")
	timeout := fs.Int("timeout", 0, "override default timeout in seconds")
	verbose := fs.Bool("verbose", false, "print tool output on test failure")
	jsonOut := fs.Bool("json", false, "output results as JSON")
	workdir := fs.String("workdir", "", "per-request working directory on remote executor")
	var envFlags stringSlice
	fs.Var(&envFlags, "env", "per-request env var as KEY=VALUE (repeatable)")

	_ = fs.Parse(os.Args[2:])

	if *manifest == "" {
		fmt.Fprintln(os.Stderr, "error: --manifest is required")
		printUsage()
		os.Exit(1)
	}

	envMap := parseEnvFlags(envFlags)

	switch cmd {
	case "list":
		if err := runList(*manifest); err != nil {
			fatal(err)
		}
	case "run":
		args := fs.Args()
		if len(args) < 1 {
			fatal(fmt.Errorf("usage: tool-cli run --manifest <path> <tool-name> [args...]"))
		}
		toolName := args[0]
		rest := args[1:]

		// Extract tool-cli flags that may have been placed after the tool name
		// (e.g. after the -- separator) instead of before it.
		rest, lateRemote := extractFlag(rest, "remote")
		if lateRemote != "" && *remote == "" {
			*remote = lateRemote
		}

		if len(rest) > 0 && rest[0] == "--" {
			rest = rest[1:]
		}
		toolArgs := ""
		if len(rest) > 0 {
			toolArgs = shellJoin(rest)
		}
		if err := runTool(*manifest, *remote, *workdir, envMap, *timeout, toolName, toolArgs); err != nil {
			fatal(err)
		}
	case "test":
		toolFilter := ""
		if args := fs.Args(); len(args) > 0 {
			toolFilter = args[0]
		}
		ok, err := runTest(*manifest, *remote, *workdir, envMap, *timeout, toolFilter, *verbose, *jsonOut)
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
	fmt.Fprintln(os.Stderr, "usage: tool-cli <command> --manifest <path> [flags] [args]")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "commands:")
	fmt.Fprintln(os.Stderr, "  list                       List tools in a manifest")
	fmt.Fprintln(os.Stderr, "  run  <tool-name> [args]    Invoke a tool directly")
	fmt.Fprintln(os.Stderr, "  test [tool-name]           Smoke-test tools in a manifest")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "flags:")
	fmt.Fprintln(os.Stderr, "  --manifest <path>      Path to toolbox.yaml (required)")
	fmt.Fprintln(os.Stderr, "  --remote <url>         Force remote executor URL")
	fmt.Fprintln(os.Stderr, "  --timeout <sec>        Override timeout")
	fmt.Fprintln(os.Stderr, "  --workdir <path>       Per-request working directory on remote executor")
	fmt.Fprintln(os.Stderr, "  --env KEY=VALUE        Per-request env var (repeatable)")
	fmt.Fprintln(os.Stderr, "  --verbose              Print tool output on test failure")
	fmt.Fprintln(os.Stderr, "  --json                 Output test results as JSON")
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "error: %v\n", err)
	os.Exit(1)
}

// --- list ---

func runList(manifestPath string) error {
	m, err := toolbox.LoadManifest(manifestPath)
	if err != nil {
		return err
	}

	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintf(tw, "TOOLBOX\tTOOL\tBINARY\tDESCRIPTION\n")
	for _, t := range m.Tools {
		desc := strings.TrimSpace(t.Description)
		if len(desc) > 72 {
			desc = desc[:69] + "..."
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s.%s\t%s\t%s\n", m.Name, m.Name, t.Name, t.Binary, desc)
	}
	_ = tw.Flush()
	return nil
}

// --- run ---

func runTool(manifestPath, remoteURL, workdir string, envMap map[string]string, timeoutOverride int, toolName, toolArgs string) error {
	m, err := toolbox.LoadManifest(manifestPath)
	if err != nil {
		return err
	}

	if timeoutOverride > 0 {
		m.Defaults.TimeoutSec = timeoutOverride
		m.Workspace.TimeoutSec = timeoutOverride
	}

	entry, ok := findTool(m, toolName)
	if !ok {
		return fmt.Errorf("tool %q not found in manifest (available: %s)", toolName, toolNames(m))
	}

	executor, mode := makeExecutor(m, manifestPath, remoteURL, workdir, envMap)
	defer executor.Shutdown()

	fmt.Fprintf(os.Stderr, "executor: %s\n", mode)

	wt := tools.NewWorkspaceTool(m.Name+"."+entry.Name, entry.Binary, entry.Description, executor, "", "")

	ctx := context.Background()
	result, err := wt.Execute(ctx, map[string]any{"args": toolArgs})
	if err != nil {
		return fmt.Errorf("execute %s: %w", toolName, err)
	}

	fmt.Print(result.Output)
	if result.Output != "" && !strings.HasSuffix(result.Output, "\n") {
		fmt.Println()
	}

	if result.ExitCode != 0 {
		fmt.Fprintf(os.Stderr, "exit_code: %d\n", result.ExitCode)
		os.Exit(result.ExitCode)
	}
	return nil
}

// --- test ---

type testResult struct {
	Tool     string `json:"tool"`
	Status   string `json:"status"`
	Duration string `json:"duration"`
	ExitCode int    `json:"exit_code,omitempty"`
	Output   string `json:"output,omitempty"`
	Error    string `json:"error,omitempty"`
}

type testReport struct {
	Toolbox  string       `json:"toolbox"`
	Source   string       `json:"source"`
	Executor string       `json:"executor"`
	Results  []testResult `json:"results"`
	Passed   int          `json:"passed"`
	Failed   int          `json:"failed"`
	Skipped  int          `json:"skipped"`
	Total    string       `json:"total_duration"`
}

func runTest(manifestPath, remoteURL, workdir string, envMap map[string]string, timeoutOverride int, toolFilter string, verbose, jsonOutput bool) (bool, error) {
	m, err := toolbox.LoadManifest(manifestPath)
	if err != nil {
		return false, err
	}

	if timeoutOverride > 0 {
		m.Defaults.TimeoutSec = timeoutOverride
		m.Workspace.TimeoutSec = timeoutOverride
	}

	executor, mode := makeExecutor(m, manifestPath, remoteURL, workdir, envMap)
	defer executor.Shutdown()

	report := testReport{
		Toolbox:  m.Name,
		Source:   manifestPath,
		Executor: mode,
	}

	if !jsonOutput {
		fmt.Printf("Toolbox: %s (%s)\n", m.Name, manifestPath)
		fmt.Printf("Executor: %s\n\n", mode)
	}

	totalStart := time.Now()

	for _, entry := range m.Tools {
		if toolFilter != "" && entry.Name != toolFilter {
			continue
		}

		prefixed := m.Name + "." + entry.Name
		tr := smokeTest(executor, entry, prefixed)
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
			if verbose && tr.Status == "FAIL" && tr.Output != "" {
				fmt.Fprintf(os.Stderr, "         output: %s\n", truncate(tr.Output, 512))
			}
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

func smokeTest(executor sandbox.Runner, entry toolbox.ToolEntry, prefixed string) testResult {
	tr := testResult{Tool: prefixed}

	args := "--help"
	expectExit := 0
	expectOutput := ""

	if entry.Test != nil {
		args = entry.Test.Args
		expectExit = entry.Test.ExpectExit
		expectOutput = entry.Test.ExpectOutput
	}

	command := entry.Binary
	if args != "" {
		command += " " + args
	}

	start := time.Now()
	result, err := executor.Run(context.Background(), command)
	tr.Duration = time.Since(start).Round(time.Millisecond).String()

	if err != nil {
		tr.Status = "FAIL"
		tr.Error = err.Error()
		return tr
	}

	tr.ExitCode = result.ExitCode
	tr.Output = truncate(result.FormatOutput(), 512)

	if result.ExitCode != expectExit {
		tr.Status = "FAIL"
		tr.Error = fmt.Sprintf("expected exit %d, got %d", expectExit, result.ExitCode)
		return tr
	}

	if expectOutput != "" && !strings.Contains(result.Stdout+result.Stderr, expectOutput) {
		tr.Status = "FAIL"
		tr.Error = fmt.Sprintf("expected output to contain %q", expectOutput)
		return tr
	}

	tr.Status = "PASS"
	return tr
}

func printTestLine(tr testResult) {
	tag := fmt.Sprintf("[%s]", tr.Status)
	line := fmt.Sprintf("  %-6s %-40s (%s)", tag, tr.Tool, tr.Duration)
	if tr.Error != "" {
		line += "  " + tr.Error
	}
	fmt.Println(line)
}

// --- helpers ---

func findTool(m *toolbox.Manifest, name string) (toolbox.ToolEntry, bool) {
	for _, t := range m.Tools {
		if t.Name == name {
			return t, true
		}
	}
	return toolbox.ToolEntry{}, false
}

func toolNames(m *toolbox.Manifest) string {
	names := make([]string, len(m.Tools))
	for i, t := range m.Tools {
		names[i] = t.Name
	}
	return strings.Join(names, ", ")
}

func makeExecutor(m *toolbox.Manifest, source, remoteURL, workdir string, envMap map[string]string) (sandbox.Runner, string) {
	if remoteURL != "" {
		re := toolbox.NewRemoteExecutor(remoteURL, m.Defaults.TimeoutSec, m.Defaults.MaxOutputBytes)
		if workdir != "" {
			re.SetWorkdir(workdir)
			re.SetArtifactDir(workdir)
		}
		if len(envMap) > 0 {
			re.SetEnv(envMap)
		}
		if re.Healthy() {
			return re, fmt.Sprintf("remote (%s)", remoteURL)
		}
		return re, fmt.Sprintf("remote-unverified (%s)", remoteURL)
	}
	runner, mode := toolbox.ResolveExecutor(m, source, "")
	return runner, mode
}

func parseEnvFlags(flags stringSlice) map[string]string {
	m := make(map[string]string, len(flags))
	for _, f := range flags {
		if idx := strings.IndexByte(f, '='); idx > 0 {
			m[f[:idx]] = f[idx+1:]
		}
	}
	return m
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

// extractFlag removes a --name <value> or --name=<value> pair from args,
// returning the remaining args and the extracted value (empty if not found).
func extractFlag(args []string, name string) ([]string, string) {
	target := "--" + name
	var out []string
	var value string
	for i := 0; i < len(args); i++ {
		if args[i] == target && i+1 < len(args) {
			value = args[i+1]
			i++
			continue
		}
		if strings.HasPrefix(args[i], target+"=") {
			value = args[i][len(target)+1:]
			continue
		}
		out = append(out, args[i])
	}
	return out, value
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for _, c := range s {
		isAlnum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		isSafe := c == '-' || c == '_' || c == '/' || c == '.' || c == ',' || c == ':' || c == '=' || c == '@'
		if !isAlnum && !isSafe {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func shellJoin(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = shellQuote(a)
	}
	return strings.Join(quoted, " ")
}
