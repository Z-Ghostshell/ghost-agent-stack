package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/passwordbook"
)

// rejectSharingDuplicates walks every object, including nested crypto contexts.
func rejectSharingDuplicates(d *json.Decoder) error {
	token, err := d.Token()
	if err != nil {
		return err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok || seen[name] {
				return passwordbook.ErrInvalidSharing
			}
			seen[name] = true
			if err := rejectSharingDuplicates(d); err != nil {
				return err
			}
		}
	case '[':
		for d.More() {
			if err := rejectSharingDuplicates(d); err != nil {
				return err
			}
		}
	default:
		return passwordbook.ErrInvalidSharing
	}
	_, err = d.Token()
	return err
}
func decodeSharingRequest(w http.ResponseWriter, r *http.Request, target any) bool {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	defer clear(data)
	if err != nil || len(bytes.TrimSpace(data)) == 0 || bytes.TrimSpace(data)[0] != '{' {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid sharing request"))
		return false
	}
	walker := json.NewDecoder(bytes.NewReader(data))
	if err = rejectSharingDuplicates(walker); err == nil {
		_, err = walker.Token()
		if !errors.Is(err, io.EOF) {
			err = passwordbook.ErrInvalidSharing
		} else {
			err = nil
		}
	}
	if err == nil {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		err = decoder.Decode(target)
		if err == nil {
			var trailing any
			if !errors.Is(decoder.Decode(&trailing), io.EOF) {
				err = passwordbook.ErrInvalidSharing
			}
		}
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid sharing request"))
		return false
	}
	return true
}
func writeSharingError(w http.ResponseWriter, err error) {
	if errors.Is(err, passwordbook.ErrSharingSizeLimit) {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"code": "sharing_size_limit", "error": "This entry exceeds the supported password sharing size limits."})
		return
	}
	if errors.Is(err, passwordbook.ErrLocked) {
		writePasswordErr(w, err)
		return
	}
	if errors.Is(err, passwordbook.ErrInvalidSharing) {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid sharing request"))
		return
	}
	// Never reflect a vault/network/crypto error or caller-supplied identifiers.
	writeJSON(w, http.StatusConflict, errorResp("password sharing unavailable"))
}
func (s *Server) passwordSharingKeyInfo(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !decodeSharingRequest(w, r, &body) {
		return
	}
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	result, err := svc.SharingKeyInfo(r.Context())
	if err != nil {
		writeSharingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
func (s *Server) passwordSharingPrepare(w http.ResponseWriter, r *http.Request) {
	var body passwordbook.SharingPrepareRequest
	if !decodeSharingRequest(w, r, &body) {
		return
	}
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	result, err := svc.PrepareSharing(r.Context(), body)
	if err != nil {
		writeSharingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
func (s *Server) passwordSharingDecrypt(w http.ResponseWriter, r *http.Request) {
	var body passwordbook.SharingDecryptRequest
	if !decodeSharingRequest(w, r, &body) {
		return
	}
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	result, err := svc.DecryptSharing(r.Context(), body)
	if err != nil {
		writeSharingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
func (s *Server) passwordSharingValidateSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Session passwordbook.SharingSessionReceipt `json:"session"`
	}
	if !decodeSharingRequest(w, r, &body) {
		return
	}
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	expires, err := svc.ValidateSharingSession(r.Context(), body.Session)
	if err != nil {
		writeSharingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"valid": true, "expires_at": expires})
}
