package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/control"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/passwordbook"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

func apiReferenceURI(t *testing.T) string {
	t.Helper()
	uri, err := (passwordbook.Reference{Version: 1, AgentID: "a", Book: strings.Repeat("a", 64), EntryVersion: strings.Repeat("b", 64), Field: "secret", Path: "entries/test"}).URI()
	if err != nil {
		t.Fatal(err)
	}
	return uri
}

func assertReferenceNoStore(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Pragma") != "no-cache" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unsafe reference response headers: %v", w.Header())
	}
}

func TestPasswordReferenceStrictBody(t *testing.T) {
	uri := apiReferenceURI(t)
	body := `{"reference":"` + uri + `"}`
	for _, valid := range []string{body, " \n" + body + "\t", strings.ReplaceAll(body, "/", `\/`)} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(valid))
		got, ok := decodePasswordReference(w, r)
		if !ok || got != uri {
			t.Fatal("valid reference JSON rejected")
		}
		assertReferenceNoStore(t, w)
	}
	for _, invalid := range []string{
		"", "null", "[]", "{}", `{"reference":null}`, `{"reference":1}`, `{"reference":{}}`,
		`{"reference":"CANARY"}`, `{"Reference":"` + uri + `"}`, `{"reference":"` + uri + `","reference":"` + uri + `"}`,
		`{"reference":"` + uri + `","path":"CANARY"}`, `{"path":"CANARY","reference":"` + uri + `"}`,
		body + `{}`, body + `null`, body + ` CANARY`, body[:len(body)-1],
		strings.Replace(body, "%2F", "%2f", 1), `{"reference":"` + strings.Repeat("CANARY", 10000) + `"}`,
	} {
		w := httptest.NewRecorder()
		if got, ok := decodePasswordReference(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(invalid))); ok || got != "" || w.Code != http.StatusBadRequest {
			t.Fatal("invalid reference body accepted")
		}
		assertReferenceNoStore(t, w)
		if strings.Contains(w.Body.String(), "CANARY") || strings.Contains(w.Body.String(), uri) {
			t.Fatal("reference body echoed in error")
		}
	}
	w := httptest.NewRecorder()
	if _, ok := decodePasswordReference(w, httptest.NewRequest(http.MethodGet, "/", nil)); ok || w.Code != http.StatusMethodNotAllowed {
		t.Fatal("reference decoder accepted GET")
	}
	assertReferenceNoStore(t, w)
}

func TestPasswordReferenceRouteAuthAndCapability(t *testing.T) {
	const endpoint = "/api/agents/a/password/v2/reveal-reference"
	v, key, claims := humanAssertionFixture(t)
	s := NewServer(":0", nil, time.Second, nil, &AdminGatewayConfig{APIKey: "admin-fixture"})
	s.passwordHuman = v
	// Invalid input reaches the real handler without needing a control plane.
	// This distinguishes registered/authenticated routing from a dummy handler.
	body := `{"reference":"CANARY-invalid-reference"}`
	claims.Path = endpoint
	hash := sha256.Sum256([]byte(body))
	claims.BodyHash = hex.EncodeToString(hash[:])
	request := func(method, path, admin, assertion, payload string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(payload))
		r.Header.Set("X-Admin-Key", admin)
		r.Header.Set(passwordHumanHeader, assertion)
		w := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(w, r)
		assertReferenceNoStore(t, w)
		if strings.Contains(w.Body.String(), "CANARY") {
			t.Fatal("reference auth error echoed caller input")
		}
		return w
	}
	if w := request("POST", endpoint, "", "", body); w.Code != 401 {
		t.Fatalf("missing admin status %d", w.Code)
	}
	if w := request("POST", endpoint, "admin-fixture", "", body); w.Code != 403 {
		t.Fatalf("admin bypassed human proof: %d", w.Code)
	}
	assertion := signHumanFixture(t, key, claims)
	if w := request("POST", endpoint, "admin-fixture", assertion, body+" "); w.Code != 403 {
		t.Fatal("human proof not bound to body")
	}
	if w := request("POST", endpoint, "admin-fixture", assertion, body); w.Code != 400 {
		t.Fatalf("signed request did not reach strict handler: %d", w.Code)
	}
	if w := request("POST", endpoint, "admin-fixture", assertion, body); w.Code != 403 {
		t.Fatal("human assertion replay accepted")
	}
	if w := request("GET", endpoint, "admin-fixture", "", ""); w.Code != 405 {
		t.Fatal("reference endpoint accepted GET")
	}
	if w := request("POST", "/api/agents/a/password/reveal-reference", "admin-fixture", "", body); w.Code != 404 {
		t.Fatal("unversioned reference endpoint exists")
	}
	for _, ready := range []bool{true, false} {
		if !ready {
			s.passwordHuman = nil
		}
		w := request("GET", "/api/agents/a/password/v2/capabilities", "admin-fixture", "", "")
		var capabilities map[string]any
		if json.Unmarshal(w.Body.Bytes(), &capabilities) != nil || capabilities["reference_reveal"] != ready || capabilities["field_reveal"] != ready || capabilities["version"] != float64(2) {
			t.Fatal("reference capability missing or not fail-closed")
		}
	}
	if w := request("POST", endpoint, "admin-fixture", assertion, body); w.Code != 426 {
		t.Fatal("missing verifier did not fail closed")
	}
}

func TestPasswordReferenceHTTPRevealIntegration(t *testing.T) {
	const path = "entries/http-test"
	const canary = "reference-http-secret-CANARY"
	dek := passwordbook.DEK(make([]byte, 32))
	defer vaultcrypto.Zero(dek)
	entry, err := passwordbook.BuildEntry(passwordbook.EntryInput{Name: "Example", Account: "a@example.invalid", Secret: canary, TOTP: "unrelated-totp-CANARY"}, dek, "dek", path, time.Now(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	collection := "physical-book"
	vault := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/collections"):
			_ = json.NewEncoder(w).Encode(map[string]any{"collections": []any{map[string]string{"id": collection, "name": "Password"}}})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/paths/"+path):
			_ = json.NewEncoder(w).Encode(entry)
		default:
			http.Error(w, "upstream-CANARY", http.StatusNotFound)
		}
	}))
	defer vault.Close()
	root := t.TempDir()
	agents, worlds := filepath.Join(root, "agents"), filepath.Join(root, "worlds")
	for _, dir := range []string{filepath.Join(agents, "test-agent"), filepath.Join(worlds, "test-world")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range map[string]string{
		filepath.Join(agents, "test-agent", "agent.md"):  "# Test agent\n",
		filepath.Join(agents, "test-agent", "config.md"): "provider: gemini\ndialog_context: true\n",
		filepath.Join(worlds, "test-world", "world.md"):  "# Test world\n",
	} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GHOST_REFERENCE_TEST_KEY", "vault-key-CANARY")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cp, err := control.New(ctx, control.Config{
		DataDir: filepath.Join(root, "data"), AgentsDir: agents, WorldsDir: worlds, World: "test-world",
		Vault: &config.WorldCfgVault{Endpoint: vault.URL, TenantID: "tenant-CANARY", APIKeyEnv: "GHOST_REFERENCE_TEST_KEY"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cp.Shutdown(ctx)
	if err := cp.BootWorld(); err != nil {
		t.Fatal(err)
	}
	cp.MarkWorldRuntimeAfterBoot("", "test-world")
	if _, err := cp.CreateAgent(ctx, types.AgentConfig{ID: "a", Name: "a", Archetype: "test-agent"}); err != nil {
		t.Fatal(err)
	}
	svc := cp.PasswordService("a")
	if svc == nil {
		t.Fatal("missing fixture service binding")
	}
	issued, err := svc.GetWithReferences(ctx, path)
	if err != nil || len(issued.References) != 1 {
		t.Fatalf("issue HTTP reference: %v", err)
	}
	uri := issued.References[0].Reference
	v, signingKey, claims := humanAssertionFixture(t)
	claims.Path = "/api/agents/a/password/v2/reveal-reference"
	s := NewServer(":0", cp, time.Second, nil, &AdminGatewayConfig{APIKey: "admin-fixture"})
	s.passwordHuman = v
	nonce := 0
	request := func(reference string, status int) *httptest.ResponseRecorder {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"reference": reference})
		hash := sha256.Sum256(body)
		claims.BodyHash = hex.EncodeToString(hash[:])
		nonce++
		claims.Nonce = fmt.Sprintf("%032x", nonce)
		r := httptest.NewRequest(http.MethodPost, claims.Path, strings.NewReader(string(body)))
		r.Header.Set("X-Admin-Key", "admin-fixture")
		r.Header.Set(passwordHumanHeader, signHumanFixture(t, signingKey, claims))
		w := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(w, r)
		assertReferenceNoStore(t, w)
		if w.Code != status {
			t.Fatalf("HTTP reference status %d, want %d", w.Code, status)
		}
		if status != http.StatusOK && strings.Contains(w.Body.String(), "CANARY") {
			t.Fatal("HTTP reference error leaked secret material")
		}
		return w
	}
	request(uri, http.StatusLocked)
	k := passwordbook.Key{AgentID: "a", TenantID: "tenant-CANARY", CollectionID: collection, PrincipalID: claims.Subject, SessionID: claims.SessionID}
	cp.PasswordSessions().Unlock(k, map[string]passwordbook.DEK{"dek": append(passwordbook.DEK(nil), dek...)}, "dek")
	w := request(uri, http.StatusOK)
	var value map[string]string
	if json.Unmarshal(w.Body.Bytes(), &value) != nil || len(value) != 4 || value["reference"] != uri || value["path"] != path || value["field"] != "secret" || value["value"] != canary {
		t.Fatal("HTTP response was not the exact requested field")
	}
	claims.SessionID = "different-session"
	request(uri, http.StatusLocked)
	claims.SessionID = k.SessionID
	mu.Lock()
	entry.Name += " changed"
	mu.Unlock()
	request(uri, http.StatusConflict)
	mu.Lock()
	collection = "recreated-physical-book"
	mu.Unlock()
	request(uri, http.StatusConflict)
	cp.RevokePasswordAccess("a")
}

func TestPasswordReferenceErrorsSafe(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{
		{passwordbook.ErrInvalidReference, 400}, {passwordbook.ErrReferenceMismatch, 409},
		{passwordbook.ErrEntryChanged, 409}, {passwordbook.ErrLocked, 423},
		{passwordbook.ErrApprovalRequired, 403}, {passwordbook.ErrEntryNotFound, 404},
	} {
		w := httptest.NewRecorder()
		writePasswordErr(w, fmt.Errorf("CANARY: %w", tc.err))
		if w.Code != tc.status || strings.Contains(w.Body.String(), "CANARY") {
			t.Fatalf("unsafe mapped reference error %d", w.Code)
		}
		assertReferenceNoStore(t, w)
	}
}
