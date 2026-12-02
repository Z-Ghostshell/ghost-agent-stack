package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/llm"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/memory"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

type blockingRunProvider struct {
	mu      sync.Mutex
	calls   int
	started chan struct{}
}

func (p *blockingRunProvider) Name() string { return "fake" }
func (p *blockingRunProvider) Chat(ctx context.Context, _ *types.ChatRequest) (*types.ChatResponse, error) {
	p.mu.Lock()
	p.calls++
	call := p.calls
	p.mu.Unlock()
	if call == 1 {
		close(p.started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return &types.ChatResponse{Content: "second run completed"}, nil
}
func (*blockingRunProvider) StreamChat(context.Context, *types.ChatRequest) (<-chan types.ChatChunk, error) {
	return nil, errors.New("unused")
}

type releaseRunProvider struct {
	started chan struct{}
	release chan struct{}
}

func (p *releaseRunProvider) Name() string { return "fake" }
func (p *releaseRunProvider) Chat(context.Context, *types.ChatRequest) (*types.ChatResponse, error) {
	close(p.started)
	<-p.release
	return &types.ChatResponse{Content: "completed"}, nil
}
func (*releaseRunProvider) StreamChat(context.Context, *types.ChatRequest) (<-chan types.ChatChunk, error) {
	return nil, errors.New("unused")
}

type recordingRunMemory struct {
	mu    sync.Mutex
	saved []string
}

func (*recordingRunMemory) Retrieve() (string, error) { return "", nil }
func (m *recordingRunMemory) Save(s string, _ memory.Source) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saved = append(m.saved, s)
	return nil
}
func (*recordingRunMemory) TotalBytes() (int64, error)    { return 0, nil }
func (*recordingRunMemory) Consolidate(string, int) error { return nil }

func newRunTestAgent(t *testing.T, provider llm.Provider, mem memory.Provider) *Agent {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.md"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	loader, err := config.NewLoader(dir)
	if err != nil {
		t.Fatal(err)
	}
	return New(types.AgentConfig{ID: "a", LLMProvider: "fake", MaxIterations: 1}, Deps{
		ConfigLoader: loader, LLMProvider: provider, WhisperProvider: provider,
		ToolRegistry: tools.NewRegistry(), Memory: mem,
	})
}

func TestCancelRunIsScopedIdempotentAndAgentSurvives(t *testing.T) {
	provider := &blockingRunProvider{started: make(chan struct{})}
	mem := &recordingRunMemory{}
	a := newRunTestAgent(t, provider, mem)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = a.Run(ctx) }()
	sub := a.Subscribe()
	defer a.Unsubscribe(sub)
	a.Send(&Envelope{AgentID: "user", RunID: "run-1", DialogID: "dialog-1", Message: types.Message{Role: "user", Content: "first"}})
	select {
	case <-provider.started:
	case <-time.After(2 * time.Second):
		t.Fatal("LLM did not start")
	}
	if a.CancelRun("wrong", "dialog-1") {
		t.Fatal("wrong run cancelled")
	}
	if a.CancelRun("run-1", "wrong") {
		t.Fatal("wrong dialog cancelled")
	}
	if !a.CancelRun("run-1", "dialog-1") {
		t.Fatal("active run was not cancelled")
	}
	if a.CancelRun("run-1", "dialog-1") {
		t.Fatal("duplicate cancellation reported active")
	}

	cancelled := 0
	deadline := time.After(2 * time.Second)
	for cancelled == 0 {
		select {
		case env := <-sub:
			if env.RunID == "run-1" && env.Done {
				if env.Type != "cancelled" {
					t.Fatalf("terminal type = %q", env.Type)
				}
				cancelled++
			}
		case <-deadline:
			t.Fatal("missing cancelled terminal")
		}
	}
	select {
	case env := <-sub:
		if env.RunID == "run-1" && env.Done {
			t.Fatalf("duplicate terminal: %#v", env)
		}
	case <-time.After(50 * time.Millisecond):
	}

	a.Send(&Envelope{AgentID: "user", RunID: "run-2", DialogID: "dialog-1", Message: types.Message{Role: "user", Content: "second"}})
	deadline = time.After(2 * time.Second)
	for {
		select {
		case env := <-sub:
			if env.RunID == "run-2" && env.Done {
				if env.Type == "cancelled" || env.Message.Content != "second run completed" {
					t.Fatalf("second terminal: %#v", env)
				}
				mem.mu.Lock()
				saves := len(mem.saved)
				mem.mu.Unlock()
				if saves != 1 {
					t.Fatalf("memory saves = %d, want only surviving run", saves)
				}
				return
			}
		case <-deadline:
			t.Fatal("agent did not survive cancellation")
		}
	}
}

func TestCancelRunDropsQueuedActivation(t *testing.T) {
	provider := &blockingRunProvider{started: make(chan struct{})}
	mem := &recordingRunMemory{}
	a := newRunTestAgent(t, provider, mem)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = a.Run(ctx) }()
	sub := a.Subscribe()
	defer a.Unsubscribe(sub)

	a.Send(&Envelope{AgentID: "user", RunID: "run-1", DialogID: "dialog-1", Message: types.Message{Role: "user", Content: "first"}})
	select {
	case <-provider.started:
	case <-time.After(2 * time.Second):
		t.Fatal("first LLM call did not start")
	}
	a.Send(&Envelope{AgentID: "user", RunID: "run-2", DialogID: "dialog-1", Message: types.Message{Role: "user", Content: "queued"}})
	if !a.CancelRun("run-2", "dialog-1") {
		t.Fatal("queued run was not cancelled")
	}
	if a.CancelRun("run-2", "dialog-1") {
		t.Fatal("duplicate queued cancellation reported active")
	}
	if !a.CancelRun("run-1", "dialog-1") {
		t.Fatal("active run was not cancelled")
	}

	cancelled := map[string]int{}
	deadline := time.After(2 * time.Second)
	for len(cancelled) < 2 {
		select {
		case env := <-sub:
			if env.Done && env.Type == "cancelled" {
				cancelled[env.RunID]++
			}
		case <-deadline:
			t.Fatalf("cancelled terminals = %#v", cancelled)
		}
	}
	provider.mu.Lock()
	calls := provider.calls
	provider.mu.Unlock()
	if calls != 1 {
		t.Fatalf("LLM calls = %d, want queued run skipped", calls)
	}
}

func TestSendRejectsDuplicateQueuedRunID(t *testing.T) {
	a := newRunTestAgent(t, &blockingRunProvider{started: make(chan struct{})}, &recordingRunMemory{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = a.Run(ctx) }()
	for a.GetStatus() == types.AgentStatusStopped {
		time.Sleep(time.Millisecond)
	}

	first := &Envelope{RunID: "run-1", DialogID: "dialog-1"}
	if !a.Send(first) {
		t.Fatal("first run was rejected")
	}
	if a.Send(&Envelope{RunID: "run-1", DialogID: "dialog-2"}) {
		t.Fatal("duplicate run ID was accepted")
	}
	if !a.CancelRun("run-1", "dialog-1") {
		t.Fatal("original queued run was not cancellable")
	}
	if a.CancelRun("run-1", "dialog-2") {
		t.Fatal("duplicate dialog acquired cancellation ownership")
	}
}

func TestSendRejectsStoppedAgent(t *testing.T) {
	a := newRunTestAgent(t, &blockingRunProvider{started: make(chan struct{})}, &recordingRunMemory{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = a.Run(ctx) }()
	for a.GetStatus() == types.AgentStatusStopped {
		time.Sleep(time.Millisecond)
	}
	cancel()
	for a.GetStatus() != types.AgentStatusStopped {
		time.Sleep(time.Millisecond)
	}

	if a.Send(&Envelope{RunID: "run-1", DialogID: "dialog-1"}) {
		t.Fatal("stopped agent accepted a run")
	}
	if a.CancelRun("run-1", "dialog-1") {
		t.Fatal("rejected run remained reserved")
	}
}

func TestBlockedSendReturnsWhenAgentStops(t *testing.T) {
	a := newRunTestAgent(t, &blockingRunProvider{started: make(chan struct{})}, &recordingRunMemory{})
	ctx, cancel := context.WithCancel(context.Background())

	a.mu.Lock()
	a.runCtx = ctx
	a.cancel = cancel
	a.Status = types.AgentStatusRunning
	a.mu.Unlock()
	for i := 0; i < cap(a.inbox); i++ {
		a.inbox <- &Envelope{}
	}

	result := make(chan bool, 1)
	go func() {
		result <- a.Send(&Envelope{RunID: "run-blocked", DialogID: "dialog-1"})
	}()
	cancel()

	select {
	case accepted := <-result:
		if accepted {
			t.Fatal("blocked send reported success after shutdown")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked send did not return after shutdown")
	}
	if a.CancelRun("run-blocked", "dialog-1") {
		t.Fatal("failed send left a queued run reservation")
	}
}

func TestStopFinalizesActiveAndQueuedRuns(t *testing.T) {
	provider := &blockingRunProvider{started: make(chan struct{})}
	a := newRunTestAgent(t, provider, &recordingRunMemory{})
	go func() { _ = a.Run(context.Background()) }()
	observer := a.Observe()

	if !a.Send(&Envelope{AgentID: "user", RunID: "run-1", DialogID: "dialog-1", Message: types.Message{Role: "user", Content: "first"}}) {
		t.Fatal("active run was rejected")
	}
	select {
	case <-provider.started:
	case <-time.After(2 * time.Second):
		t.Fatal("first LLM call did not start")
	}
	for _, runID := range []string{"run-2", "run-3"} {
		if !a.Send(&Envelope{AgentID: "user", RunID: runID, DialogID: "dialog-1", Message: types.Message{Role: "user", Content: "queued"}}) {
			t.Fatalf("queued run %q was rejected", runID)
		}
	}

	a.Stop()

	terminals := make(map[string]int)
	for env := range observer {
		if env.Done && env.Type == "cancelled" {
			terminals[env.RunID]++
		}
	}
	for _, runID := range []string{"run-1", "run-2", "run-3"} {
		if got := terminals[runID]; got != 1 {
			t.Fatalf("terminal count for %q = %d, want 1; all = %#v", runID, got, terminals)
		}
	}
	provider.mu.Lock()
	calls := provider.calls
	provider.mu.Unlock()
	if calls != 1 {
		t.Fatalf("LLM calls = %d, want only active run invoked", calls)
	}
	if a.GetStatus() != types.AgentStatusStopped {
		t.Fatalf("agent status = %q, want stopped", a.GetStatus())
	}
}

func TestCancelRunLosesAfterNormalCompletionIsCommitted(t *testing.T) {
	provider := &releaseRunProvider{started: make(chan struct{}), release: make(chan struct{})}
	mem := &recordingRunMemory{}
	a := newRunTestAgent(t, provider, mem)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = a.Run(ctx) }()
	sub := a.Subscribe()
	defer a.Unsubscribe(sub)

	a.Send(&Envelope{AgentID: "user", RunID: "run-1", DialogID: "dialog-1", Message: types.Message{Role: "user", Content: "first"}})
	select {
	case <-provider.started:
	case <-time.After(2 * time.Second):
		t.Fatal("LLM did not start")
	}
	close(provider.release)

	select {
	case env := <-sub:
		if env.RunID != "run-1" || !env.Done || env.Type == "cancelled" {
			t.Fatalf("terminal envelope = %#v", env)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing normal terminal")
	}
	if a.CancelRun("run-1", "dialog-1") {
		t.Fatal("completed run was still cancellable")
	}
	select {
	case env := <-sub:
		if env.RunID == "run-1" && env.Done {
			t.Fatalf("duplicate terminal after completion: %#v", env)
		}
	case <-time.After(50 * time.Millisecond):
	}
}
