package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/passwordbook"
)

func TestSharingSizeLimitStatus(t *testing.T) {
	w := httptest.NewRecorder()
	writeSharingError(w, passwordbook.ErrSharingSizeLimit)
	if w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), `"code":"sharing_size_limit"`) {
		t.Fatalf("size status %d %s", w.Code, w.Body.String())
	}
}

func TestSharingStrictRequestDecoder(t *testing.T) {
	for _, body := range []string{
		`{"version":1,"version":1}`, `{"source":{"id":"a","id":"b"}}`,
		`{"unknown":1}`, `{} {}`, `null`, strings.Repeat(" ", 1<<20) + `{}`,
	} {
		t.Run(body[:min(len(body), 40)], func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
			var req passwordbook.SharingPrepareRequest
			if decodeSharingRequest(w, r, &req) {
				t.Fatalf("accepted invalid body %.40s", body)
			}
		})
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"version":1,"crypto_suite":"suite","source":{},"recipients":[]}`))
	var req passwordbook.SharingPrepareRequest
	if !decodeSharingRequest(w, r, &req) {
		t.Fatal("valid shape rejected")
	}
}
func TestSharingRoutesRequireIndependentHumanSignature(t *testing.T) {
	server := &Server{adminAPIKey: "admin", passwordHuman: newPasswordHumanVerifier("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")}
	mux := http.NewServeMux()
	server.registerPasswordRoutes(mux)
	for _, suffix := range []string{"key-info", "prepare", "decrypt", "validate-session"} {
		r := httptest.NewRequest(http.MethodPost, "/api/agents/own/password/v2/sharing/"+suffix, strings.NewReader(`{}`))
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
}
