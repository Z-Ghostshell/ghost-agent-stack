package usage_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/usage"
)

func TestTrackerEmpty(t *testing.T) {
	t.Parallel()
	tr := usage.NewTracker(nil)
	stats := tr.Stats()
	if len(stats) != 0 {
		t.Fatalf("expected empty stats, got %d entries", len(stats))
	}
}

func TestTrackerRecordAndStats(t *testing.T) {
	t.Parallel()
	tr := usage.NewTracker(nil)

	tr.Record("agent-1", "anthropic", "claude-4", 100, 50, 3)
	tr.Record("agent-1", "anthropic", "claude-4", 200, 100, 5)
	tr.Record("agent-2", "openai", "gpt-5", 300, 150, 2)

	stats := tr.Stats()
	if len(stats) != 2 {
		t.Fatalf("expected 2 agents, got %d", len(stats))
	}

	byID := make(map[string]usage.AgentStats)
	for _, s := range stats {
		byID[s.AgentID] = s
	}

	a1 := byID["agent-1"]
	if a1.InputTokens != 300 || a1.OutputTokens != 150 || a1.ActionPoints != 8 || a1.Calls != 2 {
		t.Errorf("agent-1: got input=%d output=%d ap=%d calls=%d, want 300/150/8/2",
			a1.InputTokens, a1.OutputTokens, a1.ActionPoints, a1.Calls)
	}
	if a1.Provider != "anthropic" || a1.Model != "claude-4" {
		t.Errorf("agent-1: provider=%q model=%q", a1.Provider, a1.Model)
	}

	a2 := byID["agent-2"]
	if a2.InputTokens != 300 || a2.OutputTokens != 150 || a2.ActionPoints != 2 || a2.Calls != 1 {
		t.Errorf("agent-2: got input=%d output=%d ap=%d calls=%d, want 300/150/2/1",
			a2.InputTokens, a2.OutputTokens, a2.ActionPoints, a2.Calls)
	}
}

func TestTrackerProviderModelUpdate(t *testing.T) {
	t.Parallel()
	tr := usage.NewTracker(nil)

	tr.Record("agent-1", "openai", "gpt-4", 10, 5, 1)
	tr.Record("agent-1", "anthropic", "claude-4", 10, 5, 1)

	stats := tr.Stats()
	if len(stats) != 1 {
		t.Fatalf("expected 1 agent, got %d", len(stats))
	}
	if stats[0].Provider != "anthropic" || stats[0].Model != "claude-4" {
		t.Errorf("expected provider/model to reflect last call, got %q/%q",
			stats[0].Provider, stats[0].Model)
	}
}

func TestTrackerConcurrent(t *testing.T) {
	t.Parallel()
	tr := usage.NewTracker(nil)

	const goroutines = 50
	const callsPerGoroutine = 100

	var wg sync.WaitGroup
	wg.Add(goroutines)
	for i := range goroutines {
		go func(id int) {
			defer wg.Done()
			agentID := "agent-1"
			if id%2 == 0 {
				agentID = "agent-2"
			}
			for range callsPerGoroutine {
				tr.Record(agentID, "p", "m", 1, 1, 1)
			}
		}(i)
	}
	wg.Wait()

	stats := tr.Stats()
	if len(stats) != 2 {
		t.Fatalf("expected 2 agents, got %d", len(stats))
	}

	var totalCalls int64
	for _, s := range stats {
		totalCalls += s.Calls
	}
	want := int64(goroutines * callsPerGoroutine)
	if totalCalls != want {
		t.Errorf("total calls = %d, want %d", totalCalls, want)
	}
}

func TestTrackerResetInMemory(t *testing.T) {
	t.Parallel()
	tr := usage.NewTracker(nil)

	tr.Record("agent-1", "anthropic", "claude-4", 100, 50, 1)
	tr.Record("agent-2", "openai", "gpt-5", 300, 150, 2)

	if len(tr.Stats()) != 2 {
		t.Fatalf("expected 2 agents before reset")
	}

	tr.ResetInMemory()

	stats := tr.Stats()
	if len(stats) != 0 {
		t.Fatalf("expected 0 agents after reset, got %d", len(stats))
	}
}

func TestTrackerCloseWithoutPersistentStore(t *testing.T) {
	t.Parallel()
	tr := usage.NewTracker(nil)
	tr.Record("agent-1", "p", "m", 10, 5, 1)
	tr.Close() // should not panic
}

// mockStore records upserted buckets for verification.
type mockStore struct {
	mu      sync.Mutex
	buckets []store.TokenUsageBucket
}

func (m *mockStore) Upsert(_ context.Context, buckets []store.TokenUsageBucket) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.buckets = append(m.buckets, buckets...)
	return nil
}

func (m *mockStore) QuerySince(_ context.Context, _ time.Time) ([]store.TokenUsageBucket, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]store.TokenUsageBucket, len(m.buckets))
	copy(out, m.buckets)
	return out, nil
}

func (m *mockStore) Reset(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.buckets = nil
	return nil
}

func (m *mockStore) getBuckets() []store.TokenUsageBucket {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]store.TokenUsageBucket, len(m.buckets))
	copy(out, m.buckets)
	return out
}

func TestTrackerFlushesToPersistentStore(t *testing.T) {
	t.Parallel()
	ms := &mockStore{}
	tr := usage.NewTracker(nil)
	tr.SetPersistentStore(ms)

	tr.Record("agent-1", "anthropic", "claude-4", 100, 50, 3)
	tr.Record("agent-1", "anthropic", "claude-4", 200, 100, 5)
	tr.Record("agent-2", "openai", "gpt-5", 300, 150, 2)

	// Close triggers a final flush.
	tr.Close()

	buckets := ms.getBuckets()
	if len(buckets) == 0 {
		t.Fatal("expected buckets to be flushed, got 0")
	}

	byAgent := make(map[string]store.TokenUsageBucket)
	for _, b := range buckets {
		key := b.AgentID + "/" + b.Provider + "/" + b.Model
		existing := byAgent[key]
		existing.InputTokens += b.InputTokens
		existing.OutputTokens += b.OutputTokens
		existing.ActionPoints += b.ActionPoints
		existing.Calls += b.Calls
		existing.LLMFailures += b.LLMFailures
		byAgent[key] = existing
	}

	a1 := byAgent["agent-1/anthropic/claude-4"]
	if a1.InputTokens != 300 || a1.OutputTokens != 150 || a1.ActionPoints != 8 || a1.Calls != 2 {
		t.Errorf("agent-1: got input=%d output=%d ap=%d calls=%d, want 300/150/8/2",
			a1.InputTokens, a1.OutputTokens, a1.ActionPoints, a1.Calls)
	}

	a2 := byAgent["agent-2/openai/gpt-5"]
	if a2.InputTokens != 300 || a2.OutputTokens != 150 || a2.ActionPoints != 2 || a2.Calls != 1 {
		t.Errorf("agent-2: got input=%d output=%d ap=%d calls=%d, want 300/150/2/1",
			a2.InputTokens, a2.OutputTokens, a2.ActionPoints, a2.Calls)
	}
}

func TestTrackerRecordLLMFailureInMemory(t *testing.T) {
	t.Parallel()
	tr := usage.NewTracker(nil)
	tr.RecordLLMFailure("agent-1", "anthropic", "claude-4")
	tr.RecordLLMFailure("agent-1", "anthropic", "claude-4")
	tr.Record("agent-1", "anthropic", "claude-4", 10, 5, 0)

	stats := tr.Stats()
	if len(stats) != 1 {
		t.Fatalf("expected 1 agent, got %d", len(stats))
	}
	if stats[0].LLMFailures != 2 {
		t.Errorf("llm_failures = %d, want 2", stats[0].LLMFailures)
	}
	if stats[0].Calls != 1 {
		t.Errorf("calls = %d, want 1 (failures are not successful calls)", stats[0].Calls)
	}
}

func TestTrackerRecordLLMFailureFlushesToPersistentStore(t *testing.T) {
	t.Parallel()
	ms := &mockStore{}
	tr := usage.NewTracker(nil)
	tr.SetPersistentStore(ms)
	tr.RecordLLMFailure("agent-1", "anthropic", "claude-4")
	tr.RecordLLMFailure("agent-1", "anthropic", "claude-4")
	tr.Close()

	buckets := ms.getBuckets()
	var totalFailures int64
	for _, b := range buckets {
		if b.AgentID == "agent-1" {
			totalFailures += b.LLMFailures
		}
	}
	if totalFailures != 2 {
		t.Errorf("persisted llm_failures = %d, want 2", totalFailures)
	}
	for _, b := range buckets {
		if b.AgentID == "agent-1" && (b.Calls != 0 || b.InputTokens != 0) {
			t.Errorf("llm-failure-only bucket should not have calls/tokens: %+v", b)
		}
	}
}

func TestTrackerConcurrentWithPersistence(t *testing.T) {
	t.Parallel()
	ms := &mockStore{}
	tr := usage.NewTracker(nil)
	tr.SetPersistentStore(ms)

	const goroutines = 20
	const callsPerGoroutine = 50

	var wg sync.WaitGroup
	wg.Add(goroutines)
	for i := range goroutines {
		go func(id int) {
			defer wg.Done()
			for range callsPerGoroutine {
				tr.Record("agent-1", "p", "m", 1, 1, 1)
			}
		}(i)
	}
	wg.Wait()
	tr.Close()

	// In-memory stats should reflect all calls.
	stats := tr.Stats()
	if len(stats) != 1 {
		t.Fatalf("expected 1 agent, got %d", len(stats))
	}
	wantCalls := int64(goroutines * callsPerGoroutine)
	if stats[0].Calls != wantCalls {
		t.Errorf("in-memory calls = %d, want %d", stats[0].Calls, wantCalls)
	}

	// Persisted buckets should aggregate to the same totals.
	buckets := ms.getBuckets()
	var totalCalls int64
	for _, b := range buckets {
		totalCalls += b.Calls
	}
	if totalCalls != wantCalls {
		t.Errorf("persisted calls = %d, want %d", totalCalls, wantCalls)
	}
}

// ---------------------------------------------------------------------------
// Tool usage tracking tests
// ---------------------------------------------------------------------------

func TestToolTrackerRecordAndStats(t *testing.T) {
	t.Parallel()
	tr := usage.NewTracker(nil)

	tr.RecordTool("syscall.cli", 500)
	tr.RecordTool("syscall.cli", 300)
	tr.RecordTool("syscall.browser", 1200)

	stats := tr.GetToolStats()
	if len(stats) != 2 {
		t.Fatalf("expected 2 tools, got %d", len(stats))
	}

	byName := make(map[string]usage.ToolStats)
	for _, s := range stats {
		byName[s.ToolName] = s
	}

	cli := byName["syscall.cli"]
	if cli.Calls != 2 || cli.OutputBytes != 800 {
		t.Errorf("syscall.cli: got calls=%d output_bytes=%d, want 2/800",
			cli.Calls, cli.OutputBytes)
	}

	browser := byName["syscall.browser"]
	if browser.Calls != 1 || browser.OutputBytes != 1200 {
		t.Errorf("syscall.browser: got calls=%d output_bytes=%d, want 1/1200",
			browser.Calls, browser.OutputBytes)
	}
}

// toolMockStore records upserted tool buckets for verification.
type toolMockStore struct {
	mu      sync.Mutex
	buckets []store.ToolUsageBucket
}

func (m *toolMockStore) Upsert(_ context.Context, buckets []store.ToolUsageBucket) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.buckets = append(m.buckets, buckets...)
	return nil
}

func (m *toolMockStore) QuerySince(_ context.Context, _ time.Time) ([]store.ToolUsageBucket, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]store.ToolUsageBucket, len(m.buckets))
	copy(out, m.buckets)
	return out, nil
}

func (m *toolMockStore) Reset(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.buckets = nil
	return nil
}

func (m *toolMockStore) getBuckets() []store.ToolUsageBucket {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]store.ToolUsageBucket, len(m.buckets))
	copy(out, m.buckets)
	return out
}

func TestToolTrackerFlushesToPersistentStore(t *testing.T) {
	t.Parallel()
	tms := &toolMockStore{}
	tr := usage.NewTracker(nil)
	tr.SetToolPersistentStore(tms)

	tr.RecordTool("syscall.cli", 500)
	tr.RecordTool("syscall.cli", 300)
	tr.RecordTool("syscall.browser", 1200)

	tr.Close()

	buckets := tms.getBuckets()
	if len(buckets) == 0 {
		t.Fatal("expected tool buckets to be flushed, got 0")
	}

	byTool := make(map[string]store.ToolUsageBucket)
	for _, b := range buckets {
		existing := byTool[b.ToolName]
		existing.Calls += b.Calls
		existing.OutputBytes += b.OutputBytes
		byTool[b.ToolName] = existing
	}

	cli := byTool["syscall.cli"]
	if cli.Calls != 2 || cli.OutputBytes != 800 {
		t.Errorf("syscall.cli: got calls=%d output_bytes=%d, want 2/800",
			cli.Calls, cli.OutputBytes)
	}

	browser := byTool["syscall.browser"]
	if browser.Calls != 1 || browser.OutputBytes != 1200 {
		t.Errorf("syscall.browser: got calls=%d output_bytes=%d, want 1/1200",
			browser.Calls, browser.OutputBytes)
	}
}

func TestToolTrackerResetClearsBoth(t *testing.T) {
	t.Parallel()
	tr := usage.NewTracker(nil)

	tr.Record("agent-1", "anthropic", "claude-4", 100, 50, 1)
	tr.RecordTool("syscall.cli", 500)

	if len(tr.Stats()) != 1 {
		t.Fatal("expected 1 agent stat before reset")
	}
	if len(tr.GetToolStats()) != 1 {
		t.Fatal("expected 1 tool stat before reset")
	}

	tr.ResetInMemory()

	if len(tr.Stats()) != 0 {
		t.Fatalf("expected 0 agent stats after reset, got %d", len(tr.Stats()))
	}
	if len(tr.GetToolStats()) != 0 {
		t.Fatalf("expected 0 tool stats after reset, got %d", len(tr.GetToolStats()))
	}
}
