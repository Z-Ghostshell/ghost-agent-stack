package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/Z-Ghostshell/ghost/internal/chanctx"
	"github.com/Z-Ghostshell/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost/internal/events"
	"github.com/Z-Ghostshell/ghost/internal/llm"
	"github.com/Z-Ghostshell/ghost/internal/memory"
	ghostotel "github.com/Z-Ghostshell/ghost/internal/otel"
	"github.com/Z-Ghostshell/ghost/internal/skills"
	"github.com/Z-Ghostshell/ghost/internal/tools"
	"github.com/Z-Ghostshell/ghost/internal/usage"
	"github.com/Z-Ghostshell/ghost/pkg/types"
)

// Agent represents a single running agent with its main loop.
type Agent struct {
	ID     string
	Config types.AgentConfig
	Status types.AgentStatus

	configLoader       *config.Loader
	llmProvider        llm.Provider
	toolRegistry       *tools.Registry
	memory             memory.Provider
	tokenTracker       *usage.Tracker
	skillCatalog       *skills.Catalog
	skillState         skills.StateProvider
	emitter            events.Emitter
	worldCtx           WorldContext
	knowledgeFetcher   func() string
	taskSummaryFetcher func() *TaskSummary
	whisperProvider    llm.Provider
	promptDebugDir     string

	inbox                   chan *Envelope
	started                 time.Time
	savesSinceConsolidation int

	// Ghost Whisper deduplication (heartbeat goroutine only).
	lastWhisperFingerprint [32]byte
	lastWhisperOutcome     whisperOutcome
	lastWhisperCallAt      time.Time

	mu          sync.RWMutex
	cancel      context.CancelFunc
	subscribers map[chan *Envelope]struct{}
	log         *slog.Logger
}

// Envelope wraps a message with routing metadata.
type Envelope struct {
	AgentID    string                  `json:"agent_id"`
	Message    types.Message           `json:"message"`
	Done       bool                    `json:"done,omitempty"`
	Type       string                  `json:"type,omitempty"`
	ChannelCtx *chanctx.ChannelContext `json:"-"`
}

// WorldContext carries world-level markdown that is prepended to every agent's
// system prompt. Populated from the world directory's world.md, laws.md, ghost-whisper.md,
// and tools.md.
type WorldContext struct {
	WorldMD               string
	LawsMD                string
	GhostWhisperMD        string
	MemoryConsolidationMD string
	ToolsMD               string
}

// TaskBrief is a lightweight summary of a single task for Ghost Whisper.
type TaskBrief struct {
	ID          string
	Title       string
	Description string
	Template    string
	Priority    int
	Attempts    int
	Created     time.Time
	Updated     time.Time
}

// TaskSummary holds pre-fetched task queue state for Ghost Whisper.
type TaskSummary struct {
	Intake        []TaskBrief // tasks awaiting intake information
	Todo          []TaskBrief
	Wip           []TaskBrief
	Done          []TaskBrief // finished/cancelled tasks — used by Ghost Whisper to avoid re-creating
	FinishedToday int
}

// SkillBrief is a lightweight summary of an active skill for the briefing.
type SkillBrief struct {
	Name        string
	Description string
}

// AgentSnapshot bundles all pre-fetched dynamic state for a single tick evaluation.
// Fetched once per tick and shared between Ghost Whisper and the agent think-act loop.
type AgentSnapshot struct {
	Goal      string
	Calling   string // calling.md content for Ghost Whisper
	Tasks     *TaskSummary
	Skills    []SkillBrief
	Knowledge string
	Memory    string
}

func (s *AgentSnapshot) needsEvaluation() bool {
	if s.Tasks != nil && (len(s.Tasks.Todo) > 0 || len(s.Tasks.Intake) > 0 || len(s.Tasks.Wip) > 0) {
		return true
	}
	return false
}

// Deps bundles all dependencies needed to construct an agent.
type Deps struct {
	ConfigLoader       *config.Loader
	LLMProvider        llm.Provider
	ToolRegistry       *tools.Registry
	Memory             memory.Provider
	TokenTracker       *usage.Tracker
	SkillCatalog       *skills.Catalog
	SkillState         skills.StateProvider
	EventEmitter       events.Emitter
	World              WorldContext
	KnowledgeFetcher   func() string
	TaskSummaryFetcher func() *TaskSummary
	WhisperProvider    llm.Provider
	PromptDebugDir     string
}

func New(cfg types.AgentConfig, deps Deps) *Agent {
	return &Agent{
		ID:                 cfg.ID,
		Config:             cfg,
		Status:             types.AgentStatusStopped,
		configLoader:       deps.ConfigLoader,
		llmProvider:        deps.LLMProvider,
		toolRegistry:       deps.ToolRegistry,
		memory:             deps.Memory,
		tokenTracker:       deps.TokenTracker,
		skillCatalog:       deps.SkillCatalog,
		skillState:         deps.SkillState,
		emitter:            deps.EventEmitter,
		worldCtx:           deps.World,
		knowledgeFetcher:   deps.KnowledgeFetcher,
		taskSummaryFetcher: deps.TaskSummaryFetcher,
		whisperProvider:    deps.WhisperProvider,
		promptDebugDir:     deps.PromptDebugDir,
		inbox:              make(chan *Envelope, 64),
		started:            time.Now(),
		subscribers:        make(map[chan *Envelope]struct{}),
		log:                slog.With("agent_id", cfg.ID),
	}
}

// SetToolRegistry replaces the agent's tool registry (e.g. after config.md hot-reload).
// Caller must ensure the registry is not in use concurrently during the swap.
func (a *Agent) SetToolRegistry(reg *tools.Registry) {
	a.mu.Lock()
	a.toolRegistry = reg
	a.mu.Unlock()
}

// ToolSpecs returns the current tool specifications (for tests and observability).
func (a *Agent) ToolSpecs() []types.ToolSpec {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.toolRegistry.Specs()
}

// GreetingText returns the expanded greeting.md content (empty if not configured).
func (a *Agent) GreetingText() string {
	return a.configLoader.Get().Greeting
}

// ConfigMD returns the expanded config.md content (provider, limits, tool access, etc.).
func (a *Agent) ConfigMD() string {
	if a.configLoader == nil {
		return ""
	}
	return a.configLoader.Get().Config
}

// Send delivers a message to the agent's inbox.
func (a *Agent) Send(env *Envelope) {
	a.inbox <- env
}

// Subscribe returns a channel that receives all agent output.
// Call Unsubscribe when done to avoid leaks.
func (a *Agent) Subscribe() chan *Envelope {
	ch := make(chan *Envelope, 64)
	a.mu.Lock()
	a.subscribers[ch] = struct{}{}
	a.mu.Unlock()
	return ch
}

// Unsubscribe removes a subscriber channel and closes it.
func (a *Agent) Unsubscribe(ch chan *Envelope) {
	a.mu.Lock()
	delete(a.subscribers, ch)
	a.mu.Unlock()
	close(ch)
}

// broadcast sends an envelope to all subscribers (non-blocking per subscriber).
func (a *Agent) broadcast(env *Envelope) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for ch := range a.subscribers {
		select {
		case ch <- env:
		default:
			a.log.Warn("subscriber channel full, dropping message")
		}
	}
}

// RunOption configures optional Agent.Run behaviour.
type RunOption struct{ status types.AgentStatus }

func (o RunOption) apply(s *types.AgentStatus) { *s = o.status }

// WithInitialStatus sets the agent's status on startup instead of defaulting to "running".
func WithInitialStatus(s types.AgentStatus) RunOption { return RunOption{status: s} }

// Run starts the agent's main loop. Blocks until context is cancelled.
func (a *Agent) Run(ctx context.Context, opts ...RunOption) error {
	a.mu.Lock()
	ctx, a.cancel = context.WithCancel(ctx)
	a.mu.Unlock()
	a.started = time.Now()

	initialStatus := types.AgentStatusRunning
	for _, opt := range opts {
		opt.apply(&initialStatus)
	}
	a.setStatus(initialStatus)
	a.log.Info("agent started", "status", initialStatus)

	heartbeatInterval := time.Duration(a.Config.HeartbeatSec) * time.Second
	if heartbeatInterval <= 0 {
		heartbeatInterval = 30 * time.Second
	}
	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()

	var consolidationCh <-chan time.Time
	if a.Config.ConsolidationIntervalSec > 0 {
		ct := time.NewTicker(time.Duration(a.Config.ConsolidationIntervalSec) * time.Second)
		defer ct.Stop()
		consolidationCh = ct.C
	}

	for {
		select {
		case <-ctx.Done():
			a.setStatus(types.AgentStatusStopped)
			a.log.Info("agent stopped")
			return nil

		case <-consolidationCh:
			a.mu.RLock()
			isIdle := a.Status == types.AgentStatusIdle
			a.mu.RUnlock()
			if isIdle {
				continue
			}
			a.memoryConsolidate(ctx)

		case <-heartbeat.C:
			a.reportHealth()

			a.mu.RLock()
			isIdle := a.Status == types.AgentStatusIdle
			a.mu.RUnlock()
			if isIdle {
				continue
			}

			snap := a.fetchSnapshot()
			todoCount, wipCount, intakeCount := 0, 0, 0
			if snap.Tasks != nil {
				intakeCount, todoCount, wipCount = len(snap.Tasks.Intake), len(snap.Tasks.Todo), len(snap.Tasks.Wip)
			}
			hasTickMessage := strings.TrimSpace(a.Config.TickMessage) != ""
			if !snap.needsEvaluation() && !hasTickMessage {
				a.log.Debug("tick idle", "intake", intakeCount, "todo", todoCount, "wip", wipCount)
				continue
			}

			a.log.Debug("tick: running ghost whisper")
			verdict, whisperSkipped := a.evaluateGhostWhisper(ctx, snap)
			if whisperSkipped {
				continue
			}
			switch {
			case verdict.Exit:
				a.log.Info("ghost whisper: exit")
				a.emitEvent(ctx, types.EventKindStatusChange, types.ImportanceHigh,
					map[string]any{"old_status": string(a.GetStatus()), "new_status": "exiting"}, "")
				a.Stop()
			case verdict.Wake:
				a.log.Info("tick wake", "intake", intakeCount, "todo", todoCount, "wip", wipCount)
				wakeMsg := "Process your task queue."
				if verdict.WakeMessage != "" {
					wakeMsg = verdict.WakeMessage
				} else if intakeCount > 0 && todoCount == 0 && wipCount == 0 {
					wakeMsg = "You have tasks awaiting intake. Conduct intake by asking the user for the required information."
				} else if wipCount > 0 && todoCount == 0 && intakeCount == 0 {
					wakeMsg = "You have tasks in progress from a previous activation. Continue working on them."
				} else if hasTickMessage && todoCount == 0 && wipCount == 0 && intakeCount == 0 {
					wakeMsg = a.Config.TickMessage
				}
				a.handleMessageWithSnapshot(ctx, &Envelope{
					AgentID: "whisper",
					Message: types.Message{
						Role:      "user",
						Content:   wakeMsg,
						Timestamp: time.Now(),
					},
				}, snap)
			default:
				a.log.Debug("tick: verdict sleep")
			}

		case env := <-a.inbox:
			a.handleMessage(ctx, env)
		}
	}
}

// Stop cancels the agent's context.
func (a *Agent) Stop() {
	a.mu.RLock()
	cancel := a.cancel
	a.mu.RUnlock()
	if cancel != nil {
		cancel()
	}
}

// HealthReport returns the current health status.
func (a *Agent) HealthReport() types.HealthReport {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return types.HealthReport{
		AgentID:   a.ID,
		Status:    a.Status,
		Timestamp: time.Now(),
		Uptime:    time.Since(a.started).String(),
	}
}

// Briefing returns the fully assembled briefing text that the agent would
// receive on its next activation — including soul, goal, knowledge, task
// queue, and recent memory. Useful for debugging and CLI inspection.
func (a *Agent) Briefing() string {
	snap := a.fetchSnapshot()
	md := a.configLoader.Get()
	return BuildUserMessage(a.ID, md, a.ToolSpecs(), snap.Skills, snap.Knowledge, snap.Tasks, snap.Memory, "", false)
}

// handleMessage is the entry point for inbox messages (user/agent).
// It fetches a fresh snapshot and delegates to the core loop.
func (a *Agent) handleMessage(ctx context.Context, env *Envelope) {
	snap := a.fetchSnapshot()
	a.handleMessageWithSnapshot(ctx, env, snap)
}

// handleMessageWithSnapshot runs the think-act-observe loop with a pre-fetched snapshot.
// Called directly from the tick path (snapshot already fetched for Ghost Whisper) or
// indirectly via handleMessage for inbox messages.
func (a *Agent) handleMessageWithSnapshot(ctx context.Context, env *Envelope, snap *AgentSnapshot) {
	trigger := "inbox"
	switch env.AgentID {
	case "whisper":
		trigger = "whisper"
	case "world":
		trigger = "tick"
	}
	a.log.Debug("handling message", "role", env.Message.Role, "trigger", trigger)

	tracer := otel.Tracer(ghostotel.TracerName)
	ctx, rootSpan := tracer.Start(ctx, fmt.Sprintf("agent.handle %s", a.ID),
		trace.WithAttributes(
			attribute.String("langfuse.trace.name", a.ID),
			attribute.String("langfuse.user.id", env.AgentID),
			attribute.String("agent.id", a.ID),
			attribute.String("agent.provider", a.Config.LLMProvider),
			attribute.String("agent.model", a.Config.LLMModel),
		))
	defer rootSpan.End()

	if env.ChannelCtx != nil {
		ctx = chanctx.With(ctx, env.ChannelCtx)
	}

	rootSpan.SetAttributes(attribute.String("langfuse.observation.input", truncate(env.Message.Content, 4000)))

	taskID := a.emitEvent(ctx, types.EventKindTaskStart, types.ImportanceNormal,
		map[string]any{"task_description": truncate(env.Message.Content, 500), "trigger": trigger}, "")

	mdFiles := a.configLoader.Get()
	toolSpecs := a.toolRegistry.Specs()

	systemPrompt := BuildSystemPrompt(a.worldCtx)
	isUser := env.Message.Role == "user" && env.AgentID != "whisper" && env.AgentID != "world"
	userContent := BuildUserMessage(a.ID, mdFiles, toolSpecs, snap.Skills, snap.Knowledge, snap.Tasks, snap.Memory, env.Message.Content, isUser)

	var userImages []types.ImagePart
	if len(env.Message.Images) > 0 {
		if a.Config.VisionDisabled {
			userContent += fmt.Sprintf("\n[User sent %d image(s) — vision is not enabled for this agent]", len(env.Message.Images))
		} else {
			userImages = env.Message.Images
		}
	}

	messages := []types.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userContent, Images: userImages, Timestamp: env.Message.Timestamp},
	}

	var pendingAttachments []types.Attachment
	var actionPoints int
	var totalInputTokens, totalOutputTokens int
	var promptDumpRunPrefix string

	for iterations := 0; iterations < a.Config.EffectiveMaxIterations(); iterations++ {
		req := &types.ChatRequest{
			Messages:         messages,
			Tools:            toolSpecs,
			Model:            a.Config.LLMModel,
			MaxTokens:        a.Config.EffectiveMaxTokens(),
			Temperature:      a.Config.EffectiveTemperature(),
			StrictToolParams: true,
		}
		resp, err := a.llmProvider.Chat(ctx, req)
		if err != nil {
			userMsg := "I encountered an unexpected error. Please try again."
			errMsg := err.Error()
			eventData := map[string]any{"error": errMsg}

			var llmErr *llm.LLMError
			if errors.As(err, &llmErr) {
				userMsg = llmErr.UserMessage()
				errMsg = llmErr.Message
				eventData = map[string]any{
					"error":      llmErr.Message,
					"error_kind": string(llmErr.Kind),
					"provider":   llmErr.Provider,
					"model":      llmErr.Model,
				}
				if llmErr.StatusCode != 0 {
					eventData["status_code"] = llmErr.StatusCode
				}
				a.log.Error("llm chat failed",
					"provider", llmErr.Provider,
					"model", llmErr.Model,
					"error_kind", string(llmErr.Kind),
					"status_code", llmErr.StatusCode,
					"error", llmErr.Message,
				)
			} else {
				a.log.Error("llm chat failed", "error", err)
			}

			a.dumpPrompt(&promptDumpRunPrefix, iterations, req, nil, errMsg, nil)
			a.dumpPrompt(&promptDumpRunPrefix, dumpFailed, req, nil, errMsg, &dumpFinalInfo{
				Iteration: iterations, TotalInputTokens: totalInputTokens, TotalOutputTokens: totalOutputTokens,
			})
			rootSpan.RecordError(err)
			rootSpan.SetStatus(codes.Error, errMsg)
			a.emitEvent(ctx, types.EventKindError, types.ImportanceHigh, eventData, taskID)
			a.broadcast(&Envelope{
				AgentID: a.ID,
				Message: types.Message{
					Role:      "assistant",
					Content:   userMsg,
					Timestamp: time.Now(),
				},
				Done: true,
			})
			return
		}

		a.dumpPrompt(&promptDumpRunPrefix, iterations, req, resp, "", nil)

		var iterInputTokens, iterOutputTokens int
		if resp.Usage != nil {
			iterInputTokens = resp.Usage.InputTokens
			iterOutputTokens = resp.Usage.OutputTokens
			totalInputTokens += iterInputTokens
			totalOutputTokens += iterOutputTokens
		}

		if len(resp.ToolCalls) == 0 {
			if a.tokenTracker != nil {
				a.tokenTracker.Record(a.ID, a.Config.LLMProvider, a.Config.LLMModel, iterInputTokens, iterOutputTokens, 0)
			}
			a.dumpPrompt(&promptDumpRunPrefix, dumpSuccess, req, resp, "", &dumpFinalInfo{
				Iteration: iterations, TotalInputTokens: totalInputTokens, TotalOutputTokens: totalOutputTokens,
			})
			rootSpan.SetAttributes(attribute.String("langfuse.observation.output", truncate(resp.Content, 4000)))

			a.emitEvent(ctx, types.EventKindMessage, types.ImportanceNormal,
				map[string]any{"role": "assistant", "content": truncate(resp.Content, 2000), "done": true}, taskID)

			var artifactIDs []string
			for _, att := range pendingAttachments {
				aid := a.emitEvent(ctx, types.EventKindArtifact, types.ImportanceHigh,
					map[string]any{"file_path": att.FilePath, "file_name": att.FileName, "mime_type": att.MimeType, "size": att.Size}, taskID)
				artifactIDs = append(artifactIDs, aid)
			}

			a.emitEvent(ctx, types.EventKindTaskComplete, types.ImportanceHigh,
				map[string]any{"task_description": truncate(env.Message.Content, 500), "result_summary": truncate(resp.Content, 500), "artifact_ids": artifactIDs}, taskID)

			a.broadcast(&Envelope{
				AgentID: a.ID,
				Message: types.Message{
					Role:        "assistant",
					Content:     resp.Content,
					Attachments: pendingAttachments,
					Timestamp:   time.Now(),
				},
				Done: true,
			})

			a.saveMemory(env.Message, resp.Content)
			return
		}

		messages = append(messages, types.Message{
			Role:         "assistant",
			Content:      resp.Content,
			ToolCalls:    resp.ToolCalls,
			RawModelTurn: resp.RawModelTurn,
		})

		prevActionPoints := actionPoints
		skillChanged := false
		for _, call := range resp.ToolCalls {
			a.log.Debug("executing tool", "tool", call.Name, "call_id", call.ID)

			a.emitEvent(ctx, types.EventKindToolCall, types.ImportanceNormal,
				map[string]any{"tool_name": call.Name, "call_id": call.ID, "params": call.Params}, taskID)

			result := a.executeToolTraced(ctx, tracer, call)
			if result.ActionCost != nil {
				actionPoints += *result.ActionCost
			} else {
				actionPoints += a.toolRegistry.ActionCost(call.Name)
			}

			if a.tokenTracker != nil {
				a.tokenTracker.RecordTool(call.Name, len(result.Output))
			}

			if result.ExitCode != 0 || result.Error != "" {
				a.log.Warn("tool execution failed",
					"tool", call.Name,
					"call_id", call.ID,
					"exit_code", result.ExitCode,
					"output", truncate(result.Output, 500),
				)
			}

			a.emitEvent(ctx, types.EventKindToolResult, types.ImportanceNormal,
				map[string]any{"call_id": call.ID, "tool_name": call.Name, "output": truncate(result.Output, 2000), "exit_code": result.ExitCode}, taskID)

			if len(result.Artifacts) > 0 {
				pendingAttachments = append(pendingAttachments, result.Artifacts...)
				for _, att := range result.Artifacts {
					a.emitEvent(ctx, types.EventKindArtifact, types.ImportanceHigh,
						map[string]any{"file_path": att.FilePath, "file_name": att.FileName, "mime_type": att.MimeType, "size": att.Size}, taskID)
				}
			}

			a.broadcast(&Envelope{
				AgentID: a.ID,
				Message: types.Message{
					Role:      "tool",
					Content:   fmt.Sprintf("[%s] %s", call.Name, result.Output),
					ToolName:  call.Name,
					Timestamp: time.Now(),
				},
			})

			content := result.Output
			if content == "" && result.Error != "" {
				content = result.Error
			}
			messages = append(messages, types.Message{
				Role:     "tool",
				Content:  content,
				ToolName: call.Name,
				CallID:   call.ID,
			})

			switch call.Name {
			case "syscall.skill.acquire":
				a.emitEvent(ctx, types.EventKindSkillAcquire, types.ImportanceHigh,
					map[string]any{"skill_name": call.Params["name"]}, taskID)
				skillChanged = true
			case "syscall.skill.drop":
				a.emitEvent(ctx, types.EventKindSkillDrop, types.ImportanceHigh,
					map[string]any{"skill_name": call.Params["name"]}, taskID)
				skillChanged = true
			}
		}

		if skillChanged {
			toolSpecs = a.toolRegistry.Specs()
			newSystemPrompt := BuildSystemPrompt(a.worldCtx)
			messages[0] = types.Message{Role: "system", Content: newSystemPrompt}
			a.log.Debug("refreshed tool specs and system prompt after skill change",
				"tools", len(toolSpecs))
		}

		if a.tokenTracker != nil {
			a.tokenTracker.Record(a.ID, a.Config.LLMProvider, a.Config.LLMModel, iterInputTokens, iterOutputTokens, actionPoints-prevActionPoints)
		}

		if a.Config.MaxActionPoints > 0 && actionPoints >= a.Config.MaxActionPoints {
			a.log.Warn("action point limit reached",
				"action_points", actionPoints,
				"max_action_points", a.Config.MaxActionPoints,
				"iterations", iterations+1,
				"user_message", truncate(env.Message.Content, 200),
			)
			a.dumpPrompt(&promptDumpRunPrefix, dumpFailed, &types.ChatRequest{
				Messages:    messages,
				Tools:       toolSpecs,
				Model:       a.Config.LLMModel,
				MaxTokens:   a.Config.EffectiveMaxTokens(),
				Temperature: a.Config.EffectiveTemperature(),
			}, nil, "action point limit reached", &dumpFinalInfo{
				Iteration: iterations, TotalInputTokens: totalInputTokens, TotalOutputTokens: totalOutputTokens,
			})

			rootSpan.SetAttributes(attribute.String("langfuse.observation.output", "Reached maximum action point limit."))
			a.emitEvent(ctx, types.EventKindTaskComplete, types.ImportanceHigh,
				map[string]any{"task_description": truncate(env.Message.Content, 500), "result_summary": "Reached maximum action point limit."}, taskID)
			a.broadcast(&Envelope{
				AgentID: a.ID,
				Message: types.Message{
					Role:        "assistant",
					Content:     "Reached maximum action point limit.",
					Attachments: pendingAttachments,
					Timestamp:   time.Now(),
				},
				Done: true,
			})
			return
		}
	}

	a.log.Warn("iteration limit reached",
		"iterations", a.Config.EffectiveMaxIterations(),
		"action_points", actionPoints,
		"user_message", truncate(env.Message.Content, 200),
	)
	a.dumpPrompt(&promptDumpRunPrefix, dumpFailed, &types.ChatRequest{
		Messages:    messages,
		Tools:       toolSpecs,
		Model:       a.Config.LLMModel,
		MaxTokens:   a.Config.EffectiveMaxTokens(),
		Temperature: a.Config.EffectiveTemperature(),
	}, nil, "iteration limit reached", &dumpFinalInfo{
		Iteration: a.Config.EffectiveMaxIterations(), TotalInputTokens: totalInputTokens, TotalOutputTokens: totalOutputTokens,
	})

	rootSpan.SetAttributes(attribute.String("langfuse.observation.output", "Reached maximum tool iteration limit."))
	a.emitEvent(ctx, types.EventKindTaskComplete, types.ImportanceHigh,
		map[string]any{"task_description": truncate(env.Message.Content, 500), "result_summary": "Reached maximum tool iteration limit."}, taskID)
	a.broadcast(&Envelope{
		AgentID: a.ID,
		Message: types.Message{
			Role:        "assistant",
			Content:     "Reached maximum tool iteration limit.",
			Attachments: pendingAttachments,
			Timestamp:   time.Now(),
		},
		Done: true,
	})
}

// executeToolTraced wraps a single tool execution in an OTel span.
func (a *Agent) executeToolTraced(ctx context.Context, tracer trace.Tracer, call types.ToolCall) *types.ToolResult {
	ctx, span := tracer.Start(ctx, fmt.Sprintf("tool.execute %s", call.Name),
		trace.WithAttributes(
			attribute.String("tool.name", call.Name),
			attribute.String("tool.call_id", call.ID),
			attribute.String("agent.id", a.ID),
		))
	defer span.End()

	result := a.toolRegistry.Execute(ctx, call)

	span.SetAttributes(
		attribute.Int("tool.exit_code", result.ExitCode),
		attribute.String("tool.output", truncate(result.Output, 2000)),
	)
	if result.Error != "" {
		span.SetAttributes(attribute.String("tool.error", result.Error))
		span.SetStatus(codes.Error, result.Error)
	}
	if len(result.Artifacts) > 0 {
		span.SetAttributes(attribute.Int("tool.artifact_count", len(result.Artifacts)))
	}

	return result
}

func (a *Agent) saveMemory(userMsg types.Message, response string) {
	summary := fmt.Sprintf("**User**: %s\n\n**Assistant**: %s",
		truncate(userMsg.Content, 500),
		truncate(response, 1000),
	)
	if err := a.memory.Save(summary); err != nil {
		a.log.Error("failed to save memory", "error", err)
		return
	}
	a.savesSinceConsolidation++
}

// fetchSnapshot gathers all dynamic agent state in a single pass.
// The snapshot is shared between Ghost Whisper and the agent think-act loop.
func (a *Agent) fetchSnapshot() *AgentSnapshot {
	snap := &AgentSnapshot{}

	mdFiles := a.configLoader.Get()
	snap.Goal = mdFiles.Goal
	snap.Calling = mdFiles.Calling

	if a.taskSummaryFetcher != nil {
		snap.Tasks = a.taskSummaryFetcher()
	}

	if a.skillState != nil && a.skillCatalog != nil {
		for _, name := range a.skillState.Active() {
			if sk, ok := a.skillCatalog.Get(name); ok {
				snap.Skills = append(snap.Skills, SkillBrief{Name: sk.Name, Description: sk.Description})
			}
		}
	}

	if a.knowledgeFetcher != nil {
		snap.Knowledge = a.knowledgeFetcher()
	}

	mem, err := a.memory.Retrieve()
	if err != nil {
		a.log.Error("failed to retrieve memory for snapshot", "error", err)
	}
	snap.Memory = mem

	return snap
}

func (a *Agent) emitEvent(ctx context.Context, kind types.EventKind, importance types.EventImportance, data map[string]any, parentID string) string {
	if a.emitter == nil {
		return ""
	}
	ev := &types.Event{
		ID:         types.NewEventID(),
		AgentID:    a.ID,
		Archetype:  a.Config.Archetype,
		Kind:       kind,
		Importance: importance,
		Timestamp:  time.Now(),
		Data:       data,
		ParentID:   parentID,
	}
	a.emitter.Emit(ctx, ev)
	return ev.ID
}

func (a *Agent) reportHealth() {
}

func (a *Agent) setStatus(s types.AgentStatus) {
	a.mu.Lock()
	old := a.Status
	a.Status = s
	a.mu.Unlock()
	if old != s {
		a.emitEvent(context.Background(), types.EventKindStatusChange, types.ImportanceHigh,
			map[string]any{"old_status": string(old), "new_status": string(s)}, "")
	}
}

// GetStatus returns the current agent status under a read lock.
func (a *Agent) GetStatus() types.AgentStatus {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.Status
}

// SetIdle transitions the agent to idle (warm standby). The agent stays in
// memory and continues processing inbox messages, but skips Ghost Whisper.
func (a *Agent) SetIdle() { a.setStatus(types.AgentStatusIdle) }

// SetRunning transitions an idle agent back to full running mode.
func (a *Agent) SetRunning() { a.setStatus(types.AgentStatusRunning) }

// promptResponse captures the LLM response (or error) for debug dumps.
type promptResponse struct {
	Content   string            `json:"content"`
	ToolCalls []types.ToolCall  `json:"tool_calls,omitempty"`
	Usage     *types.TokenUsage `json:"usage,omitempty"`
	Error     string            `json:"error,omitempty"`
}

// promptDump is the JSON structure written to the prompt debug directory.
type promptDump struct {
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
	Response          *promptResponse       `json:"response,omitempty"`
}

// dumpFinalInfo carries extra metadata for the final (SUC/FAILED) dump.
type dumpFinalInfo struct {
	Iteration         int
	TotalInputTokens  int
	TotalOutputTokens int
}

const (
	dumpFailed  = -1
	dumpSuccess = -2
)

func (a *Agent) dumpPrompt(runPrefix *string, iteration int, req *types.ChatRequest, resp *types.ChatResponse, errMsg string, final *dumpFinalInfo) {
	if a.promptDebugDir == "" {
		return
	}
	dir := filepath.Join(a.promptDebugDir, a.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		a.log.Error("prompt debug: mkdir failed", "error", err)
		return
	}
	now := time.Now()
	ts := now.Format("20060102-150405.000")
	if *runPrefix == "" {
		*runPrefix = ts
	}
	prefix := *runPrefix

	var filename string
	var status string
	jsonIteration := iteration
	switch iteration {
	case dumpFailed:
		filename = fmt.Sprintf("%s-FAILED.json", prefix)
		status = "FAILED"
	case dumpSuccess:
		filename = fmt.Sprintf("%s-SUC.json", prefix)
		status = "SUC"
	default:
		filename = fmt.Sprintf("%s-iter%d.json", prefix, iteration)
	}

	if final != nil {
		jsonIteration = final.Iteration
	}

	var pr *promptResponse
	if resp != nil {
		pr = &promptResponse{
			Content:   resp.Content,
			ToolCalls: resp.ToolCalls,
			Usage:     resp.Usage,
		}
	}
	if errMsg != "" {
		if pr == nil {
			pr = &promptResponse{}
		}
		pr.Error = errMsg
	}

	dump := promptDump{
		AgentID:        a.ID,
		Provider:       a.Config.LLMProvider,
		Model:          req.Model,
		Timestamp:      now,
		Iteration:      jsonIteration,
		Status:         status,
		MaxTokens:      req.MaxTokens,
		Temperature:    req.Temperature,
		Messages:       req.Messages,
		Tools:          req.Tools,
		ResponseFormat: req.ResponseFormat,
		Response:       pr,
	}
	if final != nil {
		dump.TotalInputTokens = final.TotalInputTokens
		dump.TotalOutputTokens = final.TotalOutputTokens
	}

	data, err := json.MarshalIndent(dump, "", "  ")
	if err != nil {
		a.log.Error("prompt debug: marshal failed", "error", err)
		return
	}
	if err := os.WriteFile(filepath.Join(dir, filename), data, 0o644); err != nil {
		a.log.Error("prompt debug: write failed", "error", err)
		return
	}

	// After producing FAILED or SUC, remove iteration files for this run
	if iteration == dumpFailed || iteration == dumpSuccess {
		matches, _ := filepath.Glob(filepath.Join(dir, prefix+"-iter*.json"))
		for _, p := range matches {
			_ = os.Remove(p)
		}
	}
}

func BuildSystemPrompt(wc WorldContext) string {
	var b strings.Builder

	if wc.WorldMD != "" {
		b.WriteString(wc.WorldMD)
		b.WriteString("\n\n")
	}
	if wc.LawsMD != "" {
		b.WriteString(wc.LawsMD)
		b.WriteString("\n\n")
	}
	if wc.ToolsMD != "" {
		b.WriteString(wc.ToolsMD)
		b.WriteString("\n\n")
	}

	b.WriteString("## How You Operate\n\n")
	b.WriteString("You are an AI agent in the Ghost in the Shell engine. You serve a business\n")
	b.WriteString("through a team of specialized agents. End users reach you through channels\n")
	b.WriteString("(Slack, Discord, etc.).\n\n")
	b.WriteString("On each activation you receive a briefing with your identity, current knowledge,\n")
	b.WriteString("task queue, and recent history — followed by either:\n")
	b.WriteString("- A message from an end user asking you something or requesting work\n")
	b.WriteString("- An internal activation to process your task queue\n\n")
	b.WriteString("You may call tools to act. Each tool returns a result.\n")
	b.WriteString("Continue thinking and acting until you have a final response.\n\n")
	b.WriteString("When a user asks you to do work directly, you may execute it without creating\n")
	b.WriteString("a task. For long-running work, use channel.send to acknowledge before proceeding.\n")
	b.WriteString("Do not send a channel.send at the end — your final response is the completion.\n\n")
	b.WriteString("No tool call = end of your turn. If you cannot finish in one activation,\n")
	b.WriteString("report what you did and what remains.\n\n")

	return b.String()
}

// BuildUserMessage assembles the per-activation user message. It wraps the
// agent's identity, objective, knowledge, task queue, and memory in composable
// XML-tagged sections inside a <briefing> block, then appends the actual
// message. End-user messages are clearly labeled; internal activations
// (whisper wake) are passed through.
func BuildUserMessage(agentID string, md *config.MDFiles, toolSpecs []types.ToolSpec, skills []SkillBrief, knowledge string, tasks *TaskSummary, memoryStr string, message string, isUserMessage bool) string {
	var b strings.Builder

	fmt.Fprintf(&b, "<briefing agent=%q>\n", agentID)

	if md != nil && md.Soul != "" {
		b.WriteString("\n<soul>\n")
		b.WriteString(md.Soul)
		b.WriteString("\n</soul>\n")
	}

	if md != nil && md.Goal != "" {
		b.WriteString("\n<goal>\n")
		b.WriteString(md.Goal)
		b.WriteString("\n</goal>\n")
	}

	if md != nil && md.Agent != "" {
		b.WriteString("\n<agent>\n")
		b.WriteString(md.Agent)
		b.WriteString("\n</agent>\n")
	}

	if md != nil && md.User != "" {
		b.WriteString("\n")
		b.WriteString(md.User)
		b.WriteString("\n")
	}

	if len(toolSpecs) > 0 {
		b.WriteString("\n<tools>\n")
		for _, ts := range toolSpecs {
			fmt.Fprintf(&b, "- %s: %s\n", ts.Name, ts.Description)
		}
		b.WriteString("</tools>\n")
	}

	skillText := FormatSkillSnapshot(skills)
	if skillText != "" {
		b.WriteString("\n<skills>\n")
		b.WriteString(skillText)
		b.WriteString("\n</skills>\n")
	}

	if knowledge != "" {
		b.WriteString("\n<knowledge>\n")
		b.WriteString(knowledge)
		b.WriteString("\n</knowledge>\n")
	}

	taskText := FormatTaskSnapshot(tasks)
	if taskText != "" {
		b.WriteString("\n<tasks>\n")
		b.WriteString(taskText)
		b.WriteString("\n</tasks>\n")
	}

	if memoryStr != "" {
		b.WriteString("\n<memory>\n")
		b.WriteString(memoryStr)
		b.WriteString("\n</memory>\n")
	}

	b.WriteString("\n</briefing>\n\n")

	if isUserMessage {
		b.WriteString("The user says:\n")
	}
	b.WriteString(message)
	return b.String()
}

// FormatKnowledgeBriefing wraps raw knowledge entries in a <knowledge> tag.
// Returns empty string when knowledge is empty.
func FormatKnowledgeBriefing(knowledge string) string {
	if knowledge == "" {
		return ""
	}
	return "<knowledge>\n" + knowledge + "\n</knowledge>\n"
}

// FormatTaskBriefing wraps a TaskSummary in a <tasks> tag.
// Returns empty string when there is no task data.
func FormatTaskBriefing(ts *TaskSummary) string {
	text := FormatTaskSnapshot(ts)
	if text == "" {
		return ""
	}
	return "<tasks>\n" + text + "\n</tasks>\n"
}

// FormatSkillSnapshot renders a list of active skills into human-readable text.
// Returns empty string when there are no skills.
func FormatSkillSnapshot(skills []SkillBrief) string {
	if len(skills) == 0 {
		return ""
	}
	var b strings.Builder
	for _, sk := range skills {
		fmt.Fprintf(&b, "- **%s** — %s\n", sk.Name, sk.Description)
	}
	return strings.TrimRight(b.String(), "\n")
}

// FormatTaskSnapshot renders a TaskSummary into human-readable text for the
// agent's briefing. Returns empty string when there is no task data.
func FormatTaskSnapshot(ts *TaskSummary) string {
	if ts == nil {
		return ""
	}
	var b strings.Builder

	if len(ts.Intake) > 0 {
		fmt.Fprintf(&b, "### Intake (%d)\n", len(ts.Intake))
		b.WriteString("These tasks need information collected before they can proceed.\n")
		for _, t := range ts.Intake {
			fmt.Fprintf(&b, "- [P%d] %s (%s)\n", t.Priority, t.Title, t.ID)
			if t.Description != "" {
				fmt.Fprintf(&b, "  %s\n", t.Description)
			}
		}
		b.WriteString("\n")
	}

	if len(ts.Todo) > 0 {
		fmt.Fprintf(&b, "### TODO (%d)\n", len(ts.Todo))
		for _, t := range ts.Todo {
			fmt.Fprintf(&b, "- [P%d] %s (%s)\n", t.Priority, t.Title, t.ID)
			if t.Description != "" {
				fmt.Fprintf(&b, "  %s\n", t.Description)
			}
		}
	} else {
		b.WriteString("### TODO (0)\n")
		b.WriteString("No pending tasks.\n")
	}

	if len(ts.Wip) > 0 {
		fmt.Fprintf(&b, "\n### In Progress (%d)\n", len(ts.Wip))
		for _, t := range ts.Wip {
			fmt.Fprintf(&b, "- %s (%s)\n", t.Title, t.ID)
			if t.Description != "" {
				fmt.Fprintf(&b, "  %s\n", t.Description)
			}
		}
	}

	if ts.FinishedToday > 0 {
		fmt.Fprintf(&b, "\nFinished today: %d\n", ts.FinishedToday)
	}

	return strings.TrimRight(b.String(), "\n")
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
