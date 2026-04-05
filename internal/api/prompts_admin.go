package api

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// promptDebugRoot matches where agents write prompt dumps: GHOST_PROMPT_DEBUG_DIR overrides
// paths.prompt_debug from world config (see cmd/ghost applyEnvOverrides).
func (s *Server) promptDebugRoot() string {
	if v := strings.TrimSpace(os.Getenv("GHOST_PROMPT_DEBUG_DIR")); v != "" {
		return filepath.Clean(v)
	}
	if s.cp != nil {
		if d := s.cp.PromptDebugDir(); d != "" {
			return filepath.Clean(d)
		}
	}
	return ""
}

// listPromptDebugFiles handles GET /api/admin/prompts — list newest prompt JSON files (local dir only).
func (s *Server) listPromptDebugFiles(w http.ResponseWriter, r *http.Request) {
	root := s.promptDebugRoot()
	if root == "" {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("prompt debug disabled (set paths.prompt_debug or GHOST_PROMPT_DEBUG_DIR)"))
		return
	}
	st, err := os.Stat(root)
	if err != nil || !st.IsDir() {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("prompt debug directory not available"))
		return
	}

	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 500 {
			limit = n
		}
	}

	type row struct {
		Path      string  `json:"path"`
		AgentID   string  `json:"agent_id"`
		Filename  string  `json:"filename"`
		UpdatedTs float64 `json:"updated_ts"`
		UpdatedAt string  `json:"updated_at"`
	}
	var rows []row
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(strings.ToLower(path), ".json") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || strings.Contains(rel, "..") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		parts := strings.SplitN(rel, string(filepath.Separator), 2)
		agentID := ""
		if len(parts) > 1 {
			agentID = parts[0]
		}
		ts := info.ModTime().Unix()
		rows = append(rows, row{
			Path:      filepath.ToSlash(rel),
			AgentID:   agentID,
			Filename:  filepath.Base(path),
			UpdatedTs: float64(ts),
			UpdatedAt: info.ModTime().UTC().Format(time.RFC3339),
		})
		return nil
	})

	sort.Slice(rows, func(i, j int) bool { return rows[i].UpdatedTs > rows[j].UpdatedTs })
	total := len(rows)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	items := make([]map[string]any, len(rows))
	for i, r := range rows {
		items[i] = map[string]any{
			"path":       r.Path,
			"agent_id":   r.AgentID,
			"filename":   r.Filename,
			"updated_ts": r.UpdatedTs,
			"updated_at": r.UpdatedAt,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (s *Server) getPromptDebugFile(w http.ResponseWriter, r *http.Request) {
	root := s.promptDebugRoot()
	if root == "" {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("prompt debug disabled (set paths.prompt_debug or GHOST_PROMPT_DEBUG_DIR)"))
		return
	}
	rel := strings.TrimPrefix(filepath.ToSlash(r.PathValue("path")), "/")
	if rel == "" || strings.Contains(rel, "..") {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid path"))
		return
	}
	full := filepath.Clean(filepath.Join(root, filepath.FromSlash(rel)))
	if !strings.HasPrefix(full, root) {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid path"))
		return
	}
	b, err := os.ReadFile(full)
	if err != nil {
		if os.IsNotExist(err) {
			writeJSON(w, http.StatusNotFound, errorResp("file not found"))
			return
		}
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		writeJSON(w, http.StatusBadGateway, errorResp("invalid JSON"))
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) truncatePromptDebugFiles(w http.ResponseWriter, r *http.Request) {
	root := s.promptDebugRoot()
	if root == "" {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("prompt debug disabled (set paths.prompt_debug or GHOST_PROMPT_DEBUG_DIR)"))
		return
	}
	keep, err := strconv.Atoi(r.URL.Query().Get("keep"))
	if err != nil || keep < 1 || keep > 500 {
		writeJSON(w, http.StatusBadRequest, errorResp("keep query parameter required (1–500)"))
		return
	}

	type fileRow struct {
		path string
		ts   int64
	}
	var rows []fileRow
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(strings.ToLower(path), ".json") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rows = append(rows, fileRow{path: path, ts: info.ModTime().Unix()})
		return nil
	})
	sort.Slice(rows, func(i, j int) bool { return rows[i].ts > rows[j].ts })

	deleted := 0
	for i := keep; i < len(rows); i++ {
		if err := os.Remove(rows[i].path); err == nil {
			deleted++
		}
	}
	kept := keep
	if len(rows) < keep {
		kept = len(rows)
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted, "kept": kept})
}
