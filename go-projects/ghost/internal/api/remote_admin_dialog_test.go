package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/control"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/dialog"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const remoteAdminTestKey = "remote-admin-test-key"

func doJSONRequest(t *testing.T, method, url, key string, body any) *http.Response {
	t.Helper()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("X-Admin-Key", key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestRemoteAdminDialogs_AuthAndIsolation(t *testing.T) {
	cp, baseURL := setupTestServerWithAdminKey(t, remoteAdminTestKey)
	agentDir := filepath.Join(t.TempDir(), "agent-data")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID: "test-agent", Name: "test-agent", Archetype: "test-agent",
		DataDir: agentDir, DialogContext: true,
	})
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	adminURL := baseURL + "/api/admin/agents/test-agent/dialogs"
	for _, key := range []string{"", "wrong"} {
		resp := doJSONRequest(t, http.MethodPost, adminURL, key, map[string]string{"title": "ops"})
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("key %q status = %d, want 401", key, resp.StatusCode)
		}
	}

	resp := doJSONRequest(t, http.MethodPost, adminURL, remoteAdminTestKey, map[string]string{"title": "ops"})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("create status = %d: %s", resp.StatusCode, body)
	}
	var created struct {
		ID     string      `json:"id"`
		Kind   dialog.Kind `json:"kind"`
		Source string      `json:"source"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Kind != dialog.KindRemoteAdmin || created.Source != dialog.SourceRemoteAdmin {
		t.Fatalf("created = %#v", created)
	}

	resp = doJSONRequest(t, http.MethodGet, adminURL, remoteAdminTestKey, nil)
	defer resp.Body.Close()
	var adminList struct {
		Dialogs []struct {
			ID   string      `json:"id"`
			Kind dialog.Kind `json:"kind"`
		} `json:"dialogs"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&adminList); err != nil {
		t.Fatal(err)
	}
	if len(adminList.Dialogs) != 1 || adminList.Dialogs[0].ID != created.ID || adminList.Dialogs[0].Kind != dialog.KindRemoteAdmin {
		t.Fatalf("admin list = %#v", adminList.Dialogs)
	}

	userURL := baseURL + "/api/agents/test-agent/dialogs"
	resp = doJSONRequest(t, http.MethodGet, userURL, remoteAdminTestKey, nil)
	var userList struct {
		Dialogs []json.RawMessage `json:"dialogs"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&userList); err != nil {
		_ = resp.Body.Close()
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if len(userList.Dialogs) != 0 {
		t.Fatalf("normal list leaked remote-admin dialog: %s", userList.Dialogs[0])
	}

	resp = doJSONRequest(t, http.MethodPost, userURL, remoteAdminTestKey, map[string]string{"title": "user"})
	var userCreated struct {
		ID   string      `json:"id"`
		Kind dialog.Kind `json:"kind"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&userCreated); err != nil {
		_ = resp.Body.Close()
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || userCreated.Kind != dialog.KindUser {
		t.Fatalf("normal create = status %d body %#v", resp.StatusCode, userCreated)
	}

	resp = doJSONRequest(t, http.MethodPost, adminURL+"/"+userCreated.ID+"/message", remoteAdminTestKey, map[string]string{"content": "do not run"})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("remote-admin message accepted user dialog: %d", resp.StatusCode)
	}
	resp = doJSONRequest(t, http.MethodPost, adminURL+"/"+created.ID+"/message", remoteAdminTestKey, map[string]string{"content": ""})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty remote-admin message status = %d, want 400", resp.StatusCode)
	}

	checks := []struct {
		method string
		body   any
	}{
		{http.MethodGet, nil},
		{http.MethodPatch, map[string]string{"title": "leak"}},
		{http.MethodDelete, nil},
	}
	for _, check := range checks {
		resp = doJSONRequest(t, check.method, userURL+"/"+created.ID, remoteAdminTestKey, check.body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("normal %s remote-admin status = %d, want 404", check.method, resp.StatusCode)
		}
	}

	resp = doJSONRequest(t, http.MethodGet, adminURL+"/"+created.ID, remoteAdminTestKey, nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin get after normal operations = %d", resp.StatusCode)
	}
}

func TestRemoteAdminDialogs_ExpiredDialogCannotBeMessaged(t *testing.T) {
	cp, baseURL := setupTestServerWithAdminKey(t, remoteAdminTestKey)
	agentDir := filepath.Join(t.TempDir(), "agent-data")
	_, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID: "test-agent", Name: "test-agent", Archetype: "test-agent",
		DataDir: agentDir, DialogContext: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ix := cp.DialogIndex("test-agent")
	now := time.Now()
	entry, err := ix.Create(dialog.Entry{
		ID: "expired-admin", Kind: dialog.KindRemoteAdmin, Source: dialog.SourceRemoteAdmin,
		CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(-time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	resp := doJSONRequest(t, http.MethodPost, baseURL+"/api/admin/agents/test-agent/dialogs/"+entry.ID+"/message", remoteAdminTestKey, map[string]string{"content": "revive"})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}

func TestRemoteDialDialogs_AuthListCreateAndIsolation(t *testing.T) {
	cp, baseURL := setupTestServerWithAdminKey(t, remoteAdminTestKey)
	agentDir := filepath.Join(t.TempDir(), "agent-data")
	_, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID: "test-agent", Name: "test-agent", Archetype: "test-agent",
		DataDir: agentDir, DialogContext: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ix := cp.DialogIndex("test-agent")
	now := time.Now()
	for _, entry := range []dialog.Entry{
		{ID: "user-history", Kind: dialog.KindUser, Source: dialog.SourceWS, Title: "User history", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour), TurnCount: 2},
		{ID: "admin-history", Kind: dialog.KindRemoteAdmin, Source: dialog.SourceRemoteAdmin, Title: "Admin history", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-2 * time.Minute), ExpiresAt: now.Add(time.Hour), TurnCount: 1},
		{ID: "empty-user", Kind: dialog.KindUser, Source: dialog.SourceWS, Title: "Empty", CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour)},
		{ID: "expired-user", Kind: dialog.KindUser, Source: dialog.SourceWS, Title: "Expired", CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(-time.Minute), TurnCount: 1},
	} {
		if _, err := ix.Create(entry); err != nil {
			t.Fatal(err)
		}
	}

	remoteDialURL := baseURL + "/api/admin/agents/test-agent/remote-dial/dialogs"
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		resp := doJSONRequest(t, method, remoteDialURL, "", nil)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("unauthorized %s status = %d", method, resp.StatusCode)
		}
	}

	resp := doJSONRequest(t, http.MethodGet, remoteDialURL, remoteAdminTestKey, nil)
	var listed struct {
		Dialogs []struct {
			ID   string      `json:"id"`
			Kind dialog.Kind `json:"kind"`
		} `json:"dialogs"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&listed); err != nil {
		_ = resp.Body.Close()
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(listed.Dialogs) != 2 {
		t.Fatalf("list status %d dialogs %#v", resp.StatusCode, listed.Dialogs)
	}
	if listed.Dialogs[0].ID != "user-history" || listed.Dialogs[0].Kind != dialog.KindUser || listed.Dialogs[1].ID != "admin-history" {
		t.Fatalf("listed dialogs = %#v", listed.Dialogs)
	}

	resp = doJSONRequest(t, http.MethodPost, remoteDialURL, remoteAdminTestKey, map[string]string{"title": "ignored"})
	var created struct {
		ID     string      `json:"id"`
		Kind   dialog.Kind `json:"kind"`
		Source string      `json:"source"`
		Title  string      `json:"title"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		_ = resp.Body.Close()
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || created.ID == "" || created.Kind != dialog.KindRemoteAdmin || created.Source != dialog.SourceRemoteAdmin || created.Title != "Remote Dial" {
		t.Fatalf("created status %d body %#v", resp.StatusCode, created)
	}

	resp = doJSONRequest(t, http.MethodPost, remoteDialURL+"/user-history/messages", remoteAdminTestKey, map[string]string{"content": "do not run"})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("user history accepted send: %d", resp.StatusCode)
	}
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		resp = doJSONRequest(t, method, remoteDialURL+"/user-history", remoteAdminTestKey, nil)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("history %s status = %d, want 405", method, resp.StatusCode)
		}
	}
}

func TestRemoteDialDialogs_ReadStructuredHistory(t *testing.T) {
	turns := map[string]string{
		"turn-0001.md": dialog.FormatTurnMarkdown(1, time.Date(2026, 8, 15, 1, 2, 3, 0, time.UTC), "user one\nline two", "assistant one"),
		"turn-0002.md": "corrupt",
		"turn-0003.md": dialog.FormatTurnMarkdown(99, time.Date(2026, 8, 15, 2, 3, 4, 0, time.UTC), "wrong turn", "skip me"),
	}
	vault := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/collections"):
			_ = json.NewEncoder(w).Encode(map[string]any{"collections": []map[string]any{{"ID": "dialog-collection", "Name": dialog.CollectionName}}})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/paths/"):
			for name, body := range turns {
				if strings.HasSuffix(r.URL.Path, "/"+name) {
					_, _ = io.WriteString(w, body)
					return
				}
			}
			http.NotFound(w, r)
		default:
			t.Fatalf("unexpected Vault request: %s %s", r.Method, r.URL.Path)
		}
	}))
	t.Cleanup(vault.Close)
	t.Setenv("REMOTE_DIAL_TEST_VAULT_KEY", "vault-key")
	cp, baseURL := setupTestServerWithConfig(t, remoteAdminTestKey, func(cfg *control.Config) {
		cfg.Vault = &config.WorldCfgVault{Endpoint: vault.URL + "/v1", TenantID: "tenant", APIKeyEnv: "REMOTE_DIAL_TEST_VAULT_KEY"}
	})
	agentDir := filepath.Join(t.TempDir(), "agent-data")
	_, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID: "test-agent", Name: "test-agent", Archetype: "test-agent", DataDir: agentDir, DialogContext: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = cp.CreateAgent(context.Background(), types.AgentConfig{
		ID: "another-agent", Name: "another-agent", Archetype: "test-agent", DataDir: filepath.Join(t.TempDir(), "another-agent-data"), DialogContext: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, entry := range []dialog.Entry{
		{ID: "history", Kind: dialog.KindUser, Source: dialog.SourceWS, Title: "History", CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour), TurnCount: 4},
		{ID: "other-agent-dialog", Kind: dialog.KindUser, Source: dialog.SourceWS, CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour), TurnCount: 1},
	} {
		if _, err := cp.DialogIndex("test-agent").Create(entry); err != nil {
			t.Fatal(err)
		}
	}

	url := baseURL + "/api/admin/agents/test-agent/remote-dial/dialogs/history"
	resp := doJSONRequest(t, http.MethodGet, url, remoteAdminTestKey, nil)
	var got struct {
		Dialog struct {
			ID   string      `json:"id"`
			Kind dialog.Kind `json:"kind"`
		} `json:"dialog"`
		Turns []dialog.PersistedTurn `json:"turns"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		_ = resp.Body.Close()
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || got.Dialog.ID != "history" || got.Dialog.Kind != dialog.KindUser {
		t.Fatalf("status %d dialog %#v", resp.StatusCode, got.Dialog)
	}
	if len(got.Turns) != 1 || got.Turns[0].Turn != 1 || got.Turns[0].User != "user one\nline two" || got.Turns[0].Assistant != "assistant one" {
		t.Fatalf("turns = %#v", got.Turns)
	}

	for _, id := range []string{"missing", "other-agent-dialog"} {
		targetAgent := "test-agent"
		if id == "other-agent-dialog" {
			targetAgent = "another-agent"
		}
		resp = doJSONRequest(t, http.MethodGet, baseURL+"/api/admin/agents/"+targetAgent+"/remote-dial/dialogs/"+id, remoteAdminTestKey, nil)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("read %s through %s status = %d", id, targetAgent, resp.StatusCode)
		}
	}
}

func TestRemoteAdminDialogs_RequireConfiguredAdminKey(t *testing.T) {
	cp, baseURL := setupTestServer(t)
	agentDir := filepath.Join(t.TempDir(), "agent-data")
	_, err := cp.CreateAgent(context.Background(), types.AgentConfig{
		ID: "test-agent", Name: "test-agent", Archetype: "test-agent",
		DataDir: agentDir, DialogContext: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	resp := doJSONRequest(t, http.MethodPost, baseURL+"/api/admin/agents/test-agent/dialogs", "anything", map[string]string{"title": "ops"})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, want 401: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
}
