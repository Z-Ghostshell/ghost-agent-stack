package tools_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

// mockKnowledgeStore is an in-memory KnowledgeStore for testing.
type mockKnowledgeStore struct {
	mu     sync.Mutex
	items  map[string]*store.Knowledge
	access map[string][]store.KnowledgeAccess // keyed by knowledge_id
}

func newMockKnowledgeStore() *mockKnowledgeStore {
	return &mockKnowledgeStore{
		items:  make(map[string]*store.Knowledge),
		access: make(map[string][]store.KnowledgeAccess),
	}
}

func (m *mockKnowledgeStore) Create(_ context.Context, k *store.Knowledge) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.items[k.ID]; exists {
		return fmt.Errorf("knowledge %q already exists", k.ID)
	}
	cp := *k
	cp.CreatedAt = time.Now()
	cp.UpdatedAt = cp.CreatedAt
	m.items[k.ID] = &cp
	return nil
}

func (m *mockKnowledgeStore) Get(_ context.Context, id string) (*store.Knowledge, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.items[id]
	if !ok {
		return nil, fmt.Errorf("knowledge %q not found", id)
	}
	cp := *k
	return &cp, nil
}

func (m *mockKnowledgeStore) Update(_ context.Context, k *store.Knowledge) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.items[k.ID]
	if !ok {
		return fmt.Errorf("knowledge %q not found", k.ID)
	}
	existing.Title = k.Title
	existing.Content = k.Content
	existing.UpdatedAt = time.Now()
	return nil
}

func (m *mockKnowledgeStore) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.items[id]; !ok {
		return fmt.Errorf("knowledge %q not found", id)
	}
	delete(m.items, id)
	delete(m.access, id)
	return nil
}

func (m *mockKnowledgeStore) List(_ context.Context, worldID string) ([]*store.Knowledge, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var result []*store.Knowledge
	for _, k := range m.items {
		if worldID == "" || k.WorldID == worldID {
			cp := *k
			result = append(result, &cp)
		}
	}
	return result, nil
}

func (m *mockKnowledgeStore) ListByTeam(_ context.Context, teamID string) ([]*store.Knowledge, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var result []*store.Knowledge
	for _, k := range m.items {
		if k.TeamID == teamID {
			cp := *k
			result = append(result, &cp)
		}
	}
	return result, nil
}

func (m *mockKnowledgeStore) DeleteByTeam(_ context.Context, teamID string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for id, k := range m.items {
		if k.TeamID == teamID {
			delete(m.items, id)
			delete(m.access, id)
			n++
		}
	}
	return n, nil
}

func (m *mockKnowledgeStore) DeleteAll(_ context.Context) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := len(m.items)
	m.items = make(map[string]*store.Knowledge)
	m.access = make(map[string][]store.KnowledgeAccess)
	return n, nil
}

func (m *mockKnowledgeStore) TransferOwner(_ context.Context, knowledgeID, newOwnerID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.items[knowledgeID]
	if !ok {
		return fmt.Errorf("knowledge %q not found", knowledgeID)
	}
	k.OwnerID = newOwnerID
	return nil
}

func (m *mockKnowledgeStore) OrphanByOwner(_ context.Context, agentID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range m.items {
		if k.OwnerID == agentID {
			k.OwnerID = ""
		}
	}
	return nil
}

func (m *mockKnowledgeStore) RevokeAllAgentAccess(_ context.Context, agentID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for kid, acl := range m.access {
		var kept []store.KnowledgeAccess
		for _, a := range acl {
			if a.AgentID != agentID {
				kept = append(kept, a)
			}
		}
		m.access[kid] = kept
	}
	return nil
}

func (m *mockKnowledgeStore) GarbageCollect(_ context.Context) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for id, k := range m.items {
		if k.OwnerID == "" && k.TeamID != "" && len(m.access[id]) == 0 {
			delete(m.items, id)
			delete(m.access, id)
			n++
		}
	}
	return n, nil
}

func (m *mockKnowledgeStore) GrantAccess(_ context.Context, knowledgeID, agentID, teamID, permission string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.access[knowledgeID] {
		if a.AgentID == agentID && a.TeamID == teamID && a.Permission == permission {
			return nil
		}
	}
	m.access[knowledgeID] = append(m.access[knowledgeID], store.KnowledgeAccess{
		KnowledgeID: knowledgeID,
		AgentID:     agentID,
		TeamID:      teamID,
		Permission:  permission,
		GrantedAt:   time.Now(),
	})
	return nil
}

func (m *mockKnowledgeStore) RevokeAccess(_ context.Context, knowledgeID, agentID, teamID, permission string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	entries := m.access[knowledgeID]
	var filtered []store.KnowledgeAccess
	for _, a := range entries {
		if (a.AgentID != agentID && a.TeamID != teamID) || a.Permission != permission {
			filtered = append(filtered, a)
		}
	}
	m.access[knowledgeID] = filtered
	return nil
}

func (m *mockKnowledgeStore) SetAccessList(_ context.Context, knowledgeID string, entries []store.KnowledgeAccess) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.access[knowledgeID] = entries
	return nil
}

func (m *mockKnowledgeStore) ListAccess(_ context.Context, knowledgeID string) ([]store.KnowledgeAccess, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.access[knowledgeID], nil
}

func (m *mockKnowledgeStore) ForAgent(_ context.Context, agentID string) ([]*store.Knowledge, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := make(map[string]bool)
	var result []*store.Knowledge
	for kid, entries := range m.access {
		for _, a := range entries {
			if a.AgentID == agentID && !seen[kid] {
				seen[kid] = true
				if k, ok := m.items[kid]; ok {
					cp := *k
					result = append(result, &cp)
				}
			}
		}
	}
	return result, nil
}

func (m *mockKnowledgeStore) HasPermission(_ context.Context, knowledgeID, agentID, permission string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if k, ok := m.items[knowledgeID]; ok && k.OwnerID != "" && k.OwnerID == agentID {
		return true, nil
	}
	for _, a := range m.access[knowledgeID] {
		if a.AgentID != agentID {
			continue
		}
		if permission == "read" && (a.Permission == "read" || a.Permission == "write") {
			return true, nil
		}
		if a.Permission == permission {
			return true, nil
		}
	}
	return false, nil
}

func setupKnowledgeContext(t *testing.T, agentID string) (*tools.KnowledgeContext, *mockKnowledgeStore) {
	t.Helper()
	ms := newMockKnowledgeStore()

	_ = ms.Create(context.Background(), &store.Knowledge{
		ID: "handbook", WorldID: "world0", Title: "Company Handbook", Content: "Welcome to Acme.",
	})
	_ = ms.Create(context.Background(), &store.Knowledge{
		ID: "spec-alpha", WorldID: "world0", Title: "Project Alpha Spec", Content: "Alpha is a secret project.",
	})

	_ = ms.GrantAccess(context.Background(), "handbook", agentID, "", "read")
	_ = ms.GrantAccess(context.Background(), "spec-alpha", agentID, "", "write")

	return &tools.KnowledgeContext{Store: ms, AgentID: agentID}, ms
}

func TestSyscallKnowledgeList(t *testing.T) {
	t.Parallel()
	kc, _ := setupKnowledgeContext(t, "agent-a")

	tool := tools.NewSyscallKnowledgeListTool(kc)
	if tool.Name() != "syscall.knowledge.list" {
		t.Errorf("Name() = %q", tool.Name())
	}

	result, err := tool.Execute(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}
	if !strings.Contains(result.Output, "handbook") {
		t.Errorf("output should contain 'handbook', got: %s", result.Output)
	}
	if !strings.Contains(result.Output, "spec-alpha") {
		t.Errorf("output should contain 'spec-alpha', got: %s", result.Output)
	}
	if !strings.Contains(result.Output, "Total: 2") {
		t.Errorf("output should show total 2, got: %s", result.Output)
	}
}

func TestSyscallKnowledgeList_NoAccess(t *testing.T) {
	t.Parallel()
	ms := newMockKnowledgeStore()
	_ = ms.Create(context.Background(), &store.Knowledge{
		ID: "secret", WorldID: "world0", Title: "Secret", Content: "hidden",
	})
	kc := &tools.KnowledgeContext{Store: ms, AgentID: "outsider"}

	tool := tools.NewSyscallKnowledgeListTool(kc)
	result, err := tool.Execute(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "No knowledge") {
		t.Errorf("expected empty list message, got: %s", result.Output)
	}
}

func TestSyscallKnowledgeRead(t *testing.T) {
	t.Parallel()
	kc, _ := setupKnowledgeContext(t, "agent-a")

	tool := tools.NewSyscallKnowledgeReadTool(kc)
	if tool.Name() != "syscall.knowledge.read" {
		t.Errorf("Name() = %q", tool.Name())
	}

	result, err := tool.Execute(context.Background(), map[string]any{"id": "handbook"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}
	if !strings.Contains(result.Output, "Welcome to Acme.") {
		t.Errorf("output should contain content, got: %s", result.Output)
	}
	if !strings.Contains(result.Output, "Company Handbook") {
		t.Errorf("output should contain title, got: %s", result.Output)
	}
}

func TestSyscallKnowledgeRead_WriteImpliesRead(t *testing.T) {
	t.Parallel()
	kc, _ := setupKnowledgeContext(t, "agent-a")

	tool := tools.NewSyscallKnowledgeReadTool(kc)
	// agent-a has write on spec-alpha, which should imply read access.
	result, err := tool.Execute(context.Background(), map[string]any{"id": "spec-alpha"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("write should imply read, ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}
	if !strings.Contains(result.Output, "Alpha is a secret project.") {
		t.Errorf("output should contain content, got: %s", result.Output)
	}
}

func TestSyscallKnowledgeRead_AccessDenied(t *testing.T) {
	t.Parallel()
	ms := newMockKnowledgeStore()
	_ = ms.Create(context.Background(), &store.Knowledge{
		ID: "secret", WorldID: "world0", Title: "Secret", Content: "hidden",
	})
	kc := &tools.KnowledgeContext{Store: ms, AgentID: "outsider"}

	tool := tools.NewSyscallKnowledgeReadTool(kc)
	result, err := tool.Execute(context.Background(), map[string]any{"id": "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1 for denied access, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "access denied") {
		t.Errorf("output should say access denied, got: %s", result.Output)
	}
}

func TestSyscallKnowledgeRead_MissingParam(t *testing.T) {
	t.Parallel()
	kc, _ := setupKnowledgeContext(t, "agent-a")

	tool := tools.NewSyscallKnowledgeReadTool(kc)
	result, err := tool.Execute(context.Background(), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1 for missing param, got %d", result.ExitCode)
	}
}

func TestSyscallKnowledgeWrite(t *testing.T) {
	t.Parallel()
	kc, ms := setupKnowledgeContext(t, "agent-a")

	tool := tools.NewSyscallKnowledgeWriteTool(kc)
	if tool.Name() != "syscall.knowledge.write" {
		t.Errorf("Name() = %q", tool.Name())
	}

	// agent-a has write on spec-alpha.
	result, err := tool.Execute(context.Background(), map[string]any{
		"id":      "spec-alpha",
		"content": "Alpha has been updated.",
		"title":   "Project Alpha Spec v2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}

	// Verify the update persisted.
	k, _ := ms.Get(context.Background(), "spec-alpha")
	if k.Content != "Alpha has been updated." {
		t.Errorf("content not updated, got: %s", k.Content)
	}
	if k.Title != "Project Alpha Spec v2" {
		t.Errorf("title not updated, got: %s", k.Title)
	}
}

func TestSyscallKnowledgeWrite_ReadOnly(t *testing.T) {
	t.Parallel()
	kc, _ := setupKnowledgeContext(t, "agent-a")

	tool := tools.NewSyscallKnowledgeWriteTool(kc)
	// agent-a only has read on handbook, not write.
	result, err := tool.Execute(context.Background(), map[string]any{
		"id":      "handbook",
		"content": "Hacked content",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1 for write on read-only, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "access denied") {
		t.Errorf("output should say access denied, got: %s", result.Output)
	}
}

func TestSyscallKnowledgeDelete(t *testing.T) {
	t.Parallel()
	kc, ms := setupKnowledgeContext(t, "agent-a")

	tool := tools.NewSyscallKnowledgeDeleteTool(kc)
	if tool.Name() != "syscall.knowledge.delete" {
		t.Errorf("Name() = %q", tool.Name())
	}

	// agent-a has write on spec-alpha.
	result, err := tool.Execute(context.Background(), map[string]any{"id": "spec-alpha"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}

	// Verify deletion.
	_, err = ms.Get(context.Background(), "spec-alpha")
	if err == nil {
		t.Error("spec-alpha should have been deleted")
	}
}

func TestSyscallKnowledgeDelete_ReadOnly(t *testing.T) {
	t.Parallel()
	kc, _ := setupKnowledgeContext(t, "agent-a")

	tool := tools.NewSyscallKnowledgeDeleteTool(kc)
	// agent-a only has read on handbook.
	result, err := tool.Execute(context.Background(), map[string]any{"id": "handbook"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1 for delete on read-only, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "access denied") {
		t.Errorf("output should say access denied, got: %s", result.Output)
	}
}

func TestSyscallKnowledgeDelete_NoAccess(t *testing.T) {
	t.Parallel()
	ms := newMockKnowledgeStore()
	_ = ms.Create(context.Background(), &store.Knowledge{
		ID: "protected", WorldID: "world0", Title: "Protected", Content: "safe",
	})
	kc := &tools.KnowledgeContext{Store: ms, AgentID: "outsider"}

	tool := tools.NewSyscallKnowledgeDeleteTool(kc)
	result, err := tool.Execute(context.Background(), map[string]any{"id": "protected"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1 for outsider delete, got %d", result.ExitCode)
	}
}

func TestSyscallKnowledgeWrite_MissingParams(t *testing.T) {
	t.Parallel()
	kc, _ := setupKnowledgeContext(t, "agent-a")

	tool := tools.NewSyscallKnowledgeWriteTool(kc)
	result, err := tool.Execute(context.Background(), map[string]any{"id": "spec-alpha"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1 for missing content, got %d", result.ExitCode)
	}
}

func TestSyscallKnowledgeGrant_OwnerGrantsRead(t *testing.T) {
	t.Parallel()
	ms := newMockKnowledgeStore()
	_ = ms.Create(context.Background(), &store.Knowledge{
		ID: "game-log", WorldID: "w", OwnerID: "mod", Title: "Log", Content: "state",
	})
	kc := &tools.KnowledgeContext{Store: ms, AgentID: "mod"}

	tool := tools.NewSyscallKnowledgeGrantTool(kc)
	result, err := tool.Execute(context.Background(), map[string]any{
		"id": "game-log", "permission": "read", "agent_id": "town-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}
	readTool := tools.NewSyscallKnowledgeReadTool(&tools.KnowledgeContext{Store: ms, AgentID: "town-1"})
	r2, err := readTool.Execute(context.Background(), map[string]any{"id": "game-log"})
	if err != nil {
		t.Fatal(err)
	}
	if r2.ExitCode != 0 || !strings.Contains(r2.Output, "state") {
		t.Errorf("grantee should read, got exit %d: %s", r2.ExitCode, r2.Output)
	}
}

func TestSyscallKnowledgeGrant_DeniedWithoutWrite(t *testing.T) {
	t.Parallel()
	ms := newMockKnowledgeStore()
	_ = ms.Create(context.Background(), &store.Knowledge{
		ID: "game-log", WorldID: "w", OwnerID: "mod", Title: "Log", Content: "state",
	})
	kc := &tools.KnowledgeContext{Store: ms, AgentID: "outsider"}

	tool := tools.NewSyscallKnowledgeGrantTool(kc)
	result, err := tool.Execute(context.Background(), map[string]any{
		"id": "game-log", "permission": "read", "agent_id": "town-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 || !strings.Contains(result.Output, "access denied") {
		t.Errorf("want access denied, got exit %d: %s", result.ExitCode, result.Output)
	}
}

func TestSyscallKnowledgeGrant_InvalidTarget(t *testing.T) {
	t.Parallel()
	ms := newMockKnowledgeStore()
	_ = ms.Create(context.Background(), &store.Knowledge{
		ID: "game-log", WorldID: "w", OwnerID: "mod", Title: "Log", Content: "state",
	})
	kc := &tools.KnowledgeContext{Store: ms, AgentID: "mod"}

	tool := tools.NewSyscallKnowledgeGrantTool(kc)
	result, err := tool.Execute(context.Background(), map[string]any{
		"id": "game-log", "permission": "read",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 || !strings.Contains(result.Output, "exactly one") {
		t.Errorf("want validation error, got exit %d: %s", result.ExitCode, result.Output)
	}
}

func TestSyscallKnowledgeCreate_GrantReadToAgents(t *testing.T) {
	t.Parallel()
	ms := newMockKnowledgeStore()
	kc := &tools.KnowledgeContext{Store: ms, AgentID: "moderator"}

	tool := tools.NewSyscallKnowledgeCreateTool(kc)
	result, err := tool.Execute(context.Background(), map[string]any{
		"title":                "Mafia Town Game Log",
		"content":              "Night 1",
		"grant_read_to_agents": []any{"town-1", "town-2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}
	const prefix = "knowledge created: id="
	if !strings.HasPrefix(result.Output, prefix) {
		t.Fatalf("unexpected output: %s", result.Output)
	}
	rest := strings.TrimPrefix(result.Output, prefix)
	kid, _, ok := strings.Cut(rest, " title=")
	if !ok || kid == "" {
		t.Fatalf("could not parse knowledge id from: %s", result.Output)
	}

	for _, agent := range []string{"town-1", "town-2"} {
		readTool := tools.NewSyscallKnowledgeReadTool(&tools.KnowledgeContext{Store: ms, AgentID: agent})
		r, err := readTool.Execute(context.Background(), map[string]any{"id": kid})
		if err != nil {
			t.Fatal(err)
		}
		if r.ExitCode != 0 || !strings.Contains(r.Output, "Night 1") {
			t.Errorf("agent %q should read after create-time grant, exit %d: %s", agent, r.ExitCode, r.Output)
		}
	}
}

func TestSyscallKnowledgeCreate_GrantWriteToAgents(t *testing.T) {
	t.Parallel()
	ms := newMockKnowledgeStore()
	kc := &tools.KnowledgeContext{Store: ms, AgentID: "moderator"}

	tool := tools.NewSyscallKnowledgeCreateTool(kc)
	result, err := tool.Execute(context.Background(), map[string]any{
		"title":                 "Mafia Board",
		"content":               "Members: town-3, town-7",
		"grant_write_to_agents": []any{"town-3", "town-7"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}
	const prefix = "knowledge created: id="
	rest := strings.TrimPrefix(result.Output, prefix)
	kid, _, ok := strings.Cut(rest, " title=")
	if !ok || kid == "" {
		t.Fatalf("could not parse knowledge id from: %s", result.Output)
	}

	for _, agent := range []string{"town-3", "town-7"} {
		writeTool := tools.NewSyscallKnowledgeWriteTool(&tools.KnowledgeContext{Store: ms, AgentID: agent})
		r, err := writeTool.Execute(context.Background(), map[string]any{
			"id":      kid,
			"content": "Members: town-3, town-7\nNight 1: agreed",
		})
		if err != nil {
			t.Fatal(err)
		}
		if r.ExitCode != 0 {
			t.Errorf("agent %q should write after create-time grant, exit %d: %s", agent, r.ExitCode, r.Output)
		}
	}
}

func TestToolSpecs(t *testing.T) {
	t.Parallel()
	kc, _ := setupKnowledgeContext(t, "agent-a")

	toolsList := []struct {
		name string
		tool interface {
			Spec() interface{ Name() string }
		}
	}{
		{"syscall.knowledge.list", nil},
		{"syscall.knowledge.read", nil},
		{"syscall.knowledge.write", nil},
		{"syscall.knowledge.delete", nil},
		{"syscall.knowledge.grant", nil},
	}

	listTool := tools.NewSyscallKnowledgeListTool(kc)
	readTool := tools.NewSyscallKnowledgeReadTool(kc)
	writeTool := tools.NewSyscallKnowledgeWriteTool(kc)
	deleteTool := tools.NewSyscallKnowledgeDeleteTool(kc)
	grantTool := tools.NewSyscallKnowledgeGrantTool(kc)

	for i, spec := range []struct {
		name string
		desc string
	}{
		{listTool.Spec().Name, listTool.Spec().Description},
		{readTool.Spec().Name, readTool.Spec().Description},
		{writeTool.Spec().Name, writeTool.Spec().Description},
		{deleteTool.Spec().Name, deleteTool.Spec().Description},
		{grantTool.Spec().Name, grantTool.Spec().Description},
	} {
		if spec.name != toolsList[i].name {
			t.Errorf("Spec[%d].Name = %q, want %q", i, spec.name, toolsList[i].name)
		}
		if spec.desc == "" {
			t.Errorf("Spec[%d].Description is empty", i)
		}
	}
}
