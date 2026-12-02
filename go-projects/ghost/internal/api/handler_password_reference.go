package api

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/passwordbook"
)

// A reference is a locator, never authorization. The registered route first
// verifies an independent, body-bound human assertion via passwordRoute(true).
func (s *Server) passwordRevealReference(w http.ResponseWriter, r *http.Request) {
	reference, ok := decodePasswordReference(w, r)
	if !ok {
		return
	}
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	result, err := svc.RevealReference(r.Context(), reference)
	if err != nil {
		writePasswordErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func decodePasswordReference(w http.ResponseWriter, r *http.Request) (string, bool) {
	passwordNoStore(w)
	invalid := func() (string, bool) {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid password reference request"))
		return "", false
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResp("method not allowed"))
		return "", false
	}
	if r.Body == nil {
		return invalid()
	}
	// Allow JSON's six-byte escapes even for a maximally sized URI. The outer
	// authentication boundary independently caps the signed body at one MiB.
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 6*passwordbook.MaxReferenceURIBytes+64))
	// Read an exact one-property object. Decoding a struct/map would silently
	// accept duplicate keys or case-insensitive aliases, unlike our URI contract.
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return invalid()
	}
	if token, err := decoder.Token(); err != nil || token != "reference" {
		return invalid()
	}
	var reference string
	if err := decoder.Decode(&reference); err != nil || decoder.More() {
		return invalid()
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') {
		return invalid()
	}
	if _, err := decoder.Token(); err != io.EOF {
		return invalid()
	}
	if _, err := passwordbook.ParseReference(reference); err != nil {
		return invalid()
	}
	return reference, true
}
