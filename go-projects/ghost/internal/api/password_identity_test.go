package api

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/passwordbook"
)

func humanAssertionFixture(t *testing.T) (*passwordHumanVerifier, ed25519.PrivateKey, passwordHumanClaims) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	v := newPasswordHumanVerifier(base64.RawURLEncoding.EncodeToString(pub))
	now := time.Unix(1800000000, 0)
	v.now = func() time.Time { return now }
	hash := sha256.Sum256([]byte(`{"path":"entries/test","field":"secret"}`))
	claims := passwordHumanClaims{
		Version: 1, Type: "ghost-password-human", Audience: "ghost-password-api",
		Subject: "human", SessionID: "session", AgentID: "a", Method: "POST",
		Path: "/api/agents/a/password/v2/reveal", BodyHash: hex.EncodeToString(hash[:]),
		IssuedAt: now.Unix(), ExpiresAt: now.Unix() + 30, Nonce: strings.Repeat("a", 32),
	}
	return v, key, claims
}

func signHumanFixture(t *testing.T, key ed25519.PrivateKey, claims passwordHumanClaims) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	part := base64.RawURLEncoding.EncodeToString(payload)
	return part + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, []byte(part)))
}

func TestPasswordHumanSignerInteroperability(t *testing.T) {
	for _, fixture := range []struct{ file, subject string }{
		{"password-human-python.json", "4242"},
		{"password-human-electron.json", "local-user"},
	} {
		t.Run(fixture.file, func(t *testing.T) { verifyHumanSignerFixture(t, fixture.file, fixture.subject) })
	}
}

func verifyHumanSignerFixture(t *testing.T, file, subject string) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		PublicKey string `json:"public_key"`
		Now       int64  `json:"now"`
		Method    string `json:"method"`
		Path      string `json:"path"`
		Body      string `json:"body"`
		AgentID   string `json:"agent_id"`
		SessionID string `json:"session_id"`
		Assertion string `json:"assertion"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	v := newPasswordHumanVerifier(fixture.PublicKey)
	if v == nil {
		t.Fatal("invalid fixture public key")
	}
	v.now = func() time.Time { return time.Unix(fixture.Now, 0) }
	r := httptest.NewRequest(fixture.Method, fixture.Path, strings.NewReader(fixture.Body))
	r.SetPathValue("id", fixture.AgentID)
	r.Header.Set(passwordHumanHeader, fixture.Assertion)
	identity, ok := v.verify(r, []byte(fixture.Body))
	if !ok || identity.PrincipalID != subject || identity.SessionID != fixture.SessionID {
		t.Fatal("real signer was not accepted by Go verifier")
	}
	if _, ok := v.verify(r, []byte(fixture.Body)); ok {
		t.Fatal("replayed assertion")
	}
}

func TestPasswordHumanAssertionBindings(t *testing.T) {
	cases := map[string]func(*passwordHumanClaims){
		"principal":  func(c *passwordHumanClaims) { c.Subject = "" },
		"session":    func(c *passwordHumanClaims) { c.SessionID = "" },
		"agent":      func(c *passwordHumanClaims) { c.AgentID = "other" },
		"method":     func(c *passwordHumanClaims) { c.Method = "GET" },
		"path":       func(c *passwordHumanClaims) { c.Path += "/other" },
		"body":       func(c *passwordHumanClaims) { c.BodyHash = strings.Repeat("0", 64) },
		"audience":   func(c *passwordHumanClaims) { c.Audience = "other" },
		"type":       func(c *passwordHumanClaims) { c.Type = "service" },
		"version":    func(c *passwordHumanClaims) { c.Version = 2 },
		"expired":    func(c *passwordHumanClaims) { c.ExpiresAt = c.IssuedAt },
		"long-lived": func(c *passwordHumanClaims) { c.ExpiresAt += 1 },
		"future":     func(c *passwordHumanClaims) { c.IssuedAt += 6; c.ExpiresAt += 6 },
		"nonce":      func(c *passwordHumanClaims) { c.Nonce = strings.Repeat("x", 32) },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			v, key, claims := humanAssertionFixture(t)
			change(&claims)
			r := httptest.NewRequest("POST", "/api/agents/a/password/v2/reveal", nil)
			r.SetPathValue("id", "a")
			r.Header.Set(passwordHumanHeader, signHumanFixture(t, key, claims))
			if _, ok := v.verify(r, []byte(`{"path":"entries/test","field":"secret"}`)); ok {
				t.Fatal("accepted mismatched assertion")
			}
		})
	}
}

func TestPasswordHumanAssertionSingleUse(t *testing.T) {
	v, key, claims := humanAssertionFixture(t)
	assertion := signHumanFixture(t, key, claims)
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest("POST", claims.Path, nil)
			r.SetPathValue("id", "a")
			r.Header.Set(passwordHumanHeader, assertion)
			identity, ok := v.verify(r, []byte(`{"path":"entries/test","field":"secret"}`))
			if ok && identity.PrincipalID == "human" && identity.SessionID == "session" {
				accepted.Add(1)
			}
		}()
	}
	wg.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("accepted %d times", accepted.Load())
	}
}

func TestPasswordRouteRequiresIndependentHumanProof(t *testing.T) {
	v, key, claims := humanAssertionFixture(t)
	s := &Server{adminAPIKey: "admin-fixture", passwordHuman: v}
	body := `{"path":"entries/test","field":"secret"}`
	called := false
	handler := s.passwordRoute(true, func(w http.ResponseWriter, r *http.Request) {
		identity, ok := passwordbook.IdentityFromContext(r.Context())
		if !ok || identity.SessionID != "session" {
			t.Fatal("missing identity")
		}
		called = true
		w.WriteHeader(http.StatusNoContent)
	})
	request := func(path, assertion, admin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.SetPathValue("id", "a")
		r.Header.Set("X-Admin-Key", admin)
		r.Header.Set(passwordHumanHeader, assertion)
		r.Header.Set("X-Ghost-Password-Protocol", "2")
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable password response")
		}
		return w
	}
	if w := request(claims.Path, "", "admin-fixture"); w.Code != 403 || called {
		t.Fatal("admin alone authorized human action")
	}
	if w := request(claims.Path, signHumanFixture(t, key, claims), ""); w.Code != 426 || called {
		t.Fatal("human proof bypassed admin gate")
	}
	if w := request("/api/agents/a/password/reveal", signHumanFixture(t, key, claims), "admin-fixture"); w.Code != 426 || called {
		t.Fatal("legacy route accepted protocol marker")
	}
	if w := request(claims.Path, signHumanFixture(t, key, claims), "admin-fixture"); w.Code != 204 || !called {
		t.Fatalf("valid human request failed: %d", w.Code)
	}
}

func TestPasswordCapabilitiesFailClosedAndErrorsNoStore(t *testing.T) {
	s := NewServer(":0", nil, time.Second, nil, &AdminGatewayConfig{APIKey: "fixture"})
	s.passwordHuman = nil
	for _, path := range []string{"/api/agents/a/password/v2/capabilities", "/api/agents/a/password/v2/reveal", "/api/agents/a/password/unknown"} {
		w := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 401 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unsafe unauthenticated response %d %v", w.Code, w.Header())
		}
	}
	r := httptest.NewRequest("GET", "/api/agents/a/password/v2/capabilities", nil)
	r.Header.Set("X-Admin-Key", "fixture")
	w := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), `"field_reveal":false`) {
		t.Fatal("advertised unavailable feature")
	}
}

func TestPasswordErrorsNeverEchoUpstream(t *testing.T) {
	for _, err := range []error{
		passwordbook.ErrCredentialTransport,
		&fixtureSecretError{},
	} {
		w := httptest.NewRecorder()
		writePasswordErr(w, err)
		if strings.Contains(w.Body.String(), "CANARY") || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("unsafe error response")
		}
	}
}

type fixtureSecretError struct{}

func (*fixtureSecretError) Error() string { return "CANARY is required https://upstream/?key=CANARY" }
