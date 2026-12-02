package replay

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/llm"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// Dump is the on-disk JSON shape for prompt debug LLM files (see internal/agent dumpPrompt).
type Dump struct {
	AgentID           string                `json:"agent_id"`
	Provider          string                `json:"provider"`
	Model             string                `json:"model"`
	Timestamp         time.Time             `json:"timestamp"`
	Iteration         int                   `json:"iteration"`
	Status            string                `json:"status,omitempty"`
	MaxTokens         int                   `json:"max_tokens"`
	Temperature       float64               `json:"temperature"`
	TotalInputTokens  int                   `json:"total_input_tokens,omitempty"`
	TotalOutputTokens int                   `json:"total_output_tokens,omitempty"`
	Messages          []types.Message       `json:"messages"`
	Tools             []types.ToolSpec      `json:"tools,omitempty"`
	ResponseFormat    *types.ResponseFormat `json:"response_format,omitempty"`
	Response          *Response             `json:"response,omitempty"`
}

// Response is the model result slice of prompt debug JSON.
type Response struct {
	Content   string            `json:"content,omitempty"`
	ToolCalls []types.ToolCall  `json:"tool_calls,omitempty"`
	Usage     *types.TokenUsage `json:"usage,omitempty"`
	Error     string            `json:"error,omitempty"`
}

// StepDiff records a tool output mismatch when replaying.
type StepDiff struct {
	StepIndex int    `json:"step_index"`
	ToolName  string `json:"tool_name"`
	CallID    string `json:"call_id"`
	Recorded  string `json:"recorded"`
	Replayed  string `json:"replayed"`
}

type replayResult struct {
	messages []types.Message
	response *Response
	diffs    []StepDiff
}

// LoadDump reads a prompt-debug LLM JSON file.
func LoadDump(path string) (*Dump, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read replay input: %w", err)
	}
	var dump Dump
	if err := json.Unmarshal(data, &dump); err != nil {
		return nil, fmt.Errorf("parse replay input: %w", err)
	}
	return &dump, nil
}

// Config is the full configuration for a replay of one dump file.
type Config struct {
	InputPath  string
	OutputPath string
	// OutputDir, if set and OutputPath is empty, writes
	// {OutputDir}/<llm-basename-stem>-replay.json (does not use the input file’s directory).
	OutputDir string
	Manifests []string
	RemoteURL string

	CompareResult bool
	NoLLM         bool
	Verbose       bool
	ProviderName  string
	ModelName     string
	MaxIter       int
	MaxRetries    int
}

// Run re-executes tools from a saved LLM dump, optionally calling a live model after divergence.
func Run(c Config) error {
	dump, err := LoadDump(c.InputPath)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "replay: loaded %s (agent: %s, provider: %s, model: %s)\n",
		c.InputPath, dump.AgentID, dump.Provider, dump.Model)
	fmt.Fprintf(os.Stderr, "replay: %d messages, %d tool specs\n", len(dump.Messages), len(dump.Tools))

	registry := tools.NewRegistry()
	var executors []sandbox.Runner

	for _, mpath := range c.Manifests {
		lr, lerr := LoadToolbox(mpath, nil, c.RemoteURL)
		if lerr != nil {
			fmt.Fprintf(os.Stderr, "warning: manifest %s failed to load: %v\n", mpath, lerr)
			continue
		}
		executors = append(executors, lr.Executor)
		for _, t := range lr.Tools {
			registry.Register(t)
		}
		fmt.Fprintf(os.Stderr, "replay: loaded %d tools from %s\n", len(lr.Tools), mpath)
	}
	defer func() {
		for _, ex := range executors {
			ex.Shutdown()
		}
	}()

	if len(c.Manifests) == 0 {
		fmt.Fprintln(os.Stderr, "replay: no --manifest provided; all tools will use recorded results")
	}

	modelName := c.ModelName
	if modelName == "" {
		modelName = dump.Model
	}
	providerName := c.ProviderName
	if dump.Provider != "" && providerName == "gemini" && dump.Provider != "gemini" {
		providerName = dump.Provider
	}

	ctx := context.Background()
	replayTime := time.Now()

	res, err := replayMessages(ctx, dump, registry, providerName, modelName,
		c.NoLLM, c.Verbose, c.MaxIter, c.MaxRetries, replayTime)
	if err != nil {
		return err
	}

	outPath := c.OutputPath
	if outPath == "" {
		odir := strings.TrimSpace(c.OutputDir)
		if odir != "" {
			odir = filepath.Clean(odir)
			if err := os.MkdirAll(odir, 0o755); err != nil {
				return fmt.Errorf("create output directory: %w", err)
			}
			stem := strings.TrimSuffix(filepath.Base(c.InputPath), ".json")
			if stem == "" {
				stem = "replay"
			}
			outPath = filepath.Join(odir, stem+"-replay.json")
		} else {
			outPath = strings.TrimSuffix(c.InputPath, ".json") + "-replay.json"
		}
	}

	outDump := &Dump{
		AgentID:           dump.AgentID,
		Provider:          dump.Provider,
		Model:             dump.Model,
		Timestamp:         replayTime,
		Iteration:         dump.Iteration,
		Status:            dump.Status,
		MaxTokens:         dump.MaxTokens,
		Temperature:       dump.Temperature,
		TotalInputTokens:  dump.TotalInputTokens,
		TotalOutputTokens: dump.TotalOutputTokens,
		Messages:          res.messages,
		Tools:             dump.Tools,
		ResponseFormat:    dump.ResponseFormat,
		Response:          res.response,
	}

	data, merr := json.MarshalIndent(outDump, "", "  ")
	if merr != nil {
		return fmt.Errorf("marshal replay output: %w", merr)
	}
	if werr := os.WriteFile(outPath, data, 0o644); werr != nil {
		return fmt.Errorf("write replay output: %w", werr)
	}
	fmt.Fprintf(os.Stderr, "replay: wrote %s (%d bytes)\n", outPath, len(data))

	if c.CompareResult {
		PrintCompareReport(res.diffs)
	}

	return nil
}

// PrintCompareReport writes a human-readable diff report to stderr.
func PrintCompareReport(diffs []StepDiff) {
	if len(diffs) == 0 {
		fmt.Fprintln(os.Stderr, "\nreplay: no differences found")
		return
	}

	fmt.Fprintf(os.Stderr, "\n=== Comparison Report (%d difference(s)) ===\n", len(diffs))
	for _, d := range diffs {
		fmt.Fprintf(os.Stderr, "\nStep %d: %s (call_id=%s)\n", d.StepIndex, d.ToolName, d.CallID)
		fmt.Fprintf(os.Stderr, "--- recorded ---\n%s\n", Truncate(d.Recorded, 2048))
		fmt.Fprintf(os.Stderr, "--- replayed ---\n%s\n", Truncate(d.Replayed, 2048))
	}
	fmt.Fprintln(os.Stderr, "=== End ===")
}

// Truncate limits string length for logging.
func Truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

func isSyscall(name string) bool {
	return strings.HasPrefix(name, "syscall.")
}

func isReplayable(name string, registry *tools.Registry) bool {
	if isSyscall(name) {
		return false
	}
	_, err := registry.Get(name)
	return err == nil
}

func normalizeForCompare(s string) string {
	return strings.TrimRight(s, " \t\n\r")
}

// replayMessages walks the recorded messages, replaying toolbox tools and
// using recorded data for syscalls. Returns the replayed messages and any diffs.
func replayMessages(ctx context.Context, dump *Dump, registry *tools.Registry,
	providerName, modelName string, noLLM, verbose bool, maxIter, maxRetries int,
	replayTime time.Time) (*replayResult, error) {

	var outputMessages []types.Message
	var diffs []StepDiff
	diverged := false
	divergeStep := -1
	toolCallIndex := 0
	pendingCalls := map[string]types.ToolCall{}

	for i := 0; i < len(dump.Messages); i++ {
		msg := dump.Messages[i]

		switch msg.Role {
		case "system", "user":
			msg.Timestamp = replayTime
			outputMessages = append(outputMessages, msg)

		case "assistant":
			if !diverged {
				msg.Timestamp = replayTime
				outputMessages = append(outputMessages, msg)
				for _, tc := range msg.ToolCalls {
					pendingCalls[tc.ID] = tc
				}
				continue
			}

			if noLLM {
				fmt.Fprintf(os.Stderr, "replay: diverged at step %d, --no-llm set, continuing with recorded\n", divergeStep)
				msg.Timestamp = replayTime
				outputMessages = append(outputMessages, msg)
				for _, tc := range msg.ToolCalls {
					pendingCalls[tc.ID] = tc
				}
				continue
			}

			fmt.Fprintf(os.Stderr, "\nreplay: diverged at step %d. Call real LLM from here? [y/N]: ", divergeStep)
			reader := bufio.NewReader(os.Stdin)
			answer, _ := reader.ReadString('\n')
			answer = strings.TrimSpace(strings.ToLower(answer))

			if answer == "y" || answer == "yes" {
				provider, effModel, perr := buildProvider(providerName, modelName)
				if perr != nil {
					return nil, fmt.Errorf("build LLM provider: %w", perr)
				}
				fmt.Fprintf(os.Stderr, "replay: switching to live LLM (%s/%s)\n", providerName, effModel)

				liveResp, liveMessages, lerr := replayLiveLLM(ctx, provider, registry,
					effModel, dump.MaxTokens, dump.Temperature, maxIter, maxRetries,
					verbose, outputMessages, dump.Tools, replayTime)

				resp := &Response{}
				if lerr != nil {
					resp.Error = lerr.Error()
				} else {
					resp.Content = liveResp
				}
				return &replayResult{
					messages: liveMessages,
					response: resp,
					diffs:    diffs,
				}, nil
			}

			fmt.Fprintln(os.Stderr, "replay: continuing with recorded data")
			msg.Timestamp = replayTime
			outputMessages = append(outputMessages, msg)
			for _, tc := range msg.ToolCalls {
				pendingCalls[tc.ID] = tc
			}

		case "tool":
			toolCallIndex++
			call, hasPending := pendingCalls[msg.CallID]

			if !diverged && hasPending && isReplayable(msg.ToolName, registry) {
				if verbose {
					argsJSON, _ := json.Marshal(call.Params)
					fmt.Fprintf(os.Stderr, "  [replay] %s %s\n", msg.ToolName, string(argsJSON))
				} else {
					fmt.Fprintf(os.Stderr, "  [replay] %s\n", msg.ToolName)
				}

				result := registry.Execute(ctx, call)

				replayedOutput := normalizeForCompare(result.Output)
				recordedOutput := normalizeForCompare(msg.Content)

				if replayedOutput != recordedOutput {
					diverged = true
					divergeStep = toolCallIndex
					diffs = append(diffs, StepDiff{
						StepIndex: toolCallIndex,
						ToolName:  msg.ToolName,
						CallID:    msg.CallID,
						Recorded:  msg.Content,
						Replayed:  result.Output,
					})
					fmt.Fprintf(os.Stderr, "  [replay] %s DIVERGED at step %d\n", msg.ToolName, toolCallIndex)
				} else if verbose {
					fmt.Fprintf(os.Stderr, "  [replay] %s OK\n", msg.ToolName)
				}

				outputMessages = append(outputMessages, types.Message{
					Role:      "tool",
					Content:   result.Output,
					ToolName:  msg.ToolName,
					CallID:    msg.CallID,
					Timestamp: replayTime,
				})
			} else {
				if verbose {
					reason := "recorded"
					switch {
					case isSyscall(msg.ToolName):
						reason = "syscall"
					case diverged:
						reason = "post-diverge"
					case !hasPending:
						reason = "no-params"
					case !isReplayable(msg.ToolName, registry):
						reason = "not-in-manifest"
					}
					fmt.Fprintf(os.Stderr, "  [%s] %s\n", reason, msg.ToolName)
				}
				msg.Timestamp = replayTime
				outputMessages = append(outputMessages, msg)
			}
		}
	}

	resp := dump.Response
	if resp == nil {
		resp = &Response{}
	}

	return &replayResult{
		messages: outputMessages,
		response: resp,
		diffs:    diffs,
	}, nil
}

func replayLiveLLM(ctx context.Context, provider llm.Provider, registry *tools.Registry,
	model string, maxTokens int, temperature float64, maxIter, maxRetries int,
	verbose bool, messages []types.Message, toolSpecs []types.ToolSpec,
	replayTime time.Time) (string, []types.Message, error) {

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
			return "", messages, fmt.Errorf("llm chat (iteration %d): %w", i+1, err)
		}

		if len(resp.ToolCalls) == 0 {
			return resp.Content, messages, nil
		}

		messages = append(messages, types.Message{
			Role:         "assistant",
			Content:      resp.Content,
			ToolCalls:    resp.ToolCalls,
			RawModelTurn: resp.RawModelTurn,
			Timestamp:    replayTime,
		})

		for _, call := range resp.ToolCalls {
			if verbose {
				argsJSON, _ := json.Marshal(call.Params)
				fmt.Fprintf(os.Stderr, "  [live] %s %s\n", call.Name, string(argsJSON))
			} else {
				fmt.Fprintf(os.Stderr, "  [live] %s\n", call.Name)
			}

			result := registry.Execute(ctx, call)

			if result.ExitCode != 0 {
				fmt.Fprintf(os.Stderr, "  [live] %s exit_code=%d\n", call.Name, result.ExitCode)
				if verbose && result.Output != "" {
					fmt.Fprintf(os.Stderr, "%s\n", Truncate(result.Output, 2048))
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
				Role:      "tool",
				Content:   result.Output,
				ToolName:  call.Name,
				CallID:    call.ID,
				Timestamp: replayTime,
			})
		}

		if maxRetries > 0 && consecutiveFails >= maxRetries {
			detail := Truncate(lastFailOutput, 256)
			return "", messages, fmt.Errorf("tool %s failed %d consecutive times, aborting (last output: %s)", lastFailedTool, consecutiveFails, detail)
		}
	}

	return "", messages, fmt.Errorf("reached max iterations (%d) without final response", maxIter)
}

func buildProvider(providerName, modelName string) (llm.Provider, string, error) {
	if modelName == "" {
		return nil, "", fmt.Errorf("model is required for live LLM")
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
