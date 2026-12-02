package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBundleWriteRoutesRequireIndependentHumanSignature(t *testing.T) {
	server := &Server{adminAPIKey: "admin", passwordHuman: newPasswordHumanVerifier("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")}
	mux := http.NewServeMux()
	server.registerPasswordRoutes(mux)
	for _, suffix := range []string{"bundle", "bundle/delete"} {
		r := httptest.NewRequest(http.MethodPost, "/api/agents/own/password/v2/"+suffix, strings.NewReader(`{}`))
		r.Header.Set("X-Admin-Key", "admin")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("admin-only %s status %d", suffix, w.Code)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("missing no-store")
		}
	}
	// Bundle writes exist only on the versioned API.
	r := httptest.NewRequest(http.MethodPost, "/api/agents/own/password/bundle", strings.NewReader(`{}`))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Fatalf("legacy bundle route status %d", w.Code)
	}
}

func TestBundleRequestDecoderRejectsUnknownFields(t *testing.T) {
	for _, body := range []string{`{"name":"x","secret":"leak"}`, `{"entries":"entries/a"}`, `[`} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		if _, ok := decodePasswordBundleRequest(w, r); ok {
			t.Fatalf("accepted %q", body)
		}
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"Work","kind":"password"}`))
	body, ok := decodePasswordBundleRequest(w, r)
	if !ok || body.Entries != nil {
		t.Fatal("omitted entries must decode as nil so updates keep members")
	}
}
