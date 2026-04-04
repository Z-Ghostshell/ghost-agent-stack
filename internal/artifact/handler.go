package artifact

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
)

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

// GET /api/v1/repos
func (s *Server) handleListRepos(w http.ResponseWriter, _ *http.Request) {
	ids, err := s.storage.ListRepos()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ids)
}

// POST /api/v1/repos
func (s *Server) handleInitRepo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RepoID   string `json:"repo_id"`
		Template string `json:"template"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.RepoID == "" {
		writeError(w, http.StatusBadRequest, "repo_id is required")
		return
	}
	if req.Template == "" {
		req.Template = "default-business"
	}
	if s.repo.Exists(req.RepoID) {
		writeError(w, http.StatusConflict, "repo already exists")
		return
	}
	if err := s.repo.InitFromTemplate(req.RepoID, req.Template); err != nil {
		slog.Error("init repo failed", "repo_id", req.RepoID, "error", err)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	slog.Info("repo initialized", "repo_id", req.RepoID, "template", req.Template)
	writeJSON(w, http.StatusCreated, map[string]string{
		"repo_id": req.RepoID,
		"status":  "created",
	})
}

// DELETE /api/v1/repos/{repoID}
func (s *Server) handleDeleteRepo(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("repoID")
	if !s.repo.Exists(repoID) {
		writeError(w, http.StatusNotFound, "repo not found")
		return
	}
	if err := s.repo.Delete(repoID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	slog.Info("repo deleted", "repo_id", repoID)
	w.WriteHeader(http.StatusNoContent)
}

// GET /api/v1/repos/{repoID}/status
func (s *Server) handleRepoStatus(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("repoID")
	status, err := s.repo.Status(repoID)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, status)
}

// GET /api/v1/repos/{repoID}/tree?ref=HEAD
func (s *Server) handleGetTree(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("repoID")
	ref := r.URL.Query().Get("ref")
	entries, err := s.repo.GetTree(repoID, ref)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, entries)
}

// GET /api/v1/repos/{repoID}/files/{path...}?ref=HEAD
func (s *Server) handleGetFile(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("repoID")
	filePath := r.PathValue("path")
	ref := r.URL.Query().Get("ref")
	data, mime, err := s.repo.GetFile(repoID, filePath, ref)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// GET /api/v1/repos/{repoID}/log?limit=50&offset=0&path=
func (s *Server) handleLog(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("repoID")
	limit := queryInt(r, "limit", 50)
	offset := queryInt(r, "offset", 0)
	path := r.URL.Query().Get("path")
	commits, err := s.repo.Log(repoID, limit, offset, path)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, commits)
}

// GET /api/v1/repos/{repoID}/diff?from={sha}&to={sha}
func (s *Server) handleDiff(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("repoID")
	fromSHA := r.URL.Query().Get("from")
	toSHA := r.URL.Query().Get("to")
	if fromSHA == "" {
		writeError(w, http.StatusBadRequest, "from parameter is required")
		return
	}
	diffs, err := s.repo.Diff(repoID, fromSHA, toSHA)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, diffs)
}

// GET /api/v1/repos/{repoID}/commits/{sha}
func (s *Server) handleGetCommit(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("repoID")
	sha := r.PathValue("sha")
	detail, err := s.repo.GetCommit(repoID, sha)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// POST /api/v1/repos/{repoID}/rollback  body: {"target_sha": "..."}
func (s *Server) handleRollback(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("repoID")
	var req struct {
		TargetSHA string `json:"target_sha"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.TargetSHA == "" {
		writeError(w, http.StatusBadRequest, "target_sha is required")
		return
	}
	info, err := s.repo.Rollback(repoID, req.TargetSHA)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	slog.Info("repo rollback", "repo_id", repoID, "target", req.TargetSHA, "new_head", info.SHA)
	writeJSON(w, http.StatusOK, info)
}

// POST /api/v1/repos/{repoID}/commit
func (s *Server) handleCommit(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("repoID")
	var req struct {
		Changes []FileChange `json:"changes"`
		Message string       `json:"message"`
		Author  string       `json:"author"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if len(req.Changes) == 0 {
		writeError(w, http.StatusBadRequest, "changes are required")
		return
	}
	if req.Message == "" {
		req.Message = "Programmatic commit"
	}
	if req.Author == "" {
		req.Author = "system"
	}
	info, err := s.repo.ProgrammaticCommit(repoID, req.Changes, req.Message, req.Author)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	slog.Info("programmatic commit", "repo_id", repoID, "sha", info.SHA)
	writeJSON(w, http.StatusCreated, info)
}

// --- helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func queryInt(r *http.Request, key string, def int) int {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}
