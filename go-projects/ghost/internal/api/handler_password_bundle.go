package api

import (
	"encoding/json"
	"net/http"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/passwordbook"
)

// passwordBundleRequest is the body of bundle writes. Entries is a pointer so
// an update that omits it keeps the existing members.
type passwordBundleRequest struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Memo string `json:"memo"`
	// Kind is accepted and ignored so clients that still send one kind decode.
	// A bundle holds any mix of entry kinds.
	Kind    string    `json:"kind"`
	Entries *[]string `json:"entries"`
}

func decodePasswordBundleRequest(w http.ResponseWriter, r *http.Request) (*passwordBundleRequest, bool) {
	var body passwordBundleRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body"))
		return nil, false
	}
	return &body, true
}

func (s *Server) passwordListBundles(w http.ResponseWriter, r *http.Request) {
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	bundles, err := svc.ListBundles(r.Context())
	if err != nil {
		writePasswordErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"bundles": bundles, "count": len(bundles)})
}

func (s *Server) passwordPutBundle(w http.ResponseWriter, r *http.Request) {
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	body, ok := decodePasswordBundleRequest(w, r)
	if !ok {
		return
	}
	_ = body.Kind // Older clients still send one kind. A bundle is not limited to it.
	in := passwordbook.BundleInput{Name: body.Name, Memo: body.Memo}
	if body.Entries != nil {
		in.Entries = *body.Entries
		if in.Entries == nil {
			in.Entries = []string{}
		}
	}
	sum, err := svc.PutBundle(r.Context(), body.Path, in)
	if err != nil {
		writePasswordErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"saved": true, "bundle": sum})
}

func (s *Server) passwordDeleteBundle(w http.ResponseWriter, r *http.Request) {
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	body, ok := decodePasswordBundleRequest(w, r)
	if !ok {
		return
	}
	if body.Path == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("path is required"))
		return
	}
	if err := svc.DeleteBundle(r.Context(), body.Path); err != nil {
		writePasswordErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "path": body.Path})
}
