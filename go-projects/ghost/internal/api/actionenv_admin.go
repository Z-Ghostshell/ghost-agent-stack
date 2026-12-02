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

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/actionenv"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/promptdebug"
)

// safeActionEnvSegment rejects path traversal and path separators in agent id / run id directory names.
func safeActionEnvSegment(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(s, "..") {
		return false
	}
	if strings.ContainsRune(s, os.PathSeparator) {
		return false
	}
	// run_id and agent_id are short opaque ids; reject odd control chars
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// actionEnvBundlePathPromptDebug returns the bundle under {promptDebugRoot}/agent-environment/<agent>/<run_id>/.
func actionEnvBundlePathPromptDebug(pdRoot, agentID, runID string) (string, bool) {
	if !safeActionEnvSegment(agentID) || !safeActionEnvSegment(runID) {
		return "", false
	}
	pd := filepath.Clean(pdRoot)
	if pd == "" || pd == "." {
		return "", false
	}
	bundle := filepath.Clean(filepath.Join(pd, promptdebug.AgentEnvironmentSubdir, agentID, runID))
	if !strings.HasPrefix(bundle, pd+string(os.PathSeparator)) {
		return "", false
	}
	return bundle, true
}

type actionEnvListRow struct {
	AgentID     string  `json:"agent_id"`
	RunID       string  `json:"run_id"`
	WorldID     string  `json:"world_id,omitempty"`
	OwnerID     string  `json:"owner_id,omitempty"`
	TaskID      string  `json:"task_id,omitempty"`
	Trigger     string  `json:"trigger"`
	Terminal    string  `json:"terminal"`
	CapturedAt  string  `json:"captured_at"`
	ManifestMod float64 `json:"manifest_mod_ts"`
}

// readActionEnvRowFromManifest parses manifest.json. pathAgent and pathRun are directory names when JSON omits ids.
func readActionEnvRowFromManifest(path, wantAgent, pathAgent, pathRun string) (r actionEnvListRow, ok bool) {
	manifestData, err := os.ReadFile(path)
	if err != nil {
		return r, false
	}
	d, derr := os.Stat(path)
	if derr != nil {
		return r, false
	}
	var m actionenv.ManifestV1
	if err := json.Unmarshal(manifestData, &m); err != nil {
		return r, false
	}
	if m.AgentID == "" {
		m.AgentID = pathAgent
	}
	if m.RunID == "" {
		m.RunID = pathRun
	}
	if m.AgentID == "" || m.RunID == "" {
		return r, false
	}
	if wantAgent != "" && m.AgentID != wantAgent {
		return r, false
	}
	return actionEnvListRow{
		AgentID:     m.AgentID,
		RunID:       m.RunID,
		WorldID:     m.WorldID,
		OwnerID:     m.OwnerID,
		TaskID:      m.TaskID,
		Trigger:     m.Trigger,
		Terminal:    m.Terminal,
		CapturedAt:  strings.TrimSpace(m.CapturedAtRFC3339),
		ManifestMod: float64(d.ModTime().Unix()),
	}, true
}

type actionEnvManifestCand struct {
	agentFromDir string
	runFromDir   string
	manifestPath string
	modUnix      int64
}

const (
	actionEnvManifestReadMul   = 48
	actionEnvManifestReadFloor = 512
)

// listActionEnvBundles handles GET /api/admin/action-env — action-env dump metadata from disk (manifest only).
// Bundles live only under the prompt debug root: agent-environment/<id>/<run_id>/
// Query: limit (1–500, default 100), agent_id (optional filter).
//
// Large trees: every bundle gets os.Stat(manifest.json); JSON is read for a capped prefix (by mtime) when there are
// many bundles, with partial_manifest_read true in the response.
func (s *Server) listActionEnvBundles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	promptRoot := s.promptDebugRoot()
	if promptRoot == "" {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("prompt debug disabled (set paths.prompt_debug or GHOST_PROMPT_DEBUG_DIR) — action-env lives under that root"))
		return
	}

	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 500 {
			limit = n
		}
	}
	wantAgent := strings.TrimSpace(r.URL.Query().Get("agent_id"))

	ae := filepath.Join(filepath.Clean(promptRoot), promptdebug.AgentEnvironmentSubdir)
	var cands []actionEnvManifestCand
	if st, err := os.Stat(ae); err == nil && st.IsDir() {
		pr := filepath.Clean(promptRoot)
		agentDirs, err := os.ReadDir(ae)
		if err == nil {
			for _, ad := range agentDirs {
				if !ad.IsDir() || strings.HasPrefix(ad.Name(), ".") {
					continue
				}
				agentFromDir := ad.Name()
				if !safeActionEnvSegment(agentFromDir) {
					continue
				}
				if wantAgent != "" && agentFromDir != wantAgent {
					continue
				}
				runsParent := filepath.Join(ae, agentFromDir)
				runDirs, err := os.ReadDir(runsParent)
				if err != nil {
					continue
				}
				for _, rd := range runDirs {
					if !rd.IsDir() {
						continue
					}
					runFromDir := rd.Name()
					if !safeActionEnvSegment(runFromDir) {
						continue
					}
					bundle, ok2 := actionEnvBundlePathPromptDebug(pr, agentFromDir, runFromDir)
					if !ok2 {
						continue
					}
					if filepath.Clean(filepath.Join(ae, agentFromDir, runFromDir)) != bundle {
						continue
					}
					mp := filepath.Join(bundle, "manifest.json")
					stM, err := os.Stat(mp)
					if err != nil || !stM.Mode().IsRegular() {
						continue
					}
					cands = append(cands, actionEnvManifestCand{
						agentFromDir: agentFromDir,
						runFromDir:   runFromDir,
						manifestPath: mp,
						modUnix:      stM.ModTime().Unix(),
					})
				}
			}
		}
	}

	n := len(cands)
	sort.Slice(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.modUnix != b.modUnix {
			return a.modUnix > b.modUnix
		}
		if a.runFromDir != b.runFromDir {
			return a.runFromDir > b.runFromDir
		}
		return a.agentFromDir > b.agentFromDir
	})

	readThrough := n
	partialManifestRead := false
	if n > 0 {
		capN := limit * actionEnvManifestReadMul
		if capN < actionEnvManifestReadFloor {
			capN = actionEnvManifestReadFloor
		}
		if n > capN {
			readThrough = capN
			partialManifestRead = true
		}
	}

	var rows []actionEnvListRow
	for i := 0; i < readThrough; i++ {
		c := cands[i]
		if rw, ok3 := readActionEnvRowFromManifest(c.manifestPath, wantAgent, c.agentFromDir, c.runFromDir); ok3 {
			rows = append(rows, rw)
		}
	}

	sort.Slice(rows, func(i, j int) bool {
		ti, okI := parseManifestTime(rows[i].CapturedAt)
		tj, okJ := parseManifestTime(rows[j].CapturedAt)
		if okI && okJ && !ti.Equal(tj) {
			return ti.After(tj)
		}
		if okI != okJ {
			return okI
		}
		if rows[i].ManifestMod != rows[j].ManifestMod {
			return rows[i].ManifestMod > rows[j].ManifestMod
		}
		if rows[i].RunID != rows[j].RunID {
			return rows[i].RunID > rows[j].RunID
		}
		return rows[i].AgentID > rows[j].AgentID
	})
	total := n
	if len(rows) > limit {
		rows = rows[:limit]
	}
	items := make([]map[string]any, len(rows))
	for i, rw := range rows {
		items[i] = map[string]any{
			"agent_id":        rw.AgentID,
			"run_id":          rw.RunID,
			"world_id":        rw.WorldID,
			"owner_id":        rw.OwnerID,
			"task_id":         rw.TaskID,
			"trigger":         rw.Trigger,
			"terminal":        rw.Terminal,
			"captured_at":     rw.CapturedAt,
			"manifest_mod_ts": rw.ManifestMod,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":                 items,
		"total":                 total,
		"partial_manifest_read": partialManifestRead,
		"bundles_scanned":       n,
		"manifests_read":        readThrough,
		"prompt_debug_dir":      promptRoot,
		"agent_environment":     promptdebug.AgentEnvironmentSubdir,
		"bundle":                "action-env",
	})
}

func parseManifestTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// getActionEnvAssets handles GET /api/admin/action-env/{agent_id}/{run_id}/assets — relative file paths and sizes.
func (s *Server) getActionEnvAssets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	agentID := r.PathValue("agent_id")
	runID := r.PathValue("run_id")
	if !safeActionEnvSegment(agentID) || !safeActionEnvSegment(runID) {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid agent_id or run_id"))
		return
	}
	promptRoot := s.promptDebugRoot()
	if promptRoot == "" {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("prompt debug disabled (set paths.prompt_debug or GHOST_PROMPT_DEBUG_DIR)"))
		return
	}
	bundle, ok := actionEnvBundlePathPromptDebug(promptRoot, agentID, runID)
	if !ok {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid agent_id or run_id"))
		return
	}
	if st, err := os.Stat(bundle); err != nil || !st.IsDir() {
		writeJSON(w, http.StatusNotFound, errorResp("action-env bundle not found"))
		return
	}

	type asset struct {
		Path      string `json:"path"`
		SizeBytes int64  `json:"size_bytes"`
	}
	var out []asset
	_ = filepath.WalkDir(bundle, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(bundle, p)
		if err != nil || rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if strings.Contains(rel, "..") {
			return nil
		}
		inf, err := d.Info()
		if err != nil {
			return nil
		}
		out = append(out, asset{Path: rel, SizeBytes: inf.Size()})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	writeJSON(w, http.StatusOK, map[string]any{
		"bundle":   "action-env",
		"agent_id": agentID,
		"run_id":   runID,
		"assets":   out,
		"count":    len(out),
	})
}
