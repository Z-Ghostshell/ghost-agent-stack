package api_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestDialogMode_CreateAndPatch(t *testing.T) {
	cp, baseURL := setupTestServer(t)
	agentDir := filepath.Join(t.TempDir(), "agent-data")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID: "test-agent", Name: "test-agent", Archetype: "test-agent",
		DataDir: agentDir, DialogContext: true,
	}); err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	createURL := baseURL + "/api/agents/test-agent/dialogs"
	resp := doJSONRequest(t, http.MethodPost, createURL, "", map[string]string{
		"title": "plain",
		"mode":  "chat",
	})
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d: %s", resp.StatusCode, body)
	}
	var created struct {
		ID   string `json:"id"`
		Mode string `json:"mode"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	if created.Mode != "chat" || created.ID == "" {
		t.Fatalf("created = %+v", created)
	}

	patchURL := createURL + "/" + created.ID
	resp = doJSONRequest(t, http.MethodPatch, patchURL, "", map[string]string{"mode": "note"})
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch mode status = %d: %s", resp.StatusCode, body)
	}
	var patched struct {
		Mode string `json:"mode"`
	}
	if err := json.Unmarshal(body, &patched); err != nil {
		t.Fatal(err)
	}
	if patched.Mode != "note" {
		t.Fatalf("patched mode = %q", patched.Mode)
	}

	ix := cp.DialogIndex("test-agent")
	if ix == nil {
		t.Fatal("dialog index missing")
	}
	if _, err := ix.BumpTurn(created.ID, "hello", time.Now()); err != nil {
		t.Fatal(err)
	}
	resp = doJSONRequest(t, http.MethodPatch, patchURL, "", map[string]string{"mode": "chat"})
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("locked patch status = %d: %s", resp.StatusCode, body)
	}

	resp = doJSONRequest(t, http.MethodPost, createURL, "", map[string]string{"mode": "agent"})
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid mode status = %d: %s", resp.StatusCode, body)
	}

	resp = doJSONRequest(t, http.MethodPost, createURL, "", map[string]string{})
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("default create status = %d: %s", resp.StatusCode, body)
	}
	var fallback struct {
		Mode string `json:"mode"`
	}
	if err := json.Unmarshal(body, &fallback); err != nil {
		t.Fatal(err)
	}
	if fallback.Mode != "note" {
		t.Fatalf("default mode = %q", fallback.Mode)
	}
}
