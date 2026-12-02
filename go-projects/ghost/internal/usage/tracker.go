package usage

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

type AgentStats struct {
	AgentID      string
	Provider     string
	Model        string
	InputTokens  int64
	OutputTokens int64
	ActionPoints int64
	Calls        int64
	LLMFailures  int64
}

type usageEvent struct {
	agentID      string
	provider     string
	model        string
	inputTokens  int
	outputTokens int
	actionPoints int
	llmFailure   bool // when true, only LLMFailures is persisted (failed Chat, no tokens)
}

// bucketKey is the aggregation key for daily pre-aggregation.
type bucketKey struct {
	agentID  string
	provider string
	model    string
	day      time.Time // truncated to calendar day (UTC)
}

// PersistentStore is the subset of store.TokenUsageStore needed by the tracker.
type PersistentStore interface {
	Upsert(ctx context.Context, buckets []store.TokenUsageBucket) error
	QuerySince(ctx context.Context, cutoff time.Time) ([]store.TokenUsageBucket, error)
	Reset(ctx context.Context) error
}

type ToolStats struct {
	ToolName    string
	Calls       int64
	OutputBytes int64
}

type toolEvent struct {
	toolName    string
	outputBytes int
}

type toolBucketKey struct {
	toolName string
	day      time.Time
}

// ToolPersistentStore is the subset of store.ToolUsageStore needed by the tracker.
type ToolPersistentStore interface {
	Upsert(ctx context.Context, buckets []store.ToolUsageBucket) error
	QuerySince(ctx context.Context, cutoff time.Time) ([]store.ToolUsageBucket, error)
	Reset(ctx context.Context) error
}

type Tracker struct {
	mu    sync.Mutex
	stats map[string]*AgentStats

	persist  PersistentStore
	ch       chan usageEvent
	done     chan struct{}
	bucketTZ *time.Location // timezone for daily bucket boundaries

	toolStats   map[string]*ToolStats
	toolPersist ToolPersistentStore
	toolCh      chan toolEvent
	toolDone    chan struct{}
}

// NewTracker creates a tracker with in-memory stats only (no persistence).
// bucketTZ sets the timezone used for calendar-day bucket boundaries
// (e.g. America/Los_Angeles so "today" aligns with the operator's clock).
// If nil, defaults to UTC.
func NewTracker(bucketTZ *time.Location) *Tracker {
	if bucketTZ == nil {
		bucketTZ = time.UTC
	}
	return &Tracker{
		stats:     make(map[string]*AgentStats),
		toolStats: make(map[string]*ToolStats),
		bucketTZ:  bucketTZ,
	}
}

// SetPersistentStore attaches a database-backed store and starts the background
// flusher goroutine. Must be called before any Record calls if persistence is
// desired. Call Close to stop the flusher and drain remaining events.
func (t *Tracker) SetPersistentStore(ps PersistentStore) {
	t.persist = ps
	t.ch = make(chan usageEvent, 1000)
	t.done = make(chan struct{})
	go t.flushLoop()
}

func (t *Tracker) Record(agentID, provider, model string, inputTokens, outputTokens, actionPoints int) {
	t.mu.Lock()
	s, ok := t.stats[agentID]
	if !ok {
		s = &AgentStats{
			AgentID:  agentID,
			Provider: provider,
			Model:    model,
		}
		t.stats[agentID] = s
	}
	s.Provider = provider
	s.Model = model
	s.InputTokens += int64(inputTokens)
	s.OutputTokens += int64(outputTokens)
	s.ActionPoints += int64(actionPoints)
	s.Calls++
	t.mu.Unlock()

	if t.ch != nil {
		select {
		case t.ch <- usageEvent{agentID, provider, model, inputTokens, outputTokens, actionPoints, false}:
		default:
			slog.Warn("usage tracker channel full, dropping event", "agent_id", agentID)
		}
	}
}

// Stats returns a snapshot of all agent stats (in-memory, since reboot).
func (t *Tracker) Stats() []AgentStats {
	t.mu.Lock()
	defer t.mu.Unlock()

	out := make([]AgentStats, 0, len(t.stats))
	for _, s := range t.stats {
		out = append(out, *s)
	}
	return out
}

// RecordLLMFailure tracks a failed LLM Chat call (no successful completion, no token usage).
func (t *Tracker) RecordLLMFailure(agentID, provider, model string) {
	t.mu.Lock()
	s, ok := t.stats[agentID]
	if !ok {
		s = &AgentStats{
			AgentID:  agentID,
			Provider: provider,
			Model:    model,
		}
		t.stats[agentID] = s
	}
	s.Provider = provider
	s.Model = model
	s.LLMFailures++
	t.mu.Unlock()

	if t.ch != nil {
		select {
		case t.ch <- usageEvent{agentID, provider, model, 0, 0, 0, true}:
		default:
			slog.Warn("usage tracker channel full, dropping event", "agent_id", agentID, "kind", "llm_failure")
		}
	}
}

// ResetInMemory clears the in-memory stats (used alongside a DB truncate).
func (t *Tracker) ResetInMemory() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stats = make(map[string]*AgentStats)
	t.toolStats = make(map[string]*ToolStats)
}

// Close stops the background flushers and drains remaining events.
// Safe to call even if SetPersistentStore / SetToolPersistentStore was never called.
func (t *Tracker) Close() {
	if t.ch != nil {
		close(t.ch)
		<-t.done
	}
	if t.toolCh != nil {
		close(t.toolCh)
		<-t.toolDone
	}
}

func (t *Tracker) flushLoop() {
	defer close(t.done)

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	buf := make(map[bucketKey]*store.TokenUsageBucket)

	for {
		select {
		case ev, ok := <-t.ch:
			if !ok {
				t.flush(buf)
				return
			}
			t.accumulate(buf, ev)

		case <-ticker.C:
			t.flush(buf)
		}
	}
}

func (t *Tracker) accumulate(buf map[bucketKey]*store.TokenUsageBucket, ev usageEvent) {
	now := time.Now().In(t.bucketTZ)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	key := bucketKey{ev.agentID, ev.provider, ev.model, day}
	b, ok := buf[key]
	if !ok {
		b = &store.TokenUsageBucket{
			AgentID:  ev.agentID,
			Provider: ev.provider,
			Model:    ev.model,
			Day:      day,
		}
		buf[key] = b
	}
	if ev.llmFailure {
		b.LLMFailures++
		return
	}
	b.InputTokens += int64(ev.inputTokens)
	b.OutputTokens += int64(ev.outputTokens)
	b.ActionPoints += int64(ev.actionPoints)
	b.Calls++
}

func (t *Tracker) flush(buf map[bucketKey]*store.TokenUsageBucket) {
	if len(buf) == 0 {
		return
	}

	// Drain any remaining channel events before flushing.
	for {
		select {
		case ev, ok := <-t.ch:
			if !ok {
				goto doFlush
			}
			t.accumulate(buf, ev)
		default:
			goto doFlush
		}
	}

doFlush:
	buckets := make([]store.TokenUsageBucket, 0, len(buf))
	for _, b := range buf {
		buckets = append(buckets, *b)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := t.persist.Upsert(ctx, buckets); err != nil {
		slog.Error("failed to flush token usage to DB", "error", err, "buckets", len(buckets))
		return
	}

	for k := range buf {
		delete(buf, k)
	}
}

// ---------------------------------------------------------------------------
// Tool usage tracking
// ---------------------------------------------------------------------------

// SetToolPersistentStore attaches a database-backed store for tool usage and
// starts the background flusher goroutine.
func (t *Tracker) SetToolPersistentStore(ps ToolPersistentStore) {
	t.toolPersist = ps
	t.toolCh = make(chan toolEvent, 1000)
	t.toolDone = make(chan struct{})
	go t.toolFlushLoop()
}

// RecordTool tracks a single tool invocation.
func (t *Tracker) RecordTool(toolName string, outputBytes int) {
	t.mu.Lock()
	s, ok := t.toolStats[toolName]
	if !ok {
		s = &ToolStats{ToolName: toolName}
		t.toolStats[toolName] = s
	}
	s.Calls++
	s.OutputBytes += int64(outputBytes)
	t.mu.Unlock()

	if t.toolCh != nil {
		select {
		case t.toolCh <- toolEvent{toolName, outputBytes}:
		default:
			slog.Warn("tool usage tracker channel full, dropping event", "tool_name", toolName)
		}
	}
}

// GetToolStats returns a snapshot of all tool stats (in-memory, since reboot).
func (t *Tracker) GetToolStats() []ToolStats {
	t.mu.Lock()
	defer t.mu.Unlock()

	out := make([]ToolStats, 0, len(t.toolStats))
	for _, s := range t.toolStats {
		out = append(out, *s)
	}
	return out
}

func (t *Tracker) toolFlushLoop() {
	defer close(t.toolDone)

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	buf := make(map[toolBucketKey]*store.ToolUsageBucket)

	for {
		select {
		case ev, ok := <-t.toolCh:
			if !ok {
				t.toolFlush(buf)
				return
			}
			t.toolAccumulate(buf, ev)

		case <-ticker.C:
			t.toolFlush(buf)
		}
	}
}

func (t *Tracker) toolAccumulate(buf map[toolBucketKey]*store.ToolUsageBucket, ev toolEvent) {
	now := time.Now().In(t.bucketTZ)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	key := toolBucketKey{ev.toolName, day}
	b, ok := buf[key]
	if !ok {
		b = &store.ToolUsageBucket{
			ToolName: ev.toolName,
			Day:      day,
		}
		buf[key] = b
	}
	b.Calls++
	b.OutputBytes += int64(ev.outputBytes)
}

func (t *Tracker) toolFlush(buf map[toolBucketKey]*store.ToolUsageBucket) {
	if len(buf) == 0 {
		return
	}

	for {
		select {
		case ev, ok := <-t.toolCh:
			if !ok {
				goto doFlush
			}
			t.toolAccumulate(buf, ev)
		default:
			goto doFlush
		}
	}

doFlush:
	buckets := make([]store.ToolUsageBucket, 0, len(buf))
	for _, b := range buf {
		buckets = append(buckets, *b)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := t.toolPersist.Upsert(ctx, buckets); err != nil {
		slog.Error("failed to flush tool usage to DB", "error", err, "buckets", len(buckets))
		return
	}

	for k := range buf {
		delete(buf, k)
	}
}
