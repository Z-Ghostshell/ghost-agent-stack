package tools_test

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

// mockTaskStore is an in-memory TaskStore for testing.
type mockTaskStore struct {
	mu    sync.Mutex
	items map[string]*store.Task
}

func newMockTaskStore() *mockTaskStore {
	return &mockTaskStore{items: make(map[string]*store.Task)}
}

func (m *mockTaskStore) Create(_ context.Context, t *store.Task) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.items[t.ID]; exists {
		return fmt.Errorf("task %q already exists", t.ID)
	}
	cp := *t
	cp.CreatedAt = time.Now()
	cp.UpdatedAt = cp.CreatedAt
	m.items[t.ID] = &cp
	return nil
}

func (m *mockTaskStore) Get(_ context.Context, id string) (*store.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.items[id]
	if !ok {
		return nil, nil
	}
	cp := *t
	return &cp, nil
}

func (m *mockTaskStore) List(_ context.Context, ownerID string, statuses []string) ([]*store.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	statusSet := make(map[string]bool, len(statuses))
	for _, s := range statuses {
		statusSet[s] = true
	}

	var result []*store.Task
	for _, t := range m.items {
		if ownerID != "" && t.OwnerID != ownerID {
			continue
		}
		if len(statusSet) > 0 && !statusSet[t.Status] {
			continue
		}
		cp := *t
		result = append(result, &cp)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Priority != result[j].Priority {
			return result[i].Priority > result[j].Priority
		}
		return result[i].CreatedAt.Before(result[j].CreatedAt)
	})
	return result, nil
}

func (m *mockTaskStore) ListPaged(ctx context.Context, ownerID string, statuses []string, limit, offset int) (*store.TaskListResult, error) {
	all, err := m.List(ctx, ownerID, statuses)
	if err != nil {
		return nil, err
	}
	total := len(all)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return &store.TaskListResult{Tasks: all[offset:end], Total: total}, nil
}

func (m *mockTaskStore) UpdateStatus(_ context.Context, id string, status string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.items[id]
	if !ok {
		return fmt.Errorf("task %q not found", id)
	}
	t.Status = status
	t.UpdatedAt = time.Now()
	return nil
}

func (m *mockTaskStore) Update(_ context.Context, t *store.Task) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.items[t.ID]
	if !ok {
		return fmt.Errorf("task %q not found", t.ID)
	}
	existing.OwnerID = t.OwnerID
	existing.Title = t.Title
	existing.Description = t.Description
	existing.Status = t.Status
	existing.Priority = t.Priority
	existing.Metadata = t.Metadata
	existing.UpdatedAt = time.Now()
	return nil
}

func (m *mockTaskStore) DeleteAll(_ context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := int64(len(m.items))
	m.items = make(map[string]*store.Task)
	return n, nil
}

// putTask inserts a task as-is (for tests that need specific UpdatedAt / status).
func (m *mockTaskStore) putTask(t *store.Task) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *t
	m.items[t.ID] = &cp
}

func setupTaskContext(agentID string) (*tools.TaskContext, *mockTaskStore) {
	ms := newMockTaskStore()
	return &tools.TaskContext{Store: ms, AgentID: agentID}, ms
}

// --- syscall.task.create ---

func TestSyscallTaskCreate(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("orchestrator")

	tool := tools.NewSyscallTaskCreateTool(tc)
	if tool.Name() != "syscall.task.create" {
		t.Errorf("Name() = %q", tool.Name())
	}

	result, err := tool.Execute(context.Background(), map[string]any{
		"title":       "Build landing page",
		"description": "Create a responsive landing page for acme.com",
		"owner_id":    "worker-a",
		"priority":    float64(5),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}
	if !strings.Contains(result.Output, "Build landing page") {
		t.Errorf("output should contain title, got: %s", result.Output)
	}
	if !strings.Contains(result.Output, "owner=worker-a") {
		t.Errorf("output should contain owner, got: %s", result.Output)
	}
	if !strings.Contains(result.Output, "priority=5") {
		t.Errorf("output should contain priority, got: %s", result.Output)
	}

	// Verify persistence.
	var task *store.Task
	for _, v := range ms.items {
		task = v
	}
	if task == nil {
		t.Fatal("task not persisted")
		return
	}
	if task.Title != "Build landing page" {
		t.Errorf("title = %q", task.Title)
	}
	if task.Description != "Create a responsive landing page for acme.com" {
		t.Errorf("description = %q", task.Description)
	}
	if task.OwnerID != "worker-a" {
		t.Errorf("owner = %q", task.OwnerID)
	}
	if task.CreatedBy != "orchestrator" {
		t.Errorf("created_by = %q", task.CreatedBy)
	}
	if task.Status != "todo" {
		t.Errorf("status = %q", task.Status)
	}
	if task.Priority != 5 {
		t.Errorf("priority = %d", task.Priority)
	}
}

func TestSyscallTaskCreate_DefaultOwner(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("self-agent")

	tool := tools.NewSyscallTaskCreateTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{
		"title": "Self-assigned task",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}
	if !strings.Contains(result.Output, "owner=self-agent") {
		t.Errorf("expected default owner=self-agent, got: %s", result.Output)
	}

	for _, v := range ms.items {
		if v.OwnerID != "self-agent" {
			t.Errorf("owner should default to self, got: %q", v.OwnerID)
		}
	}
}

func TestSyscallTaskCreate_MissingTitle(t *testing.T) {
	t.Parallel()
	tc, _ := setupTaskContext("agent-a")

	tool := tools.NewSyscallTaskCreateTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1 for missing title, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "title is required") {
		t.Errorf("output = %q", result.Output)
	}
}

// --- syscall.task.list ---

func TestSyscallTaskList(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("worker-a")

	_ = ms.Create(context.Background(), &store.Task{
		ID: "t1", WorldID: "world0", OwnerID: "worker-a", Title: "Task One", Status: "todo", Priority: 1,
	})
	_ = ms.Create(context.Background(), &store.Task{
		ID: "t2", WorldID: "world0", OwnerID: "worker-a", Title: "Task Two", Status: "wip", Priority: 5,
	})
	_ = ms.Create(context.Background(), &store.Task{
		ID: "t3", WorldID: "world0", OwnerID: "worker-b", Title: "Other Agent Task", Status: "todo",
	})

	tool := tools.NewSyscallTaskListTool(tc)
	if tool.Name() != "syscall.task.list" {
		t.Errorf("Name() = %q", tool.Name())
	}

	result, err := tool.Execute(context.Background(), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}
	if !strings.Contains(result.Output, "Task One") {
		t.Errorf("output should contain 'Task One', got: %s", result.Output)
	}
	if !strings.Contains(result.Output, "Task Two") {
		t.Errorf("output should contain 'Task Two', got: %s", result.Output)
	}
	if strings.Contains(result.Output, "Other Agent Task") {
		t.Errorf("output should NOT contain tasks for other agents, got: %s", result.Output)
	}
	if !strings.Contains(result.Output, "Total: 2") {
		t.Errorf("output should show total 2, got: %s", result.Output)
	}
}

func TestSyscallTaskList_FilterByStatus(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("worker-a")

	_ = ms.Create(context.Background(), &store.Task{
		ID: "t1", WorldID: "world0", OwnerID: "worker-a", Title: "Todo Task", Status: "todo",
	})
	_ = ms.Create(context.Background(), &store.Task{
		ID: "t2", WorldID: "world0", OwnerID: "worker-a", Title: "Wip Task", Status: "wip",
	})
	_ = ms.Create(context.Background(), &store.Task{
		ID: "t3", WorldID: "world0", OwnerID: "worker-a", Title: "Done Task", Status: "finished",
	})

	tool := tools.NewSyscallTaskListTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{"status": "todo,wip"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}
	if !strings.Contains(result.Output, "Todo Task") {
		t.Errorf("output should contain 'Todo Task', got: %s", result.Output)
	}
	if !strings.Contains(result.Output, "Wip Task") {
		t.Errorf("output should contain 'Wip Task', got: %s", result.Output)
	}
	if strings.Contains(result.Output, "Done Task") {
		t.Errorf("output should NOT contain finished task, got: %s", result.Output)
	}
	if !strings.Contains(result.Output, "Total: 2") {
		t.Errorf("output should show total 2, got: %s", result.Output)
	}
}

func TestSyscallTaskList_OtherAgent(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("orchestrator")

	_ = ms.Create(context.Background(), &store.Task{
		ID: "t1", WorldID: "world0", OwnerID: "worker-a", Title: "Worker Task", Status: "wip",
	})

	tool := tools.NewSyscallTaskListTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{"owner_id": "worker-a"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "Worker Task") {
		t.Errorf("should list worker-a's tasks, got: %s", result.Output)
	}
}

func TestSyscallTaskList_Empty(t *testing.T) {
	t.Parallel()
	tc, _ := setupTaskContext("lonely-agent")

	tool := tools.NewSyscallTaskListTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "No tasks found") {
		t.Errorf("expected empty message, got: %s", result.Output)
	}
}

// --- syscall.task.get ---

func TestSyscallTaskGet(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("worker-a")

	_ = ms.Create(context.Background(), &store.Task{
		ID: "t1", WorldID: "world0", OwnerID: "worker-a", CreatedBy: "orchestrator",
		Title: "Build API", Description: "Implement the REST API endpoints", Status: "wip", Priority: 3,
	})

	tool := tools.NewSyscallTaskGetTool(tc)
	if tool.Name() != "syscall.task.get" {
		t.Errorf("Name() = %q", tool.Name())
	}

	result, err := tool.Execute(context.Background(), map[string]any{"id": "t1"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}
	if !strings.Contains(result.Output, "Build API") {
		t.Errorf("output should contain title, got: %s", result.Output)
	}
	if !strings.Contains(result.Output, "wip") {
		t.Errorf("output should contain status, got: %s", result.Output)
	}
	if !strings.Contains(result.Output, "worker-a") {
		t.Errorf("output should contain owner, got: %s", result.Output)
	}
	if !strings.Contains(result.Output, "orchestrator") {
		t.Errorf("output should contain created_by, got: %s", result.Output)
	}
	if !strings.Contains(result.Output, "Implement the REST API endpoints") {
		t.Errorf("output should contain description, got: %s", result.Output)
	}
}

func TestSyscallTaskGet_NotFound(t *testing.T) {
	t.Parallel()
	tc, _ := setupTaskContext("agent-a")

	tool := tools.NewSyscallTaskGetTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{"id": "nonexistent"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "not found") {
		t.Errorf("output should say not found, got: %s", result.Output)
	}
}

func TestSyscallTaskGet_MissingID(t *testing.T) {
	t.Parallel()
	tc, _ := setupTaskContext("agent-a")

	tool := tools.NewSyscallTaskGetTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "task id is required") {
		t.Errorf("output = %q", result.Output)
	}
}

func TestSyscallTaskGetSelf(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("worker-a")

	for _, task := range []*store.Task{
		{ID: "own", WorldID: "world0", OwnerID: "worker-a", Title: "Own task", Status: "todo"},
		{ID: "other", WorldID: "world0", OwnerID: "worker-b", Title: "Other task", Status: "todo"},
	} {
		if err := ms.Create(context.Background(), task); err != nil {
			t.Fatal(err)
		}
	}

	tool := tools.NewSyscallTaskGetSelfTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{"id": "own"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 || !strings.Contains(result.Output, "Own task") {
		t.Fatalf("own task result = %+v", result)
	}

	result, err = tool.Execute(context.Background(), map[string]any{"id": "other"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 || !strings.Contains(result.Output, "only get your own tasks") {
		t.Fatalf("other task result = %+v", result)
	}
}

// --- syscall.task.update ---

func TestSyscallTaskUpdate_StatusOnly(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("worker-a")

	_ = ms.Create(context.Background(), &store.Task{
		ID: "t1", WorldID: "world0", OwnerID: "worker-a", Title: "Task", Status: "todo",
	})

	tool := tools.NewSyscallTaskUpdateTool(tc)
	if tool.Name() != "syscall.task.update" {
		t.Errorf("Name() = %q", tool.Name())
	}

	result, err := tool.Execute(context.Background(), map[string]any{"id": "t1", "status": "wip"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}
	if !strings.Contains(result.Output, "wip") {
		t.Errorf("output should mention new status, got: %s", result.Output)
	}

	task, _ := ms.Get(context.Background(), "t1")
	if task.Status != "wip" {
		t.Errorf("status should be wip, got: %q", task.Status)
	}
}

func TestSyscallTaskUpdate_Reassign(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("orchestrator")

	_ = ms.Create(context.Background(), &store.Task{
		ID: "t1", WorldID: "world0", OwnerID: "worker-a", Title: "Task", Status: "todo",
	})

	tool := tools.NewSyscallTaskUpdateTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{
		"id":       "t1",
		"owner_id": "worker-b",
		"status":   "wip",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}

	task, _ := ms.Get(context.Background(), "t1")
	if task.OwnerID != "worker-b" {
		t.Errorf("owner should be worker-b, got: %q", task.OwnerID)
	}
	if task.Status != "wip" {
		t.Errorf("status should be wip, got: %q", task.Status)
	}
}

func TestSyscallTaskUpdate_OwnerOnly(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("orchestrator")

	_ = ms.Create(context.Background(), &store.Task{
		ID: "t1", WorldID: "world0", OwnerID: "worker-a", Title: "Task", Status: "todo",
	})

	tool := tools.NewSyscallTaskUpdateTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{
		"id":       "t1",
		"owner_id": "worker-c",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}

	task, _ := ms.Get(context.Background(), "t1")
	if task.OwnerID != "worker-c" {
		t.Errorf("owner should be worker-c, got: %q", task.OwnerID)
	}
	if task.Status != "todo" {
		t.Errorf("status should remain todo, got: %q", task.Status)
	}
}

func TestSyscallTaskUpdate_InvalidStatus(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("agent-a")

	_ = ms.Create(context.Background(), &store.Task{
		ID: "t1", WorldID: "world0", OwnerID: "agent-a", Title: "Task", Status: "todo",
	})

	tool := tools.NewSyscallTaskUpdateTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{"id": "t1", "status": "invalid"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1 for invalid status, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "invalid status") {
		t.Errorf("output = %q", result.Output)
	}
}

func TestSyscallTaskUpdate_MissingFields(t *testing.T) {
	t.Parallel()
	tc, _ := setupTaskContext("agent-a")

	tool := tools.NewSyscallTaskUpdateTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{"id": "t1"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "provide at least") {
		t.Errorf("output = %q", result.Output)
	}
}

func TestSyscallTaskUpdate_MissingID(t *testing.T) {
	t.Parallel()
	tc, _ := setupTaskContext("agent-a")

	tool := tools.NewSyscallTaskUpdateTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{"status": "wip"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "task id is required") {
		t.Errorf("output = %q", result.Output)
	}
}

func TestSyscallTaskUpdate_NotFound(t *testing.T) {
	t.Parallel()
	tc, _ := setupTaskContext("agent-a")

	tool := tools.NewSyscallTaskUpdateTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{"id": "nonexistent", "status": "wip"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1 for not found, got %d", result.ExitCode)
	}
}

// --- syscall.task.updateself ---

func TestSyscallTaskUpdateSelf_StatusOnly(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("worker-a")

	_ = ms.Create(context.Background(), &store.Task{
		ID: "t1", WorldID: "world0", OwnerID: "worker-a", Title: "My Task", Status: "todo",
	})

	tool := tools.NewSyscallTaskUpdateSelfTool(tc)
	if tool.Name() != "syscall.task.updateself" {
		t.Errorf("Name() = %q", tool.Name())
	}

	result, err := tool.Execute(context.Background(), map[string]any{"id": "t1", "status": "wip"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}
	if !strings.Contains(result.Output, "wip") {
		t.Errorf("output should mention new status, got: %s", result.Output)
	}

	task, _ := ms.Get(context.Background(), "t1")
	if task.Status != "wip" {
		t.Errorf("status should be wip, got: %q", task.Status)
	}
}

func TestSyscallTaskUpdateSelf_OwnershipGuard(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("worker-a")

	_ = ms.Create(context.Background(), &store.Task{
		ID: "t1", WorldID: "world0", OwnerID: "worker-b", Title: "Not My Task", Status: "todo",
	})

	tool := tools.NewSyscallTaskUpdateSelfTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{"id": "t1", "status": "wip"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1 for ownership violation, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "you can only update your own tasks") {
		t.Errorf("output = %q", result.Output)
	}

	task, _ := ms.Get(context.Background(), "t1")
	if task.Status != "todo" {
		t.Errorf("status should remain todo, got: %q", task.Status)
	}
}

func TestSyscallTaskUpdateSelf_InvalidStatus(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("agent-a")

	_ = ms.Create(context.Background(), &store.Task{
		ID: "t1", WorldID: "world0", OwnerID: "agent-a", Title: "Task", Status: "todo",
	})

	tool := tools.NewSyscallTaskUpdateSelfTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{"id": "t1", "status": "invalid"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1 for invalid status, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "invalid status") {
		t.Errorf("output = %q", result.Output)
	}
}

func TestSyscallTaskUpdateSelf_MissingID(t *testing.T) {
	t.Parallel()
	tc, _ := setupTaskContext("agent-a")

	tool := tools.NewSyscallTaskUpdateSelfTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{"status": "wip"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "task id is required") {
		t.Errorf("output = %q", result.Output)
	}
}

func TestSyscallTaskUpdateSelf_NothingToUpdate(t *testing.T) {
	t.Parallel()
	tc, ts := setupTaskContext("agent-a")
	ts.items["t1"] = &store.Task{ID: "t1", OwnerID: "agent-a", Status: "todo"}

	tool := tools.NewSyscallTaskUpdateSelfTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{"id": "t1"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "nothing to update") {
		t.Errorf("output = %q", result.Output)
	}
}

func TestSyscallTaskUpdateSelf_NotFound(t *testing.T) {
	t.Parallel()
	tc, _ := setupTaskContext("agent-a")

	tool := tools.NewSyscallTaskUpdateSelfTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{"id": "nonexistent", "status": "wip"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1 for not found, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "not found") {
		t.Errorf("output = %q", result.Output)
	}
}

// --- Terminal state guards ---

func TestSyscallTaskUpdate_TerminalCancelled(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("agent-a")

	_ = ms.Create(context.Background(), &store.Task{
		ID: "t1", OwnerID: "agent-a", Title: "Task", Status: "cancelled",
	})

	tool := tools.NewSyscallTaskUpdateTool(tc)
	for _, newStatus := range []string{"todo", "wip", "intake", "finished"} {
		result, err := tool.Execute(context.Background(), map[string]any{"id": "t1", "status": newStatus})
		if err != nil {
			t.Fatal(err)
		}
		if result.ExitCode != 1 {
			t.Errorf("transitioning cancelled->%s: expected ExitCode=1, got %d", newStatus, result.ExitCode)
		}
		if !strings.Contains(result.Output, "terminal state") {
			t.Errorf("transitioning cancelled->%s: output = %q", newStatus, result.Output)
		}
	}

	task, _ := ms.Get(context.Background(), "t1")
	if task.Status != "cancelled" {
		t.Errorf("status should remain cancelled, got: %q", task.Status)
	}
}

func TestSyscallTaskUpdate_TerminalFinished(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("agent-a")

	_ = ms.Create(context.Background(), &store.Task{
		ID: "t1", OwnerID: "agent-a", Title: "Task", Status: "finished",
	})

	tool := tools.NewSyscallTaskUpdateTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{"id": "t1", "status": "todo"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "terminal state") {
		t.Errorf("output = %q", result.Output)
	}

	task, _ := ms.Get(context.Background(), "t1")
	if task.Status != "finished" {
		t.Errorf("status should remain finished, got: %q", task.Status)
	}
}

func TestSyscallTaskUpdateSelf_TerminalCancelled(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("agent-a")

	_ = ms.Create(context.Background(), &store.Task{
		ID: "t1", OwnerID: "agent-a", Title: "Task", Status: "cancelled",
	})

	tool := tools.NewSyscallTaskUpdateSelfTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{"id": "t1", "status": "todo"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "terminal state") {
		t.Errorf("output = %q", result.Output)
	}

	task, _ := ms.Get(context.Background(), "t1")
	if task.Status != "cancelled" {
		t.Errorf("status should remain cancelled, got: %q", task.Status)
	}
}

func TestSyscallTaskUpdateSelf_TerminalFinished(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("agent-a")

	_ = ms.Create(context.Background(), &store.Task{
		ID: "t1", OwnerID: "agent-a", Title: "Task", Status: "finished",
	})

	tool := tools.NewSyscallTaskUpdateSelfTool(tc)
	result, err := tool.Execute(context.Background(), map[string]any{"id": "t1", "status": "wip"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1, got %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "terminal state") {
		t.Errorf("output = %q", result.Output)
	}

	task, _ := ms.Get(context.Background(), "t1")
	if task.Status != "finished" {
		t.Errorf("status should remain finished, got: %q", task.Status)
	}
}

// --- Full workflow ---

func TestTaskWorkflow_CreateListUpdateGet(t *testing.T) {
	t.Parallel()
	orchestratorCtx, ms := setupTaskContext("orchestrator")
	workerCtx := &tools.TaskContext{Store: ms, AgentID: "worker-a"}

	createTool := tools.NewSyscallTaskCreateTool(orchestratorCtx)
	result, err := createTool.Execute(context.Background(), map[string]any{
		"title":       "Write blog post",
		"description": "Draft a 500-word blog post about AI agents",
		"owner_id":    "worker-a",
		"priority":    float64(3),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("create failed: %s", result.Output)
	}

	// Worker lists their tasks.
	listTool := tools.NewSyscallTaskListTool(workerCtx)
	result, err = listTool.Execute(context.Background(), map[string]any{"status": "todo"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Output, "Write blog post") {
		t.Fatalf("worker should see the task, got: %s", result.Output)
	}

	// Find the task ID from the store.
	var taskID string
	for id := range ms.items {
		taskID = id
	}

	// Worker claims the task using updateself (self-service).
	updateSelfTool := tools.NewSyscallTaskUpdateSelfTool(workerCtx)
	result, err = updateSelfTool.Execute(context.Background(), map[string]any{"id": taskID, "status": "wip"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("update failed: %s", result.Output)
	}

	// Orchestrator checks progress.
	listTool2 := tools.NewSyscallTaskListTool(orchestratorCtx)
	result, err = listTool2.Execute(context.Background(), map[string]any{"owner_id": "worker-a", "status": "wip"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Output, "Write blog post") {
		t.Fatalf("orchestrator should see WIP task, got: %s", result.Output)
	}

	// Worker finishes using updateself.
	result, err = updateSelfTool.Execute(context.Background(), map[string]any{"id": taskID, "status": "finished"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("finish failed: %s", result.Output)
	}

	// Verify final state.
	getTool := tools.NewSyscallTaskGetTool(workerCtx)
	result, err = getTool.Execute(context.Background(), map[string]any{"id": taskID})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Output, "finished") {
		t.Errorf("final status should be finished, got: %s", result.Output)
	}
}

func TestSyscallTaskCreateSelf_DailyExecutiveSummaryOncePerUTCDay(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("assistant-1")
	tool := tools.NewSyscallTaskCreateSelfTool(tc)

	now := time.Now().UTC()
	ms.putTask(&store.Task{
		ID:          "finished-daily-1",
		OwnerID:     "assistant-1",
		CreatedBy:   "assistant-1",
		Template:    "daily-executive-summary",
		Title:       "Daily Executive Summary",
		Status:      "finished",
		UpdatedAt:   now,
		CreatedAt:   now.Add(-time.Hour),
		Description: "sent",
	})

	res, err := tool.Execute(context.Background(), map[string]any{
		"title":    "Daily Executive Summary",
		"template": "daily-executive-summary",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("expected exit 0, got %d: %s", res.ExitCode, res.Output)
	}
	if !strings.Contains(res.Output, "already completed today") || !strings.Contains(res.Output, "finished-daily-1") {
		t.Fatalf("expected skip message with prior task id, got: %s", res.Output)
	}
	if len(ms.items) != 1 {
		t.Fatalf("expected no new task, store len=%d", len(ms.items))
	}
}

func TestSyscallTaskCreateSelf_DailyExecutiveSummaryAllowsAfterPreviousDay(t *testing.T) {
	t.Parallel()
	tc, ms := setupTaskContext("assistant-2")
	tool := tools.NewSyscallTaskCreateSelfTool(tc)

	yesterday := time.Now().UTC().Add(-26 * time.Hour)
	ms.putTask(&store.Task{
		ID:          "old-daily",
		OwnerID:     "assistant-2",
		CreatedBy:   "assistant-2",
		Template:    "daily-executive-summary",
		Title:       "Daily Executive Summary",
		Status:      "finished",
		UpdatedAt:   yesterday,
		CreatedAt:   yesterday,
		Description: "sent",
	})

	res, err := tool.Execute(context.Background(), map[string]any{
		"title":    "Daily Executive Summary",
		"template": "daily-executive-summary",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("expected exit 0, got %d: %s", res.ExitCode, res.Output)
	}
	if !strings.Contains(res.Output, "Task created for self") {
		t.Fatalf("expected new task, got: %s", res.Output)
	}
	if len(ms.items) != 2 {
		t.Fatalf("expected 2 tasks, got %d", len(ms.items))
	}
}

// --- Tool specs ---

func TestTaskToolSpecs(t *testing.T) {
	t.Parallel()
	tc, _ := setupTaskContext("agent-a")

	specs := []struct {
		name string
		tool tools.Tool
	}{
		{"syscall.task.create", tools.NewSyscallTaskCreateTool(tc)},
		{"syscall.task.list", tools.NewSyscallTaskListTool(tc)},
		{"syscall.task.get", tools.NewSyscallTaskGetTool(tc)},
		{"syscall.task.update", tools.NewSyscallTaskUpdateTool(tc)},
		{"syscall.task.updateself", tools.NewSyscallTaskUpdateSelfTool(tc)},
		{"syscall.task.createself", tools.NewSyscallTaskCreateSelfTool(tc)},
	}

	for _, tt := range specs {
		spec := tt.tool.Spec()
		if spec.Name != tt.name {
			t.Errorf("Spec.Name = %q, want %q", spec.Name, tt.name)
		}
		if spec.Description == "" {
			t.Errorf("%s: Description is empty", tt.name)
		}
		if spec.Parameters == nil {
			t.Errorf("%s: Parameters is nil", tt.name)
		}
	}
}
