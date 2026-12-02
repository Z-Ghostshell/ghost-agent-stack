package control_test

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/control"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

type memAgentStore struct {
	mu   sync.Mutex
	byID map[string]*store.Agent
}

func newMemAgentStore() *memAgentStore {
	return &memAgentStore{byID: map[string]*store.Agent{}}
}

func (m *memAgentStore) Create(_ context.Context, agent *store.Agent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *agent
	m.byID[agent.ID] = &cp
	return nil
}

func (m *memAgentStore) Get(_ context.Context, id string) (*store.Agent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := m.byID[id]
	if rec == nil {
		return nil, nil
	}
	cp := *rec
	return &cp, nil
}

func (m *memAgentStore) Update(_ context.Context, agent *store.Agent) error {
	return m.Create(context.Background(), agent)
}

func (m *memAgentStore) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.byID, id)
	return nil
}

func (m *memAgentStore) List(_ context.Context, filter store.AgentFilter) ([]*store.Agent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*store.Agent, 0, len(m.byID))
	for _, rec := range m.byID {
		if filter.Status != "" && rec.Status != filter.Status {
			continue
		}
		cp := *rec
		out = append(out, &cp)
	}
	return out, nil
}

func (m *memAgentStore) UpdateStatus(_ context.Context, id string, status string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := m.byID[id]
	if rec == nil {
		return os.ErrNotExist
	}
	rec.Status = status
	rec.UpdatedAt = time.Now()
	return nil
}

func (m *memAgentStore) Touch(_ context.Context, id string) error { return nil }

func (m *memAgentStore) CleanData(_ context.Context, id string) error { return nil }

func newPlaneWithAgentStore(t *testing.T, root string, agents store.AgentStore) *control.Plane {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cp, err := control.New(ctx, control.Config{
		DataDir:    filepath.Join(root, "data"),
		AgentsDir:  filepath.Join(root, "architect", "agents"),
		WorldsDir:  filepath.Join(root, "architect", "worlds"),
		AgentStore: agents,
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cp.Shutdown(ctx)
		cancel()
	})
	return cp
}

func TestRestoreAgent_SkipsStopped(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "retired", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})
	st := newMemAgentStore()
	if err := st.Create(context.Background(), &store.Agent{
		ID:     "retired",
		Name:   "retired",
		Kind:   string(types.AgentKindDynamic),
		Status: string(types.AgentStatusStopped),
	}); err != nil {
		t.Fatal(err)
	}
	cp := newPlaneWithAgentStore(t, root, st)

	if cp.RestoreAgent(context.Background(), "retired") {
		t.Fatal("RestoreAgent should not start a stopped agent")
	}
	if _, ok := cp.GetAgent("retired"); ok {
		t.Fatal("stopped agent must stay out of memory")
	}
}

func TestStopAgent_MarksUnloadedStoreRecordStopped(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "architect", "agents"), 0o755)
	st := newMemAgentStore()
	if err := st.Create(context.Background(), &store.Agent{
		ID:     "unloaded",
		Name:   "unloaded",
		Kind:   string(types.AgentKindDynamic),
		Status: string(types.AgentStatusRunning),
	}); err != nil {
		t.Fatal(err)
	}
	cp := newPlaneWithAgentStore(t, root, st)

	if err := cp.StopAgent("unloaded"); err != nil {
		t.Fatalf("StopAgent: %v", err)
	}
	rec, err := st.Get(context.Background(), "unloaded")
	if err != nil {
		t.Fatal(err)
	}
	if rec == nil || rec.Status != string(types.AgentStatusStopped) {
		t.Fatalf("store status = %+v, want stopped", rec)
	}
}

func TestStopAgent_AlreadyStoppedInStoreIsOK(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "architect", "agents"), 0o755)
	st := newMemAgentStore()
	if err := st.Create(context.Background(), &store.Agent{
		ID:     "already",
		Name:   "already",
		Kind:   string(types.AgentKindDynamic),
		Status: string(types.AgentStatusStopped),
	}); err != nil {
		t.Fatal(err)
	}
	cp := newPlaneWithAgentStore(t, root, st)

	if err := cp.StopAgent("already"); err != nil {
		t.Fatalf("StopAgent: %v", err)
	}
}
