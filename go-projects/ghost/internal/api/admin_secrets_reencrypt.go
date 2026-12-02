package api

import "net/http"

func (s *Server) adminReencryptSecrets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResp("method not allowed"))
		return
	}
	res, err := s.cp.ReencryptAllDevtoolsSecrets(r.Context())
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, res)
}
