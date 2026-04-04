package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/Z-Ghostshell/ghost/internal/llm"
	ghostotel "github.com/Z-Ghostshell/ghost/internal/otel"
	"github.com/Z-Ghostshell/ghost/pkg/types"
)

const (
	ConsolidationMaxTokens   = 1024
	ConsolidationTemperature = 0.1
	ConsolidationMinSaves    = 5
	ConsolidationKeepRecent  = 3
)

// memoryConsolidate runs a lightweight LLM pass that distills accumulated raw
// memory entries into a compact summary. Recent entries are preserved verbatim;
// everything older is replaced with the consolidated block.
//
// Memory is only mutated after a successful LLM response. On any failure the
// method logs and returns without side effects.
func (a *Agent) memoryConsolidate(ctx context.Context) {
	if a.whisperProvider == nil {
		a.log.Debug("memory consolidation skipped: whisper provider not set")
		return
	}
	if a.worldCtx.MemoryConsolidationMD == "" {
		a.log.Debug("memory consolidation skipped: memory-consolidation.md not configured")
		return
	}
	if a.savesSinceConsolidation < ConsolidationMinSaves {
		a.log.Debug("memory consolidation skipped: not enough saves",
			"saves", a.savesSinceConsolidation, "min", ConsolidationMinSaves)
		return
	}

	tracer := otel.Tracer(ghostotel.TracerName)
	ctx, span := tracer.Start(ctx, fmt.Sprintf("memory.consolidate %s", a.ID),
		trace.WithAttributes(
			attribute.String("agent.id", a.ID),
		))
	defer span.End()

	rawMemory, err := a.memory.Retrieve()
	if err != nil {
		a.log.Error("memory consolidation: retrieve failed", "error", err)
		return
	}
	if rawMemory == "" {
		a.log.Debug("memory consolidation skipped: no memory content")
		return
	}

	snap := a.fetchSnapshot()
	userMsg := BuildConsolidationUserMessage(a.ID, snap.Goal, rawMemory, snap.Knowledge, snap.Tasks)

	req := &types.ChatRequest{
		Messages: []types.Message{
			{Role: "system", Content: a.worldCtx.MemoryConsolidationMD},
			{Role: "user", Content: userMsg},
		},
		Model:       a.Config.EffectiveWhisperModel(),
		MaxTokens:   ConsolidationMaxTokens,
		Temperature: ConsolidationTemperature,
	}

	resp, err := a.whisperProvider.Chat(ctx, req)
	if err != nil {
		errMsg := err.Error()
		var llmErr *llm.LLMError
		if errors.As(err, &llmErr) {
			errMsg = llmErr.Message
			a.log.Error("memory consolidation LLM failed",
				"provider", llmErr.Provider,
				"model", llmErr.Model,
				"error_kind", string(llmErr.Kind),
				"error", llmErr.Message,
			)
		} else {
			a.log.Error("memory consolidation LLM failed", "error", err)
		}
		a.dumpConsolidationPrompt(req, nil, errMsg)
		span.RecordError(err)
		return
	}

	a.dumpConsolidationPrompt(req, resp, "")

	if resp.Usage != nil && a.tokenTracker != nil {
		a.tokenTracker.Record(a.ID+"/consolidation", a.Config.LLMProvider, req.Model,
			resp.Usage.InputTokens, resp.Usage.OutputTokens, 0)
	}

	consolidated := strings.TrimSpace(resp.Content)
	if consolidated == "" {
		a.log.Warn("memory consolidation: LLM returned empty content")
		return
	}

	if err := a.memory.Consolidate(consolidated, ConsolidationKeepRecent); err != nil {
		a.log.Error("memory consolidation: provider consolidate failed", "error", err)
		span.RecordError(err)
		return
	}

	a.savesSinceConsolidation = 0

	span.SetAttributes(attribute.Int("consolidation.output_len", len(consolidated)))
	a.log.Info("memory consolidated",
		"output_len", len(consolidated),
		"keep_recent", ConsolidationKeepRecent,
	)
}

// BuildConsolidationUserMessage assembles the user message for the memory
// consolidation LLM call. The agent's goal anchors relevance; raw memory
// is the primary input; knowledge titles and task summary provide context.
func BuildConsolidationUserMessage(agentID string, goal string, rawMemory string, knowledge string, tasks *TaskSummary) string {
	var b strings.Builder

	fmt.Fprintf(&b, "# Agent: %s\n\n", agentID)

	if goal != "" {
		b.WriteString("## Goal\n\n")
		b.WriteString(goal)
		b.WriteString("\n\n")
	}

	b.WriteString("## Raw Memory Entries\n\n")
	b.WriteString(rawMemory)
	b.WriteString("\n\n")

	if knowledge != "" {
		b.WriteString("## Accessible Knowledge\n\n")
		b.WriteString(knowledge)
		b.WriteString("\n\n")
	}

	if tasks != nil {
		taskText := FormatTaskSnapshot(tasks)
		if taskText != "" {
			b.WriteString("## Task Queue\n\n")
			b.WriteString(taskText)
			b.WriteString("\n\n")
		}
	}

	return b.String()
}

func (a *Agent) dumpConsolidationPrompt(req *types.ChatRequest, resp *types.ChatResponse, errMsg string) {
	if a.promptDebugDir == "" {
		return
	}
	dir := filepath.Join(a.promptDebugDir, a.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		a.log.Error("prompt debug: mkdir failed", "error", err)
		return
	}
	now := time.Now()
	filename := fmt.Sprintf("%s-consolidation.json", now.Format("20060102-150405.000"))

	var pr *promptResponse
	if resp != nil {
		pr = &promptResponse{
			Content: resp.Content,
			Usage:   resp.Usage,
		}
	}
	if errMsg != "" {
		if pr == nil {
			pr = &promptResponse{}
		}
		pr.Error = errMsg
	}

	data, err := json.MarshalIndent(promptDump{
		AgentID:     a.ID + "/consolidation",
		Provider:    "consolidation",
		Model:       req.Model,
		Timestamp:   now,
		Iteration:   0,
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
		Messages:    req.Messages,
		Response:    pr,
	}, "", "  ")
	if err != nil {
		a.log.Error("prompt debug: marshal failed", "error", err)
		return
	}
	if err := os.WriteFile(filepath.Join(dir, filename), data, 0o644); err != nil {
		a.log.Error("prompt debug: write failed", "error", err)
	}
}
