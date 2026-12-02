package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type workspaceReadRequest struct {
	AgentID string `json:"agent_id"`
	Path    string `json:"path"`
}

type workspaceReadResponse struct {
	Content string `json:"content,omitempty"`
	Size    int    `json:"size,omitempty"`
	Error   string `json:"error,omitempty"`
}

type workspaceWriteRequest struct {
	AgentID string `json:"agent_id"`
	Path    string `json:"path"`
	Content string `json:"content"`
}

type workspaceWriteResponse struct {
	BytesWritten int    `json:"bytes_written,omitempty"`
	Error        string `json:"error,omitempty"`
}

const maxWorkspaceReadBytes = 65536

func (s *server) handleWorkspaceRead(w http.ResponseWriter, r *http.Request) {
	var req workspaceReadRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpJSON(w, http.StatusBadRequest, workspaceReadResponse{Error: "invalid request body"})
		return
	}
	if req.AgentID == "" || req.Path == "" {
		httpJSON(w, http.StatusBadRequest, workspaceReadResponse{Error: "agent_id and path required"})
		return
	}

	clean := filepath.Clean(req.Path)

	if resolved, ok := s.resolveSharedRead(clean); ok {
		s.respondWithFile(w, resolved)
		return
	}

	baseDir := filepath.Join(s.workdir, req.AgentID)
	resolved := filepath.Join(baseDir, clean)
	if !isUnderDir(resolved, baseDir) {
		httpJSON(w, http.StatusForbidden,
			workspaceReadResponse{Error: fmt.Sprintf("path %q is outside workspace", req.Path)})
		return
	}
	s.respondWithFile(w, resolved)
}

// resolveSharedRead checks whether a cleaned path matches any shared directory,
// either by virtual prefix (e.g. "site-templates/foo") or by absolute physical
// path (e.g. "/mnt/shared-readonly/site-templates/foo").
func (s *server) resolveSharedRead(clean string) (string, bool) {
	for prefix, physDir := range s.sharedDirs {
		// Match absolute physical path directly.
		if isUnderDir(clean, physDir) {
			return clean, true
		}
		// Match virtual prefix (relative path like "site-templates/foo").
		rel, err := filepath.Rel(prefix, clean)
		if err == nil && !strings.HasPrefix(rel, "..") {
			resolved := filepath.Join(physDir, rel)
			if isUnderDir(resolved, physDir) {
				return resolved, true
			}
		}
	}
	return "", false
}

func (s *server) respondWithFile(w http.ResponseWriter, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		httpJSON(w, http.StatusOK,
			workspaceReadResponse{Error: fmt.Sprintf("read error: %v", err)})
		return
	}
	content := string(data)
	if len(content) > maxWorkspaceReadBytes {
		content = content[:maxWorkspaceReadBytes] + "\n... (truncated)"
	}
	httpJSON(w, http.StatusOK,
		workspaceReadResponse{Content: content, Size: len(data)})
}

func (s *server) handleWorkspaceWrite(w http.ResponseWriter, r *http.Request) {
	var req workspaceWriteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpJSON(w, http.StatusBadRequest, workspaceWriteResponse{Error: "invalid request body"})
		return
	}
	if req.AgentID == "" || req.Path == "" {
		httpJSON(w, http.StatusBadRequest, workspaceWriteResponse{Error: "agent_id and path required"})
		return
	}

	clean := filepath.Clean(req.Path)

	if _, ok := s.resolveSharedRead(clean); ok {
		httpJSON(w, http.StatusForbidden,
			workspaceWriteResponse{Error: "path is a read-only shared resource"})
		return
	}

	baseDir := filepath.Join(s.workdir, req.AgentID)
	resolved := filepath.Join(baseDir, clean)
	if !isUnderDir(resolved, baseDir) {
		httpJSON(w, http.StatusForbidden,
			workspaceWriteResponse{Error: fmt.Sprintf("path %q is outside workspace", req.Path)})
		return
	}

	if err := os.MkdirAll(filepath.Dir(resolved), 0o755); err != nil {
		httpJSON(w, http.StatusInternalServerError,
			workspaceWriteResponse{Error: fmt.Sprintf("mkdir error: %v", err)})
		return
	}
	if err := os.WriteFile(resolved, []byte(req.Content), 0o644); err != nil {
		httpJSON(w, http.StatusInternalServerError,
			workspaceWriteResponse{Error: fmt.Sprintf("write error: %v", err)})
		return
	}

	if s.multiAgent && s.userMgr != nil {
		if user, err := s.userMgr.getOrCreate(req.AgentID); err == nil {
			_ = os.Chown(resolved, user.uid, user.gid)
			chownNewPaths(filepath.Dir(resolved), baseDir, user.uid, user.gid)
		}
	}

	httpJSON(w, http.StatusOK, workspaceWriteResponse{BytesWritten: len(req.Content)})
}

func isUnderDir(resolved, dir string) bool {
	cleanDir := filepath.Clean(dir)
	return resolved == cleanDir || strings.HasPrefix(resolved, cleanDir+string(filepath.Separator))
}

// chownNewPaths walks from dir up towards stopAt, chowning any directory
// still owned by root (UID 0) to the given uid/gid. This fixes directories
// created by os.MkdirAll (running as root) so the per-agent sandbox user
// can later delete files from them.
func chownNewPaths(dir, stopAt string, uid, gid int) {
	dir = filepath.Clean(dir)
	stopAt = filepath.Clean(stopAt)
	for dir != stopAt && strings.HasPrefix(dir, stopAt+string(filepath.Separator)) {
		if info, err := os.Stat(dir); err == nil {
			if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid == 0 {
				_ = os.Chown(dir, uid, gid)
			}
		}
		dir = filepath.Dir(dir)
	}
}

func httpJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
