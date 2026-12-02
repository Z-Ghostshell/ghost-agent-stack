package control_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/agent"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/control"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// setupArchitectLayout creates an architect/agents/{agentID}/ directory tree
// with the given MD files and returns the root temp dir.
func setupArchitectLayout(t *testing.T, agentID string, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	agentDir := filepath.Join(root, "architect", "agents", agentID)
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(agentDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func newPlane(t *testing.T, root string) (*control.Plane, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cp, err := control.New(ctx, control.Config{
		DataDir:   filepath.Join(root, "data"),
		AgentsDir: filepath.Join(root, "architect", "agents"),
		WorldsDir: filepath.Join(root, "architect", "worlds"),
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cp.Shutdown(ctx)
		cancel()
	})
	return cp, cancel
}

func TestCreateAgent_ResolvesArchitectAgentsPath(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "player", map[string]string{
		"soul.md":  "I am the player",
		"agent.md": "## Provider\n\nprovider: gemini\nmodel: gemini-3.1-pro-preview\n",
		"tools.md": "# Tools\n\n## Tools\n\n- cli\n- browser\n",
	})

	cp, _ := newPlane(t, root)

	a, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID:   "player",
		Name: "player",
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	want := filepath.Join(root, "architect", "agents", "player")
	if a.Config.ConfigDir != want {
		t.Errorf("ConfigDir = %q, want %q", a.Config.ConfigDir, want)
	}
	if a.Config.LLMProvider != "gemini" {
		t.Errorf("LLMProvider = %q, want gemini", a.Config.LLMProvider)
	}
}

func TestCreateAgent_FallsBackToDefaultDir(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "architect", "agents"), 0o755)

	cp, _ := newPlane(t, root)

	a, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID:   "nonexistent",
		Name: "nonexistent",
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	want := filepath.Join(root, "architect", "agents", "default")
	if a.Config.ConfigDir != want {
		t.Errorf("ConfigDir = %q, want fallback %q", a.Config.ConfigDir, want)
	}
}

func TestCreateAgent_ExplicitConfigDirSkipsResolution(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "custom", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})

	cp, _ := newPlane(t, root)

	customDir := filepath.Join(root, "architect", "agents", "custom")
	a, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID:        "my-agent",
		Name:      "my-agent",
		ConfigDir: customDir,
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	if a.Config.ConfigDir != customDir {
		t.Errorf("ConfigDir = %q, want explicit %q", a.Config.ConfigDir, customDir)
	}
}

func TestBootWorld_AllAgentsFromArchetypes(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	// Create archetypes in architect/agents/
	for _, name := range []string{"sarah-secretary", "sysadmin"} {
		dir := filepath.Join(root, "architect", "agents", name)
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, "agent.md"), []byte("## Provider\n\nprovider: gemini\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "soul.md"), []byte("I am "+name), 0o644)
	}

	// Create a world dir (just metadata, no agents/)
	worldDir := filepath.Join(root, "architect", "worlds", "world0")
	_ = os.MkdirAll(worldDir, 0o755)
	_ = os.WriteFile(filepath.Join(worldDir, "world.md"), []byte("# World 0"), 0o644)

	ctx, cancel := context.WithCancel(context.Background())
	cp, err := control.New(ctx, control.Config{
		DataDir:   filepath.Join(root, "data"),
		AgentsDir: filepath.Join(root, "architect", "agents"),
		WorldsDir: filepath.Join(root, "architect", "worlds"),
		World:     "world0",
		Agents: []config.WorldCfgAgent{
			{ID: "player", Archetype: "sarah-secretary"},
			{ID: "sysadmin", Archetype: "sysadmin"},
		},
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cp.Shutdown(ctx)
		cancel()
	})

	if err := cp.BootWorld(); err != nil {
		t.Fatalf("BootWorld: %v", err)
	}

	agents := cp.ListAgents()
	if len(agents) != 2 {
		t.Fatalf("ListAgents = %d, want 2", len(agents))
	}

	ids := map[string]bool{}
	for _, a := range agents {
		ids[a.ID] = true
	}
	if !ids["player"] {
		t.Error("expected player agent to be running")
	}
	if !ids["sysadmin"] {
		t.Error("expected sysadmin agent to be running")
	}

	playerAgent, ok := cp.GetAgent("player")
	if !ok {
		t.Fatal("player agent not found")
	}
	wantDir := filepath.Join(root, "architect", "agents", "sarah-secretary")
	if playerAgent.Config.ConfigDir != wantDir {
		t.Errorf("player ConfigDir = %q, want %q", playerAgent.Config.ConfigDir, wantDir)
	}
	if playerAgent.Config.Archetype != "sarah-secretary" {
		t.Errorf("player Archetype = %q, want sarah-secretary", playerAgent.Config.Archetype)
	}
}

func TestBootWorld_NoAgentsConfigured(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	worldDir := filepath.Join(root, "architect", "worlds", "world0")
	_ = os.MkdirAll(worldDir, 0o755)
	_ = os.WriteFile(filepath.Join(worldDir, "world.md"), []byte("# World 0"), 0o644)

	ctx, cancel := context.WithCancel(context.Background())
	cp, err := control.New(ctx, control.Config{
		DataDir:   filepath.Join(root, "data"),
		AgentsDir: filepath.Join(root, "architect", "agents"),
		WorldsDir: filepath.Join(root, "architect", "worlds"),
		World:     "world0",
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cp.Shutdown(ctx)
		cancel()
	})

	if err := cp.BootWorld(); err != nil {
		t.Fatalf("BootWorld: %v", err)
	}

	agents := cp.ListAgents()
	if len(agents) != 0 {
		t.Fatalf("ListAgents = %d, want 0 (no agents configured)", len(agents))
	}
}

func TestBootWorld_SameArchetypeMultipleInstances(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	// Create a single archetype
	dir := filepath.Join(root, "architect", "agents", "sentinel")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "agent.md"), []byte("## Provider\n\nprovider: gemini\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "soul.md"), []byte("I am a sentinel"), 0o644)

	worldDir := filepath.Join(root, "architect", "worlds", "world0")
	_ = os.MkdirAll(worldDir, 0o755)
	_ = os.WriteFile(filepath.Join(worldDir, "world.md"), []byte("# World 0"), 0o644)

	ctx, cancel := context.WithCancel(context.Background())
	cp, err := control.New(ctx, control.Config{
		DataDir:   filepath.Join(root, "data"),
		AgentsDir: filepath.Join(root, "architect", "agents"),
		WorldsDir: filepath.Join(root, "architect", "worlds"),
		World:     "world0",
		Agents: []config.WorldCfgAgent{
			{ID: "guard-east", Archetype: "sentinel", Name: "East Gate Guard"},
			{ID: "guard-west", Archetype: "sentinel", Name: "West Gate Guard"},
		},
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cp.Shutdown(ctx)
		cancel()
	})

	if err := cp.BootWorld(); err != nil {
		t.Fatalf("BootWorld: %v", err)
	}

	agents := cp.ListAgents()
	if len(agents) != 2 {
		t.Fatalf("ListAgents = %d, want 2", len(agents))
	}

	east, ok := cp.GetAgent("guard-east")
	if !ok {
		t.Fatal("guard-east not found")
	}
	west, ok := cp.GetAgent("guard-west")
	if !ok {
		t.Fatal("guard-west not found")
	}

	wantDir := filepath.Join(root, "architect", "agents", "sentinel")
	if east.Config.ConfigDir != wantDir {
		t.Errorf("east ConfigDir = %q, want %q", east.Config.ConfigDir, wantDir)
	}
	if west.Config.ConfigDir != wantDir {
		t.Errorf("west ConfigDir = %q, want %q", west.Config.ConfigDir, wantDir)
	}
	if east.Config.Name != "East Gate Guard" {
		t.Errorf("east Name = %q, want 'East Gate Guard'", east.Config.Name)
	}
	if west.Config.Name != "West Gate Guard" {
		t.Errorf("west Name = %q, want 'West Gate Guard'", west.Config.Name)
	}
}

func TestCreateAgent_MultipleAgentsUnderArchitect(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	agentFiles := map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	}
	for _, id := range []string{"player", "sixtail-novel"} {
		dir := filepath.Join(root, "architect", "agents", id)
		_ = os.MkdirAll(dir, 0o755)
		for name, content := range agentFiles {
			_ = os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644)
		}
	}

	cp, _ := newPlane(t, root)

	for _, id := range []string{"player", "sixtail-novel"} {
		a, err := cp.CreateAgent(context.Background(), types.AgentConfig{ID: id, Name: id})
		if err != nil {
			t.Fatalf("CreateAgent(%s): %v", id, err)
		}

		want := filepath.Join(root, "architect", "agents", id)
		if a.Config.ConfigDir != want {
			t.Errorf("%s ConfigDir = %q, want %q", id, a.Config.ConfigDir, want)
		}
	}

	agents := cp.ListAgents()
	if len(agents) != 2 {
		t.Errorf("ListAgents returned %d, want 2", len(agents))
	}
}

// ---------------------------------------------------------------------------
// Agent lifecycle tests
// ---------------------------------------------------------------------------

func TestCreateAgent_DefaultsToDynamicKind(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "worker", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})

	cp, _ := newPlane(t, root)

	a, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID:   "worker",
		Name: "worker",
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	if a.Config.Kind != types.AgentKindDynamic {
		t.Errorf("Kind = %q, want %q", a.Config.Kind, types.AgentKindDynamic)
	}
}

func TestCreateAgent_PreservesExplicitKind(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "admin", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})

	cp, _ := newPlane(t, root)

	a, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID:   "admin",
		Name: "admin",
		Kind: types.AgentKindPersistent,
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	if a.Config.Kind != types.AgentKindPersistent {
		t.Errorf("Kind = %q, want %q", a.Config.Kind, types.AgentKindPersistent)
	}
}

func TestCreateAgent_Idempotent(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "echo", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})

	cp, _ := newPlane(t, root)
	ctx := context.Background()

	a1, err := cp.CreateAgent(ctx, types.AgentConfig{ID: "echo", Name: "echo"})
	if err != nil {
		t.Fatalf("first CreateAgent: %v", err)
	}

	a2, err := cp.CreateAgent(ctx, types.AgentConfig{ID: "echo", Name: "echo"})
	if err != nil {
		t.Fatalf("second CreateAgent: %v", err)
	}

	if a1 != a2 {
		t.Error("second CreateAgent returned a different instance; expected the same pointer")
	}
}

func TestCancelAgentRun_NotActive(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "worker", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})
	cp, _ := newPlane(t, root)
	if _, err := cp.CreateAgent(context.Background(), types.AgentConfig{ID: "worker", Name: "worker"}); err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	cancelled, err := cp.CancelAgentRun("worker", "run-1", "dialog-1")
	if err != nil {
		t.Fatalf("CancelAgentRun: %v", err)
	}
	if cancelled {
		t.Fatal("CancelAgentRun = true, want false without an active matching run")
	}
}

func TestCancelAgentRun_AgentNotFound(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "architect", "agents"), 0o755)
	cp, _ := newPlane(t, root)

	cancelled, err := cp.CancelAgentRun("missing", "run-1", "dialog-1")
	if err == nil {
		t.Fatal("CancelAgentRun error = nil, want agent not found")
	}
	if cancelled {
		t.Fatal("CancelAgentRun = true for missing agent")
	}
}

func TestStopAgentForwardsAcceptedRunTerminalBeforeReturn(t *testing.T) {
	root := setupArchitectLayout(t, "worker", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})
	cp, _ := newPlane(t, root)
	a, err := cp.CreateAgent(context.Background(), types.AgentConfig{ID: "worker", Name: "worker"})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	observer := cp.ObserveAgentOutput()
	defer cp.UnobserveAgentOutput(observer)

	const runID = "run-accepted-before-stop"
	if !a.Send(&agent.Envelope{
		AgentID: "user", RunID: runID, DialogID: "dialog-1",
		Message: types.Message{Role: "user", Content: "hello"},
	}) {
		t.Fatal("run was rejected")
	}
	if err := cp.StopAgent("worker"); err != nil {
		t.Fatalf("StopAgent: %v", err)
	}

	select {
	case env := <-observer:
		if env == nil || env.RunID != runID || env.DialogID != "dialog-1" || env.Type != "cancelled" || !env.Done {
			t.Fatalf("terminal envelope = %#v", env)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("accepted run terminal was not forwarded before stop completed")
	}
}

func TestStopAgent_RemovesFromMemory(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "temp", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})

	cp, _ := newPlane(t, root)
	ctx := context.Background()

	_, err := cp.CreateAgent(ctx, types.AgentConfig{ID: "temp", Name: "temp"})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	if _, ok := cp.GetAgent("temp"); !ok {
		t.Fatal("agent should exist after creation")
	}

	if err := cp.StopAgent("temp"); err != nil {
		t.Fatalf("StopAgent: %v", err)
	}

	if _, ok := cp.GetAgent("temp"); ok {
		t.Error("agent should not exist after stop")
	}

	if agents := cp.ListAgents(); len(agents) != 0 {
		t.Errorf("ListAgents = %d, want 0 after stop", len(agents))
	}
}

func TestStopAgent_NotFound(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "architect", "agents"), 0o755)

	cp, _ := newPlane(t, root)

	err := cp.StopAgent("nonexistent")
	if err == nil {
		t.Fatal("expected error stopping nonexistent agent")
	}
}

func TestDeleteAgent_DynamicAgent(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "disposable", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})

	cp, _ := newPlane(t, root)
	ctx := context.Background()

	_, err := cp.CreateAgent(ctx, types.AgentConfig{
		ID:   "disposable",
		Name: "disposable",
		Kind: types.AgentKindDynamic,
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	if err := cp.DeleteAgent(ctx, "disposable"); err != nil {
		t.Fatalf("DeleteAgent: %v", err)
	}

	if _, ok := cp.GetAgent("disposable"); ok {
		t.Error("agent should not exist after delete")
	}
}

func TestDeleteAgent_PersistentAgent_Rejected(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "guardian", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})

	cp, _ := newPlane(t, root)
	ctx := context.Background()

	_, err := cp.CreateAgent(ctx, types.AgentConfig{
		ID:   "guardian",
		Name: "guardian",
		Kind: types.AgentKindPersistent,
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	err = cp.DeleteAgent(ctx, "guardian")
	if err == nil {
		t.Fatal("expected error deleting persistent agent")
	}
	if !errors.Is(err, control.ErrPersistentAgent) {
		t.Errorf("error = %v, want ErrPersistentAgent", err)
	}

	if _, ok := cp.GetAgent("guardian"); !ok {
		t.Error("persistent agent should still be running after rejected delete")
	}
}

func TestDeleteAgent_NotFound(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "architect", "agents"), 0o755)

	cp, _ := newPlane(t, root)

	err := cp.DeleteAgent(context.Background(), "ghost")
	if err == nil {
		t.Fatal("expected error deleting nonexistent agent")
	}
}

func TestStopAndRecreateCycle(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "cycler", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})

	cp, _ := newPlane(t, root)
	ctx := context.Background()

	a1, err := cp.CreateAgent(ctx, types.AgentConfig{ID: "cycler", Name: "cycler"})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	if a1.Config.Kind != types.AgentKindDynamic {
		t.Fatalf("Kind = %q, want dynamic", a1.Config.Kind)
	}

	if err := cp.StopAgent("cycler"); err != nil {
		t.Fatalf("StopAgent: %v", err)
	}
	if _, ok := cp.GetAgent("cycler"); ok {
		t.Fatal("agent should not exist after stop")
	}

	a2, err := cp.CreateAgent(ctx, types.AgentConfig{ID: "cycler", Name: "cycler"})
	if err != nil {
		t.Fatalf("re-CreateAgent: %v", err)
	}
	if _, ok := cp.GetAgent("cycler"); !ok {
		t.Fatal("agent should exist after re-create")
	}
	if a1 == a2 {
		t.Error("re-created agent should be a new instance, not the same pointer")
	}
}

func TestStartAgent_ReturnsRunningAgent(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "already", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})

	cp, _ := newPlane(t, root)
	ctx := context.Background()

	created, err := cp.CreateAgent(ctx, types.AgentConfig{ID: "already", Name: "already"})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	started, err := cp.StartAgent(ctx, "already")
	if err != nil {
		t.Fatalf("StartAgent: %v", err)
	}
	if created != started {
		t.Error("StartAgent should return the same running instance")
	}
}

func TestStartAgent_NotFound_NoDB(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "architect", "agents"), 0o755)

	cp, _ := newPlane(t, root)

	_, err := cp.StartAgent(context.Background(), "missing")
	if err == nil {
		t.Fatal("expected error starting nonexistent agent without DB")
	}
}

func TestBootWorld_AgentsArePersistentKind(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	dir := filepath.Join(root, "architect", "agents", "worker")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "agent.md"), []byte("## Provider\n\nprovider: gemini\n"), 0o644)

	worldDir := filepath.Join(root, "architect", "worlds", "world0")
	_ = os.MkdirAll(worldDir, 0o755)
	_ = os.WriteFile(filepath.Join(worldDir, "world.md"), []byte("# World"), 0o644)

	ctx, cancel := context.WithCancel(context.Background())
	cp, err := control.New(ctx, control.Config{
		DataDir:   filepath.Join(root, "data"),
		AgentsDir: filepath.Join(root, "architect", "agents"),
		WorldsDir: filepath.Join(root, "architect", "worlds"),
		World:     "world0",
		Agents: []config.WorldCfgAgent{
			{ID: "w1", Archetype: "worker"},
		},
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cp.Shutdown(ctx)
		cancel()
	})

	if err := cp.BootWorld(); err != nil {
		t.Fatalf("BootWorld: %v", err)
	}

	a, ok := cp.GetAgent("w1")
	if !ok {
		t.Fatal("w1 not found after BootWorld")
	}
	if a.Config.Kind != types.AgentKindPersistent {
		t.Errorf("Kind = %q, want %q", a.Config.Kind, types.AgentKindPersistent)
	}
}

func TestBootWorld_PersistentCannotBeDeleted(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	dir := filepath.Join(root, "architect", "agents", "admin")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "agent.md"), []byte("## Provider\n\nprovider: gemini\n"), 0o644)

	worldDir := filepath.Join(root, "architect", "worlds", "world0")
	_ = os.MkdirAll(worldDir, 0o755)
	_ = os.WriteFile(filepath.Join(worldDir, "world.md"), []byte("# World"), 0o644)

	ctx, cancel := context.WithCancel(context.Background())
	cp, err := control.New(ctx, control.Config{
		DataDir:   filepath.Join(root, "data"),
		AgentsDir: filepath.Join(root, "architect", "agents"),
		WorldsDir: filepath.Join(root, "architect", "worlds"),
		World:     "world0",
		Agents: []config.WorldCfgAgent{
			{ID: "admin", Archetype: "admin"},
		},
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cp.Shutdown(ctx)
		cancel()
	})

	if err := cp.BootWorld(); err != nil {
		t.Fatalf("BootWorld: %v", err)
	}

	err = cp.DeleteAgent(ctx, "admin")
	if !errors.Is(err, control.ErrPersistentAgent) {
		t.Errorf("DeleteAgent = %v, want ErrPersistentAgent", err)
	}

	if _, ok := cp.GetAgent("admin"); !ok {
		t.Error("admin agent should still be running")
	}
}

func TestDeleteDynamicAgents_RemovesPersistentNotInManifest(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	dir := filepath.Join(root, "architect", "agents", "admin")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "agent.md"), []byte("## Provider\n\nprovider: gemini\n"), 0o644)

	worldDir := filepath.Join(root, "architect", "worlds", "world0")
	_ = os.MkdirAll(worldDir, 0o755)
	_ = os.WriteFile(filepath.Join(worldDir, "world.md"), []byte("# World"), 0o644)

	ctx, cancel := context.WithCancel(context.Background())
	cp, err := control.New(ctx, control.Config{
		DataDir:   filepath.Join(root, "data"),
		AgentsDir: filepath.Join(root, "architect", "agents"),
		WorldsDir: filepath.Join(root, "architect", "worlds"),
		World:     "world0",
		Agents: []config.WorldCfgAgent{
			{ID: "admin", Archetype: "admin"},
		},
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cp.Shutdown(ctx)
		cancel()
	})

	if err := cp.BootWorld(); err != nil {
		t.Fatalf("BootWorld: %v", err)
	}

	_, err = cp.CreateAgent(ctx, types.AgentConfig{
		ID:        "mafia-a",
		Name:      "Mafia A",
		Archetype: "admin",
		Kind:      types.AgentKindPersistent,
	})
	if err != nil {
		t.Fatalf("CreateAgent mafia-a: %v", err)
	}

	deleted, err := cp.DeleteDynamicAgents(ctx)
	if err != nil {
		t.Fatalf("DeleteDynamicAgents: %v", err)
	}
	if len(deleted) != 1 || deleted[0] != "mafia-a" {
		t.Fatalf("deleted = %v, want [mafia-a]", deleted)
	}
	if _, ok := cp.GetAgent("admin"); !ok {
		t.Error("manifest agent admin should remain")
	}
	if _, ok := cp.GetAgent("mafia-a"); ok {
		t.Error("mafia-a should be removed")
	}
}

func TestDeleteDynamicAgents_SkipsPersistentWhenNoManifest(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "solo", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})

	cp, _ := newPlane(t, root)
	ctx := context.Background()

	_, err := cp.CreateAgent(ctx, types.AgentConfig{
		ID:   "solo",
		Name: "solo",
		Kind: types.AgentKindPersistent,
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	deleted, err := cp.DeleteDynamicAgents(ctx)
	if err != nil {
		t.Fatalf("DeleteDynamicAgents: %v", err)
	}
	if len(deleted) != 0 {
		t.Fatalf("deleted = %v, want none when world manifest is empty", deleted)
	}
	if _, ok := cp.GetAgent("solo"); !ok {
		t.Error("solo should remain when manifest is empty")
	}
}

func TestStopPersistentThenRecreate(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "persist", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})

	cp, _ := newPlane(t, root)
	ctx := context.Background()

	_, err := cp.CreateAgent(ctx, types.AgentConfig{
		ID:   "persist",
		Name: "persist",
		Kind: types.AgentKindPersistent,
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	if err := cp.StopAgent("persist"); err != nil {
		t.Fatalf("StopAgent: %v", err)
	}
	if _, ok := cp.GetAgent("persist"); ok {
		t.Fatal("should not be in memory after stop")
	}

	a, err := cp.CreateAgent(ctx, types.AgentConfig{
		ID:   "persist",
		Name: "persist",
		Kind: types.AgentKindPersistent,
	})
	if err != nil {
		t.Fatalf("re-CreateAgent: %v", err)
	}
	if _, ok := cp.GetAgent("persist"); !ok {
		t.Fatal("should be back in memory after re-create")
	}
	if a.Config.Kind != types.AgentKindPersistent {
		t.Errorf("Kind = %q, want persistent", a.Config.Kind)
	}
}

func TestResolveArchetypeDir_WorldArchetypeFolder(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	_ = os.MkdirAll(filepath.Join(root, "architect", "agents"), 0o755)

	archetypeDir := filepath.Join(root, "architect", "worlds", "world0", "archetype", "assistant")
	_ = os.MkdirAll(archetypeDir, 0o755)
	_ = os.WriteFile(filepath.Join(archetypeDir, "agent.md"), []byte("## Provider\n\nprovider: gemini\n"), 0o644)

	worldDir := filepath.Join(root, "architect", "worlds", "world0")
	_ = os.WriteFile(filepath.Join(worldDir, "world.md"), []byte("# World"), 0o644)

	ctx, cancel := context.WithCancel(context.Background())
	cp, err := control.New(ctx, control.Config{
		DataDir:   filepath.Join(root, "data"),
		AgentsDir: filepath.Join(root, "architect", "agents"),
		WorldsDir: filepath.Join(root, "architect", "worlds"),
		World:     "world0",
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cp.Shutdown(ctx)
		cancel()
	})

	a, err := cp.CreateAgent(ctx, types.AgentConfig{
		ID:        "asst-1",
		Name:      "asst-1",
		Archetype: "assistant",
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	if a.Config.ConfigDir != archetypeDir {
		t.Errorf("ConfigDir = %q, want world archetype dir %q", a.Config.ConfigDir, archetypeDir)
	}
	if a.Config.Archetype != "assistant" {
		t.Errorf("Archetype = %q, want assistant", a.Config.Archetype)
	}
}

func TestResolveArchetypeDir_GlobFallbackWhenWorldFolderDiffers(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "architect", "agents"), 0o755)

	archetypeDir := filepath.Join(root, "architect", "worlds", "world5-Ghostline", "archetype", "ghostline-scribe")
	_ = os.MkdirAll(archetypeDir, 0o755)
	_ = os.WriteFile(filepath.Join(archetypeDir, "config.md"), []byte("provider: gemini\ndialog_context: true\n"), 0o644)

	ctx, cancel := context.WithCancel(context.Background())
	cp, err := control.New(ctx, control.Config{
		DataDir:   filepath.Join(root, "data"),
		AgentsDir: filepath.Join(root, "architect", "agents"),
		WorldsDir: filepath.Join(root, "architect", "worlds"),
		World:     "world0-Standalone-Complex",
		WorldID:   "world5",
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cp.Shutdown(ctx)
		cancel()
	})

	a, err := cp.CreateAgent(ctx, types.AgentConfig{
		ID:        "hiram-1",
		Name:      "hiram-1",
		Archetype: "ghostline-scribe",
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	if a.Config.ConfigDir != archetypeDir {
		t.Errorf("ConfigDir = %q, want glob-resolved %q", a.Config.ConfigDir, archetypeDir)
	}
	if !a.Config.DialogContext {
		t.Fatal("DialogContext = false, want true from glob-resolved config.md")
	}
	if cp.DialogBinder("hiram-1") == nil {
		t.Fatal("DialogBinder is nil after glob-resolved dialog_context")
	}
}

func TestEnsureDialogWiring_EnablesAfterConfigAppears(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	agentDir := filepath.Join(root, "architect", "agents", "scribe")
	_ = os.MkdirAll(agentDir, 0o755)
	_ = os.WriteFile(filepath.Join(agentDir, "config.md"), []byte("provider: gemini\n"), 0o644)

	ctx, cancel := context.WithCancel(context.Background())
	cp, err := control.New(ctx, control.Config{
		DataDir:   filepath.Join(root, "data"),
		AgentsDir: filepath.Join(root, "architect", "agents"),
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cp.Shutdown(ctx)
		cancel()
	})

	if _, err := cp.CreateAgent(ctx, types.AgentConfig{
		ID:        "scribe-1",
		Name:      "scribe-1",
		Archetype: "scribe",
	}); err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	if cp.DialogBinder("scribe-1") != nil {
		t.Fatal("DialogBinder already set; test needs dialog_context off at create")
	}

	if err := os.WriteFile(filepath.Join(agentDir, "config.md"), []byte("provider: gemini\ndialog_context: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !cp.EnsureDialogWiring("scribe-1") {
		t.Fatal("EnsureDialogWiring returned false after config.md gained dialog_context")
	}
	if cp.DialogBinder("scribe-1") == nil {
		t.Fatal("DialogBinder still nil after EnsureDialogWiring")
	}
}

func TestMixedLifecycle_PersistentAndDynamic(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	for _, name := range []string{"admin", "worker"} {
		dir := filepath.Join(root, "architect", "agents", name)
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, "agent.md"), []byte("## Provider\n\nprovider: gemini\n"), 0o644)
	}

	worldDir := filepath.Join(root, "architect", "worlds", "world0")
	_ = os.MkdirAll(worldDir, 0o755)
	_ = os.WriteFile(filepath.Join(worldDir, "world.md"), []byte("# World"), 0o644)

	ctx, cancel := context.WithCancel(context.Background())
	cp, err := control.New(ctx, control.Config{
		DataDir:   filepath.Join(root, "data"),
		AgentsDir: filepath.Join(root, "architect", "agents"),
		WorldsDir: filepath.Join(root, "architect", "worlds"),
		World:     "world0",
		Agents: []config.WorldCfgAgent{
			{ID: "admin", Archetype: "admin"},
		},
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cp.Shutdown(ctx)
		cancel()
	})

	if err := cp.BootWorld(); err != nil {
		t.Fatalf("BootWorld: %v", err)
	}

	_, err = cp.CreateAgent(ctx, types.AgentConfig{
		ID:        "dyn-1",
		Name:      "dyn-1",
		Archetype: "worker",
	})
	if err != nil {
		t.Fatalf("CreateAgent dyn-1: %v", err)
	}

	agents := cp.ListAgents()
	if len(agents) != 2 {
		t.Fatalf("ListAgents = %d, want 2", len(agents))
	}

	admin, _ := cp.GetAgent("admin")
	dyn, _ := cp.GetAgent("dyn-1")
	if admin.Config.Kind != types.AgentKindPersistent {
		t.Errorf("admin Kind = %q, want persistent", admin.Config.Kind)
	}
	if dyn.Config.Kind != types.AgentKindDynamic {
		t.Errorf("dyn-1 Kind = %q, want dynamic", dyn.Config.Kind)
	}

	if err := cp.DeleteAgent(ctx, "admin"); !errors.Is(err, control.ErrPersistentAgent) {
		t.Errorf("delete admin = %v, want ErrPersistentAgent", err)
	}

	if err := cp.DeleteAgent(ctx, "dyn-1"); err != nil {
		t.Fatalf("delete dyn-1: %v", err)
	}

	agents = cp.ListAgents()
	if len(agents) != 1 {
		t.Fatalf("ListAgents = %d, want 1 (only admin)", len(agents))
	}
	if _, ok := cp.GetAgent("admin"); !ok {
		t.Error("admin should still be running")
	}
	if _, ok := cp.GetAgent("dyn-1"); ok {
		t.Error("dyn-1 should be gone after delete")
	}
}

// ---------------------------------------------------------------------------
// Idle state lifecycle tests
// ---------------------------------------------------------------------------

// waitForStatus polls until the agent reaches the expected status or times out.
func waitForStatus(t *testing.T, cp *control.Plane, id string, want types.AgentStatus) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		a, ok := cp.GetAgent(id)
		if ok && a.GetStatus() == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	a, ok := cp.GetAgent(id)
	if !ok {
		t.Fatalf("agent %q not found while waiting for status %q", id, want)
	}
	t.Fatalf("agent %q status = %q after timeout, want %q", id, a.GetStatus(), want)
}

func TestIdleAgent_TransitionsRunningToIdle(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "idler", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})

	cp, _ := newPlane(t, root)
	ctx := context.Background()

	_, err := cp.CreateAgent(ctx, types.AgentConfig{ID: "idler", Name: "idler"})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	waitForStatus(t, cp, "idler", types.AgentStatusRunning)

	if err := cp.IdleAgent("idler"); err != nil {
		t.Fatalf("IdleAgent: %v", err)
	}

	a, ok := cp.GetAgent("idler")
	if !ok {
		t.Fatal("agent should still be in memory after idle")
	}
	if a.GetStatus() != types.AgentStatusIdle {
		t.Errorf("Status = %q, want idle", a.GetStatus())
	}
}

func TestIdleAgent_NotFound(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "architect", "agents"), 0o755)

	cp, _ := newPlane(t, root)

	err := cp.IdleAgent("nonexistent")
	if err == nil {
		t.Fatal("expected error idling nonexistent agent")
	}
}

func TestStartAgent_ActivatesIdleAgent(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "sleeper", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})

	cp, _ := newPlane(t, root)
	ctx := context.Background()

	_, err := cp.CreateAgent(ctx, types.AgentConfig{ID: "sleeper", Name: "sleeper"})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	waitForStatus(t, cp, "sleeper", types.AgentStatusRunning)

	if err := cp.IdleAgent("sleeper"); err != nil {
		t.Fatalf("IdleAgent: %v", err)
	}

	a, err := cp.StartAgent(ctx, "sleeper")
	if err != nil {
		t.Fatalf("StartAgent: %v", err)
	}
	if a.GetStatus() != types.AgentStatusRunning {
		t.Errorf("Status after StartAgent = %q, want running", a.GetStatus())
	}
}

func TestStopAgent_WorksFromIdle(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "napper", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})

	cp, _ := newPlane(t, root)
	ctx := context.Background()

	_, err := cp.CreateAgent(ctx, types.AgentConfig{ID: "napper", Name: "napper"})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	waitForStatus(t, cp, "napper", types.AgentStatusRunning)

	if err := cp.IdleAgent("napper"); err != nil {
		t.Fatalf("IdleAgent: %v", err)
	}

	if err := cp.StopAgent("napper"); err != nil {
		t.Fatalf("StopAgent from idle: %v", err)
	}

	if _, ok := cp.GetAgent("napper"); ok {
		t.Error("agent should not be in memory after stop")
	}
}

func TestCreateAgent_WithInitialStatusIdle(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "warm", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})

	cp, _ := newPlane(t, root)
	ctx := context.Background()

	_, err := cp.CreateAgent(ctx, types.AgentConfig{
		ID:            "warm",
		Name:          "warm",
		InitialStatus: types.AgentStatusIdle,
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	waitForStatus(t, cp, "warm", types.AgentStatusIdle)

	if _, ok := cp.GetAgent("warm"); !ok {
		t.Error("idle agent should be in memory")
	}
}

func TestDeleteAgent_WorksFromIdle(t *testing.T) {
	t.Parallel()
	root := setupArchitectLayout(t, "idle-del", map[string]string{
		"agent.md": "## Provider\n\nprovider: gemini\n",
	})

	cp, _ := newPlane(t, root)
	ctx := context.Background()

	_, err := cp.CreateAgent(ctx, types.AgentConfig{
		ID:   "idle-del",
		Name: "idle-del",
		Kind: types.AgentKindDynamic,
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	waitForStatus(t, cp, "idle-del", types.AgentStatusRunning)

	if err := cp.IdleAgent("idle-del"); err != nil {
		t.Fatalf("IdleAgent: %v", err)
	}

	if err := cp.DeleteAgent(ctx, "idle-del"); err != nil {
		t.Fatalf("DeleteAgent from idle: %v", err)
	}

	if _, ok := cp.GetAgent("idle-del"); ok {
		t.Error("agent should not exist after delete")
	}
}
