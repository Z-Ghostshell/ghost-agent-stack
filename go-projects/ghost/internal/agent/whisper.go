package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/llm"
	ghostotel "github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/otel"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const (
	whisperCompactMemoryRunes    = 1000
	whisperCompactKnowledgeRunes = 1000
	whisperCompactGoalRunes      = 500
	whisperCompactDoneMax        = 5
)

type whisperOutcome uint8

const (
	whisperOutcomeNone whisperOutcome = iota
	whisperOutcomeSleep
	whisperOutcomeWake
	whisperOutcomeExit
)

// whisperFingerprintTask is used for JSON serialization in WhisperEvaluationFingerprint.
type whisperFingerprintTask struct {
	ID          string `json:"id,omitempty"`
	Title       string `json:"title"`
	Template    string `json:"template,omitempty"`
	Priority    int    `json:"priority"`
	Attempts    int    `json:"attempts"`
	CreatedNano int64  `json:"created_nano"`
	UpdatedNano int64  `json:"updated_nano"`
}

type whisperFingerprintPayload struct {
	Intake         []whisperFingerprintTask `json:"intake"`
	Todo           []whisperFingerprintTask `json:"todo"`
	Wip            []whisperFingerprintTask `json:"wip"`
	Done           []whisperFingerprintTask `json:"done"`
	Goal           string                   `json:"goal"`
	Calling        string                   `json:"calling"`
	Memory         string                   `json:"memory"`
	Knowledge      string                   `json:"knowledge"`
	TickMessage    string                   `json:"tick_message"`
	WhisperContext string                   `json:"whisper_context"`
}

func taskBriefToFingerprint(t TaskBrief) whisperFingerprintTask {
	return whisperFingerprintTask{
		ID:          t.ID,
		Title:       t.Title,
		Template:    t.Template,
		Priority:    t.Priority,
		Attempts:    t.Attempts,
		CreatedNano: t.Created.UnixNano(),
		UpdatedNano: t.Updated.UnixNano(),
	}
}

// WhisperEvaluationFingerprint hashes stable snapshot inputs for Ghost Whisper skip logic.
func WhisperEvaluationFingerprint(snap *AgentSnapshot, cfg types.AgentConfig) [32]byte {
	var p whisperFingerprintPayload
	p.Goal = snap.Goal
	p.Calling = snap.Calling
	p.Memory = snap.Memory
	p.Knowledge = snap.Knowledge
	p.TickMessage = strings.TrimSpace(cfg.TickMessage)
	p.WhisperContext = cfg.EffectiveWhisperContext()
	if snap.Tasks != nil {
		for _, t := range snap.Tasks.Intake {
			p.Intake = append(p.Intake, taskBriefToFingerprint(t))
		}
		for _, t := range snap.Tasks.Todo {
			p.Todo = append(p.Todo, taskBriefToFingerprint(t))
		}
		for _, t := range snap.Tasks.Wip {
			p.Wip = append(p.Wip, taskBriefToFingerprint(t))
		}
		for _, t := range snap.Tasks.Done {
			p.Done = append(p.Done, taskBriefToFingerprint(t))
		}
	}
	buf, err := json.Marshal(p)
	if err != nil {
		return sha256.Sum256(nil)
	}
	return sha256.Sum256(buf)
}

func (a *Agent) applyWhisperState(fp [32]byte, v *WhisperVerdict, llmOK bool) {
	a.lastWhisperFingerprint = fp
	switch {
	case v.Exit:
		a.lastWhisperOutcome = whisperOutcomeExit
	case v.Wake:
		a.lastWhisperOutcome = whisperOutcomeWake
	default:
		a.lastWhisperOutcome = whisperOutcomeSleep
	}
	if llmOK {
		a.lastWhisperCallAt = time.Now()
	}
}

// evaluateGhostWhisper applies fingerprint/interval skips, then runs the LLM when needed.
func (a *Agent) evaluateGhostWhisper(ctx context.Context, snap *AgentSnapshot) (verdict *WhisperVerdict, skipped bool) {
	fp := WhisperEvaluationFingerprint(snap, a.Config)

	if a.whisperProvider == nil || a.worldCtx.GhostWhisperMD == "" {
		v := &WhisperVerdict{Wake: true}
		a.applyWhisperState(fp, v, false)
		return v, false
	}

	if !a.Config.WhisperFingerprintSkipDisabled {
		if a.lastWhisperOutcome == whisperOutcomeSleep && fp == a.lastWhisperFingerprint {
			tracer := otel.Tracer(ghostotel.TracerName)
			_, span := tracer.Start(ctx, fmt.Sprintf("ghost.whisper %s", a.ID))
			span.SetAttributes(
				attribute.Bool("whisper.skipped", true),
				attribute.String("whisper.skip_reason", "unchanged_fingerprint"),
			)
			span.End()
			a.log.Debug("ghost whisper skipped: unchanged fingerprint")
			return &WhisperVerdict{}, true
		}
	}

	if a.Config.WhisperMinIntervalSec > 0 && !a.lastWhisperCallAt.IsZero() && fp == a.lastWhisperFingerprint {
		min := time.Duration(a.Config.WhisperMinIntervalSec) * time.Second
		if elapsed := time.Since(a.lastWhisperCallAt); elapsed < min {
			tracer := otel.Tracer(ghostotel.TracerName)
			_, span := tracer.Start(ctx, fmt.Sprintf("ghost.whisper %s", a.ID))
			span.SetAttributes(
				attribute.Bool("whisper.skipped", true),
				attribute.String("whisper.skip_reason", "min_interval"),
			)
			span.End()
			a.log.Debug("ghost whisper skipped: min interval", "elapsed", elapsed, "min", min)
			return &WhisperVerdict{}, true
		}
	}

	v, llmOK := a.ghostWhisper(ctx, snap)
	a.applyWhisperState(fp, v, llmOK)
	return v, false
}

// WhisperVerdict is the output from the Ghost Whisper LLM call.
// The LLM returns a single-line text verdict: WAKE, SLEEP, or EXIT.
type WhisperVerdict struct {
	Wake        bool   `json:"wake"`
	Exit        bool   `json:"exit"`
	WakeMessage string `json:"wake_message,omitempty"`
}

const WhisperMaxTokens = 1024
const WhisperTemperature = 0.1

// ShouldSuppressIdleWhisperWake returns true when the heartbeat should not run
// a think-act cycle despite a WAKE verdict: empty task queue, chat already
// answered in memory, or a relay-style wake message that duplicates inbox delivery.
func ShouldSuppressIdleWhisperWake(snap *AgentSnapshot, verdict *WhisperVerdict) bool {
	if verdict == nil || !verdict.Wake || snap.needsEvaluation() {
		return false
	}
	if isWhisperRelayWakeMessage(verdict.WakeMessage) {
		return true
	}
	if !memoryLastExchangeComplete(snap.Memory) {
		return false
	}
	return !isTaskDirectiveWakeMessage(verdict.WakeMessage)
}

func isWhisperRelayWakeMessage(msg string) bool {
	lower := strings.ToLower(strings.TrimSpace(msg))
	if lower == "" {
		return false
	}
	if strings.Contains(lower, "user message exists") {
		return true
	}
	if strings.Contains(lower, "user message") && strings.Contains(lower, "respond") {
		return true
	}
	return false
}

func isTaskDirectiveWakeMessage(msg string) bool {
	lower := strings.ToLower(strings.TrimSpace(msg))
	if lower == "" {
		return false
	}
	for _, k := range []string{
		"todo", "wip", "intake", "task", "calling", "knowledge",
		"template", "syscall.task", "createself", "continue",
	} {
		if strings.Contains(lower, k) {
			return true
		}
	}
	return false
}

// memoryLastExchangeComplete reports whether the most recent memory block
// already has an assistant reply (conversation caught up for whisper purposes).
func memoryLastExchangeComplete(mem string) bool {
	mem = strings.TrimSpace(mem)
	if mem == "" {
		return true
	}
	parts := strings.Split(mem, "---")
	for i := len(parts) - 1; i >= 0; i-- {
		block := strings.TrimSpace(parts[i])
		if block == "" {
			continue
		}
		return strings.Contains(block, "**Assistant**:")
	}
	return false
}

// ParseWhisperVerdict parses a text-format verdict from Ghost Whisper.
// Expected format: first word is the verdict keyword (WAKE/SLEEP/EXIT),
// everything after it is the wake_message (WAKE only). Models frequently emit
// punctuation after the keyword ("WAKE: msg", "WAKE - msg", "WAKE:msg"); the
// keyword is taken as the leading run of letters and any separator punctuation
// before the message is stripped, so these variants all parse.
func ParseWhisperVerdict(s string) (*WhisperVerdict, error) {
	line := strings.TrimSpace(s)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	keyword, msg := splitWhisperVerdict(line)
	keyword = strings.ToUpper(keyword)
	switch keyword {
	case "WAKE":
		return &WhisperVerdict{Wake: true, WakeMessage: msg}, nil
	case "SLEEP":
		return &WhisperVerdict{}, nil
	case "EXIT":
		return &WhisperVerdict{Exit: true}, nil
	default:
		return nil, fmt.Errorf("unknown whisper verdict keyword: %q (raw: %s)", keyword, s)
	}
}

// splitWhisperVerdict separates the leading alphabetic keyword from the rest of
// the line. Separator punctuation and whitespace between the keyword and the
// message (":", " ", "-", "—", ".", ",", "：") are trimmed from the message.
func splitWhisperVerdict(line string) (keyword, msg string) {
	i := 0
	for i < len(line) {
		c := line[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			i++
			continue
		}
		break
	}
	keyword = line[:i]
	rest := strings.TrimLeft(line[i:], " \t:：-—.,")
	return keyword, strings.TrimSpace(rest)
}

// ghostWhisper runs the Ghost Whisper LLM call. Caller must ensure WhisperProvider
// and GhostWhisperMD are set; otherwise use evaluateGhostWhisper.
// The bool is true when the HTTP/API call completed (record lastWhisperCallAt); false on transport failure before a response.
func (a *Agent) ghostWhisper(ctx context.Context, snap *AgentSnapshot) (*WhisperVerdict, bool) {
	tracer := otel.Tracer(ghostotel.TracerName)
	ctx, span := tracer.Start(ctx, fmt.Sprintf("ghost.whisper %s", a.ID),
		trace.WithAttributes(
			attribute.String("agent.id", a.ID),
		))
	defer span.End()

	whisperLLM, err := a.effectiveWhisperProvider()
	if err != nil {
		a.log.Error("ghost whisper: failed to resolve provider", "error", err)
		span.RecordError(err)
		return &WhisperVerdict{Wake: true}, false
	}

	userMsg := BuildWhisperUserMessage(a.ID, a.Config, snap)

	whisperThinkingBudget := 0
	req := &types.ChatRequest{
		Messages: []types.Message{
			{Role: "system", Content: a.worldCtx.GhostWhisperMD},
			{Role: "user", Content: userMsg},
		},
		Model:                a.EffectiveWhisperModel(),
		MaxTokens:            WhisperMaxTokens,
		Temperature:          WhisperTemperature,
		GeminiThinkingBudget: &whisperThinkingBudget,
	}

	if a.toolRegistry != nil && sensitiveSpecs(a.toolRegistry.Specs()) {
		ctx = llm.WithPrivateDiagnostics(ctx)
	}
	resp, err := whisperLLM.Chat(ctx, req)
	if err != nil {
		safeErr := llm.DiagnosticError(ctx, err)
		errMsg := safeErr.Error()
		var llmErr *llm.LLMError
		if errors.As(err, &llmErr) {
			a.log.Error("ghost whisper failed",
				"provider", llmErr.Provider,
				"model", llmErr.Model,
				"error_kind", string(llmErr.Kind),
				"status_code", llmErr.StatusCode,
				"error", errMsg,
			)
		} else {
			a.log.Error("ghost whisper failed", "error", safeErr)
		}
		a.dumpWhisperPrompt(req, nil, errMsg)
		span.RecordError(safeErr)
		return &WhisperVerdict{Wake: true}, false
	}

	if resp.Usage != nil && a.tokenTracker != nil {
		a.tokenTracker.Record(a.ID+"/whisper", a.EffectiveLLMProvider(), req.Model, resp.Usage.InputTokens, resp.Usage.OutputTokens, 0)
	}

	verdict, parseErr := ParseWhisperVerdict(resp.Content)
	if parseErr != nil {
		safeErr := llm.DiagnosticError(ctx, parseErr)
		a.log.Error("ghost whisper: parse verdict", "error", safeErr)
		span.RecordError(safeErr)
		a.dumpWhisperPrompt(req, resp, parseErr.Error())
		return &WhisperVerdict{Wake: true}, true
	}

	a.dumpWhisperPrompt(req, resp, "")

	span.SetAttributes(
		attribute.Bool("whisper.wake", verdict.Wake),
		attribute.Bool("whisper.exit", verdict.Exit),
	)

	a.log.Debug("ghost whisper verdict",
		"wake", verdict.Wake,
		"exit", verdict.Exit,
	)

	return verdict, true
}

func (a *Agent) dumpWhisperPrompt(req *types.ChatRequest, resp *types.ChatResponse, errMsg string) {
	if a.promptDebugDir == "" {
		return
	}
	a.dumpAuxiliaryPrompt("whisper", req, resp, errMsg)
}

// BuildWhisperUserMessage assembles the user message for Ghost Whisper (not the main agent briefing).
func BuildWhisperUserMessage(agentID string, cfg types.AgentConfig, snap *AgentSnapshot) string {
	if cfg.EffectiveWhisperContext() == "compact" {
		return buildWhisperUserMessageCompact(agentID, cfg, snap)
	}
	return buildWhisperUserMessageFull(agentID, cfg, snap)
}

func whisperTruncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	n := 0
	for i := range s {
		if n >= maxRunes {
			return s[:i] + "\n\n(truncated)"
		}
		n++
	}
	return s
}

func buildWhisperUserMessageFull(agentID string, cfg types.AgentConfig, snap *AgentSnapshot) string {
	var b strings.Builder

	name := cfg.Name
	if name == "" {
		name = cfg.Archetype
	}

	fmt.Fprintf(&b, "# Agent: %s (%s)\n\n", name, agentID)
	fmt.Fprintf(&b, "Kind: %s\n\n", cfg.Kind)

	if snap.Goal != "" {
		b.WriteString("## Goal\n\n")
		b.WriteString(snap.Goal)
		b.WriteString("\n\n")
	}

	b.WriteString("## Task Queue\n\n")
	if snap.Tasks != nil {
		if len(snap.Tasks.Intake) > 0 {
			fmt.Fprintf(&b, "- INTAKE: %d (awaiting information)\n", len(snap.Tasks.Intake))
			for _, t := range snap.Tasks.Intake {
				age := time.Since(t.Created).Truncate(time.Second)
				tmpl := ""
				if t.Template != "" {
					tmpl = fmt.Sprintf(", template=%s", t.Template)
				}
				fmt.Fprintf(&b, "  - %q (priority %d, created %s ago%s)\n", t.Title, t.Priority, age, tmpl)
			}
		}
		if len(snap.Tasks.Todo) > 0 {
			fmt.Fprintf(&b, "- TODO: %d\n", len(snap.Tasks.Todo))
			for _, t := range snap.Tasks.Todo {
				age := time.Since(t.Created).Truncate(time.Second)
				tmpl := ""
				if t.Template != "" {
					tmpl = fmt.Sprintf(", template=%s", t.Template)
				}
				fmt.Fprintf(&b, "  - %q (priority %d, created %s ago%s)\n", t.Title, t.Priority, age, tmpl)
			}
		} else {
			b.WriteString("- TODO: 0\n")
		}
		if len(snap.Tasks.Wip) > 0 {
			fmt.Fprintf(&b, "- WIP: %d\n", len(snap.Tasks.Wip))
			for _, t := range snap.Tasks.Wip {
				wipAge := time.Since(t.Updated).Truncate(time.Second)
				tmpl := ""
				if t.Template != "" {
					tmpl = fmt.Sprintf(", template=%s", t.Template)
				}
				fmt.Fprintf(&b, "  - %q (attempts=%d, wip since %s ago%s)\n", t.Title, t.Attempts, wipAge, tmpl)
			}
		} else {
			b.WriteString("- WIP: 0\n")
		}
		fmt.Fprintf(&b, "- Finished today: %d\n", snap.Tasks.FinishedToday)
	} else {
		b.WriteString("(no task data available)\n")
	}
	b.WriteString("\n")

	if snap.Tasks != nil && len(snap.Tasks.Done) > 0 {
		b.WriteString("## Done Tasks\n\n")
		for _, t := range snap.Tasks.Done {
			tmpl := ""
			if t.Template != "" {
				tmpl = fmt.Sprintf(" (template=%s)", t.Template)
			}
			fmt.Fprintf(&b, "- %q%s\n", t.Title, tmpl)
		}
		b.WriteString("\n")
	}

	if snap.Calling != "" {
		b.WriteString("## Calling\n\n")
		b.WriteString(snap.Calling)
		b.WriteString("\n\n")
	}

	if snap.Memory != "" {
		b.WriteString("## Recent Memory\n\n")
		b.WriteString(snap.Memory)
		b.WriteString("\n\n")
	}

	if snap.Knowledge != "" {
		b.WriteString("## Accessible Knowledge\n\n")
		b.WriteString(snap.Knowledge)
		b.WriteString("\n\n")
	}

	return b.String()
}

func buildWhisperUserMessageCompact(agentID string, cfg types.AgentConfig, snap *AgentSnapshot) string {
	var b strings.Builder

	name := cfg.Name
	if name == "" {
		name = cfg.Archetype
	}

	fmt.Fprintf(&b, "# Agent: %s (%s)\n\n", name, agentID)
	fmt.Fprintf(&b, "Kind: %s\n\n", cfg.Kind)

	if snap.Goal != "" {
		b.WriteString("## Goal (summary)\n\n")
		b.WriteString(whisperTruncateRunes(snap.Goal, whisperCompactGoalRunes))
		b.WriteString("\n\n")
	}

	b.WriteString("## Task Queue\n\n")
	if snap.Tasks != nil {
		if len(snap.Tasks.Intake) > 0 {
			fmt.Fprintf(&b, "- INTAKE: %d (awaiting information)\n", len(snap.Tasks.Intake))
			for _, t := range snap.Tasks.Intake {
				tmpl := ""
				if t.Template != "" {
					tmpl = fmt.Sprintf(", template=%s", t.Template)
				}
				created := t.Created.Format(time.RFC3339Nano)
				fmt.Fprintf(&b, "  - %q (priority %d, created %s%s)\n", t.Title, t.Priority, created, tmpl)
			}
		}
		if len(snap.Tasks.Todo) > 0 {
			fmt.Fprintf(&b, "- TODO: %d\n", len(snap.Tasks.Todo))
			for _, t := range snap.Tasks.Todo {
				tmpl := ""
				if t.Template != "" {
					tmpl = fmt.Sprintf(", template=%s", t.Template)
				}
				created := t.Created.Format(time.RFC3339Nano)
				fmt.Fprintf(&b, "  - %q (priority %d, created %s%s)\n", t.Title, t.Priority, created, tmpl)
			}
		} else {
			b.WriteString("- TODO: 0\n")
		}
		if len(snap.Tasks.Wip) > 0 {
			fmt.Fprintf(&b, "- WIP: %d\n", len(snap.Tasks.Wip))
			for _, t := range snap.Tasks.Wip {
				tmpl := ""
				if t.Template != "" {
					tmpl = fmt.Sprintf(", template=%s", t.Template)
				}
				updated := t.Updated
				if updated.IsZero() {
					updated = t.Created
				}
				fmt.Fprintf(&b, "  - %q (attempts=%d, updated %s%s)\n", t.Title, t.Attempts, updated.Format(time.RFC3339Nano), tmpl)
			}
		} else {
			b.WriteString("- WIP: 0\n")
		}
		fmt.Fprintf(&b, "- Finished today: %d\n", snap.Tasks.FinishedToday)
	} else {
		b.WriteString("(no task data available)\n")
	}
	b.WriteString("\n")

	if snap.Tasks != nil && len(snap.Tasks.Done) > 0 {
		b.WriteString("## Done Tasks\n\n")
		done := snap.Tasks.Done
		if len(done) > whisperCompactDoneMax {
			fmt.Fprintf(&b, "(showing last %d of %d)\n\n", whisperCompactDoneMax, len(snap.Tasks.Done))
			done = done[len(done)-whisperCompactDoneMax:]
		}
		for _, t := range done {
			tmpl := ""
			if t.Template != "" {
				tmpl = fmt.Sprintf(" (template=%s)", t.Template)
			}
			fmt.Fprintf(&b, "- %q%s\n", t.Title, tmpl)
		}
		b.WriteString("\n")
	}

	if snap.Calling != "" {
		b.WriteString("## Calling\n\n")
		b.WriteString(snap.Calling)
		b.WriteString("\n\n")
	}

	if snap.Memory != "" {
		b.WriteString("## Recent Memory\n\n")
		b.WriteString(whisperTruncateRunes(snap.Memory, whisperCompactMemoryRunes))
		b.WriteString("\n\n")
	}

	if snap.Knowledge != "" {
		b.WriteString("## Accessible Knowledge\n\n")
		b.WriteString(whisperTruncateRunes(snap.Knowledge, whisperCompactKnowledgeRunes))
		b.WriteString("\n\n")
	}

	return b.String()
}
