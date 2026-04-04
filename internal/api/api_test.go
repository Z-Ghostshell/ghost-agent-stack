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
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost/internal/api"
	"github.com/Z-Ghostshell/ghost/internal/control"
	"github.com/Z-Ghostshell/ghost/pkg/types"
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
	t.Helper()

	root := t.TempDir()
	agentDir := filepath.Join(root, "architect", "agents", "test-agent")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(agentDir, "agent.md"), []byte("## Provider\n\nprovider: gemini\n"), 0o644)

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

	port := freePort(t)
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	srv := api.NewServer(addr, cp, 5*time.Second, nil, nil)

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
