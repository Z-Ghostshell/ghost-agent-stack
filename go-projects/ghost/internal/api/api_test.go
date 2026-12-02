package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/api"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/control"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func setupTestServer(t *testing.T) (*control.Plane, string) {
	return setupTestServerWithAdminKey(t, "")
}

func setupTestServerWithAdminKey(t *testing.T, adminKey string) (*control.Plane, string) {
	return setupTestServerWithConfig(t, adminKey, nil)
}

func setupTestServerWithConfig(t *testing.T, adminKey string, configure func(*control.Config)) (*control.Plane, string) {
	t.Helper()

	root := t.TempDir()
	agentDir := filepath.Join(root, "architect", "agents", "test-agent")
	worldDir := filepath.Join(root, "architect", "worlds", "test-world")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(agentDir, "agent.md"), []byte("## Provider\n\nprovider: gemini\n"), 0o644)
	_ = os.WriteFile(filepath.Join(agentDir, "config.md"), []byte("provider: gemini\ndialog_context: true\n"), 0o644)
	if err := os.MkdirAll(worldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(worldDir, "world.md"), []byte("# Test World\n"), 0o644)

	ctx, cancel := context.WithCancel(context.Background())

	config := control.Config{
		DataDir:   filepath.Join(root, "data"),
		AgentsDir: filepath.Join(root, "architect", "agents"),
		WorldsDir: filepath.Join(root, "architect", "worlds"),
		World:     "test-world",
	}
	if configure != nil {
		configure(&config)
	}
	cp, err := control.New(ctx, config)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if err := cp.BootWorld(); err != nil {
		cancel()
		t.Fatal(err)
	}
	cp.MarkWorldRuntimeAfterBoot("", "test-world")

	port := freePort(t)
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	var adminConfig *api.AdminGatewayConfig
	if adminKey != "" {
		adminConfig = &api.AdminGatewayConfig{APIKey: adminKey}
	}
	srv := api.NewServer(addr, cp, 5*time.Second, nil, adminConfig)

	go func() { _ = srv.Run(ctx) }()

	// Wait for the server to be ready.
	baseURL := "http://" + addr
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if resp, err := http.Get(baseURL + "/healthz"); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}

	t.Cleanup(func() {
		cp.Shutdown(ctx)
		cancel()
	})

	return cp, baseURL
}

func setupSessionTestServer(t *testing.T, adminKey string) (*control.Plane, string) {
	t.Helper()

	root := t.TempDir()
	agentDir := filepath.Join(root, "architect", "agents", "test-agent")
	worldDir := filepath.Join(root, "architect", "worlds", "test-world")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(agentDir, "agent.md"), []byte("## Provider\n\nprovider: gemini\n"), 0o644)
	_ = os.WriteFile(filepath.Join(agentDir, "config.md"), []byte("provider: gemini\ndialog_context: true\n"), 0o644)
	if err := os.MkdirAll(worldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(worldDir, "world.md"), []byte("# Test World\n"), 0o644)

	ctx, cancel := context.WithCancel(context.Background())
	cp, err := control.New(ctx, control.Config{
		DataDir:   filepath.Join(root, "data"),
		AgentsDir: filepath.Join(root, "architect", "agents"),
		WorldsDir: filepath.Join(root, "architect", "worlds"),
		World:     "test-world",
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if err := cp.BootWorld(); err != nil {
		cancel()
		t.Fatal(err)
	}
	cp.MarkWorldRuntimeAfterBoot("", "test-world")
	if _, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID: "test-agent", Name: "test-agent", Archetype: "test-agent",
	}); err != nil {
		cancel()
		t.Fatalf("CreateAgent: %v", err)
	}

	port := freePort(t)
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	srv := api.NewServer(addr, cp, 5*time.Second, &api.SessionConfig{
		Secret: "test-session-secret",
		TTL:    time.Hour,
	}, &api.AdminGatewayConfig{APIKey: adminKey})
	go func() { _ = srv.Run(ctx) }()

	baseURL := "http://" + addr
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if resp, err := http.Get(baseURL + "/healthz"); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}

	t.Cleanup(func() {
		cp.Shutdown(ctx)
		cancel()
	})
	return cp, baseURL
}

func postSession(t *testing.T, baseURL, adminKey string, ownerHeaders ...string) (*http.Response, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, baseURL+"/api/sessions", strings.NewReader(`{"agent_id":"test-agent"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if adminKey != "" {
		req.Header.Set("X-Admin-Key", adminKey)
	}
	for _, owner := range ownerHeaders {
		req.Header[http.CanonicalHeaderKey("X-Ghost-Session-ID")] = append(
			req.Header[http.CanonicalHeaderKey("X-Ghost-Session-ID")], owner,
		)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST session: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode session response: %v", err)
	}
	return resp, body
}

func TestCreateSessionTrustedOwnerIdentity(t *testing.T) {
	t.Parallel()
	const adminKey = "test-admin-key"
	_, baseURL := setupSessionTestServer(t, adminKey)

	t.Run("valid admin identity accepted", func(t *testing.T) {
		resp, body := postSession(t, baseURL, adminKey, "owner-session-123")
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("status = %d, want 201; body = %#v", resp.StatusCode, body)
		}
		if got := body["session_id"]; got != "owner-session-123" {
			t.Errorf("session_id = %#v, want owner-session-123", got)
		}
		if token, _ := body["token"].(string); token == "" {
			t.Error("token is empty")
		}
	})

	t.Run("unauthenticated identity rejected", func(t *testing.T) {
		resp, body := postSession(t, baseURL, "", "owner-session-123")
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("status = %d, want 403; body = %#v", resp.StatusCode, body)
		}
		if got := body["error"]; got != "trusted session identity required" {
			t.Errorf("error = %#v, want trusted identity error", got)
		}
	})

	t.Run("direct client gets generated identity", func(t *testing.T) {
		resp, body := postSession(t, baseURL, "")
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("status = %d, want 201; body = %#v", resp.StatusCode, body)
		}
		sessionID, _ := body["session_id"].(string)
		if sessionID == "" || sessionID == "owner-session-123" {
			t.Errorf("session_id = %q, want a generated identity", sessionID)
		}
	})

	for _, tt := range []struct {
		name    string
		headers []string
	}{
		{name: "duplicate", headers: []string{"owner-one", "owner-two"}},
		{name: "empty", headers: []string{""}},
		{name: "too long", headers: []string{strings.Repeat("x", 257)}},
	} {
		t.Run(tt.name+" identity rejected", func(t *testing.T) {
			resp, body := postSession(t, baseURL, adminKey, tt.headers...)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body = %#v", resp.StatusCode, body)
			}
			if got := body["error"]; got != "invalid session identity" {
				t.Errorf("error = %#v, want invalid identity error", got)
			}
		})
	}
}

func postCancelRun(t *testing.T, baseURL, agentID, runID, body string) (*http.Response, map[string]string) {
	t.Helper()
	resp, err := http.Post(
		baseURL+"/api/agents/"+agentID+"/runs/"+runID+"/cancel",
		"application/json",
		strings.NewReader(body),
	)
	if err != nil {
		t.Fatalf("POST cancel run: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	var responseBody map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&responseBody); err != nil {
		t.Fatalf("decode cancel response: %v", err)
	}
	return resp, responseBody
}

const testRunID = "11111111-1111-4111-8111-111111111111"

func TestCancelAgentRunEndpoint_NotActive(t *testing.T) {
	t.Parallel()
	cp, baseURL := setupTestServer(t)
	if _, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID: "test-agent", Name: "test-agent", Archetype: "test-agent",
	}); err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	resp, body := postCancelRun(t, baseURL, "test-agent", testRunID, `{"dialog_id":"dialog-1"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	want := map[string]string{
		"status": "not_active", "agent_id": "test-agent", "run_id": testRunID, "dialog_id": "dialog-1",
	}
	for key, value := range want {
		if body[key] != value {
			t.Errorf("response[%q] = %q, want %q", key, body[key], value)
		}
	}
}

func TestCancelAgentRunEndpoint_ValidatesRunID(t *testing.T) {
	t.Parallel()
	_, baseURL := setupTestServer(t)

	resp, body := postCancelRun(t, baseURL, "missing", "not-a-uuid", `{"dialog_id":"dialog-1"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	if body["error"] != "run_id must be a UUID" {
		t.Errorf("error = %q, want UUID validation error", body["error"])
	}
}

func TestCancelAgentRunEndpoint_AgentNotFound(t *testing.T) {
	t.Parallel()
	_, baseURL := setupTestServer(t)

	resp, body := postCancelRun(t, baseURL, "missing", testRunID, `{"dialog_id":"dialog-1"}`)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
	if body["error"] != "agent not found" {
		t.Errorf("error = %q, want agent not found", body["error"])
	}
}

func TestCancelAgentRunEndpoint_ValidatesBody(t *testing.T) {
	t.Parallel()
	_, baseURL := setupTestServer(t)

	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "malformed", body: `{`, want: "invalid request body"},
		{name: "missing dialog id", body: `{}`, want: "dialog_id is required"},
		{name: "blank dialog id", body: `{"dialog_id":"  "}`, want: "dialog_id is required"},
		{name: "unknown field", body: `{"dialog_id":"dialog-1","extra":true}`, want: "invalid request body"},
		{name: "trailing object", body: `{"dialog_id":"dialog-1"}{}`, want: "one JSON object"},
		{name: "oversized dialog id", body: `{"dialog_id":"` + strings.Repeat("x", 257) + `"}`, want: "dialog_id is too long"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := postCancelRun(t, baseURL, "missing", testRunID, tt.body)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", resp.StatusCode)
			}
			if !strings.Contains(body["error"], tt.want) {
				t.Errorf("error = %q, want it to contain %q", body["error"], tt.want)
			}
		})
	}
}

func TestIdleEndpoint_Success(t *testing.T) {
	t.Parallel()
	cp, baseURL := setupTestServer(t)

	_, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID:        "test-agent",
		Name:      "test-agent",
		Archetype: "test-agent",
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	resp, err := http.Post(baseURL+"/api/agents/test-agent/idle", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("POST idle: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if status, _ := body["status"].(string); status != "idle" {
		t.Errorf("response status = %q, want idle", status)
	}
}

func TestIdleEndpoint_NotFound(t *testing.T) {
	t.Parallel()
	_, baseURL := setupTestServer(t)

	resp, err := http.Post(baseURL+"/api/agents/nonexistent/idle", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("POST idle: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}

func TestGetAgent_StoppedDoesNotRestore(t *testing.T) {
	t.Parallel()
	st := newAPIMemAgentStore()
	cp, baseURL := setupTestServerWithConfig(t, "", func(cfg *control.Config) {
		cfg.AgentStore = st
	})
	ctx := context.Background()
	if _, err := cp.CreateAgent(ctx, types.AgentConfig{ID: "test-agent", Name: "test-agent"}); err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	if err := st.Create(ctx, &store.Agent{
		ID:        "test-agent",
		Name:      "test-agent",
		Archetype: "test-agent",
		Kind:      string(types.AgentKindDynamic),
		Status:    string(types.AgentStatusRunning),
	}); err != nil {
		t.Fatal(err)
	}
	if err := cp.StopAgent("test-agent"); err != nil {
		t.Fatalf("StopAgent: %v", err)
	}

	resp, err := http.Get(baseURL + "/api/agents/test-agent")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET status = %d, want 200", resp.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if status, _ := body["status"].(string); status != "stopped" {
		t.Fatalf("GET body status = %q, want stopped", status)
	}
	if _, ok := cp.GetAgent("test-agent"); ok {
		t.Fatal("GET revived the stopped agent into memory")
	}

	listResp, err := http.Get(baseURL + "/api/agents")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listResp.Body.Close() }()
	var listed []map[string]any
	if err := json.NewDecoder(listResp.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	for _, a := range listed {
		if a["id"] == "test-agent" {
			t.Fatal("list included stopped agent")
		}
	}
}

type apiMemAgentStore struct {
	mu   sync.Mutex
	byID map[string]*store.Agent
}

func newAPIMemAgentStore() *apiMemAgentStore {
	return &apiMemAgentStore{byID: map[string]*store.Agent{}}
}

func (m *apiMemAgentStore) Create(_ context.Context, agent *store.Agent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *agent
	m.byID[agent.ID] = &cp
	return nil
}

func (m *apiMemAgentStore) Get(_ context.Context, id string) (*store.Agent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := m.byID[id]
	if rec == nil {
		return nil, nil
	}
	cp := *rec
	return &cp, nil
}

func (m *apiMemAgentStore) Update(_ context.Context, agent *store.Agent) error {
	return m.Create(context.Background(), agent)
}

func (m *apiMemAgentStore) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.byID, id)
	return nil
}

func (m *apiMemAgentStore) List(_ context.Context, filter store.AgentFilter) ([]*store.Agent, error) {
	return nil, nil
}

func (m *apiMemAgentStore) UpdateStatus(_ context.Context, id string, status string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := m.byID[id]
	if rec == nil {
		return os.ErrNotExist
	}
	rec.Status = status
	return nil
}

func (m *apiMemAgentStore) Touch(_ context.Context, id string) error     { return nil }
func (m *apiMemAgentStore) CleanData(_ context.Context, id string) error { return nil }
