package api

import "net/http"

func worldNotLoadedResp() map[string]string {
	return map[string]string{
		"error": "no world loaded",
		"code":  "world_not_loaded",
	}
}

// requireWorld returns false and writes 503 when no world is active (idle control plane).
func (s *Server) requireWorld(w http.ResponseWriter) bool {
	if s.cp.WorldLoaded() {
		return true
	}
	w.Header().Set("X-Ghost-World-Loaded", "0")
	writeJSON(w, http.StatusServiceUnavailable, worldNotLoadedResp())
	return false
}
