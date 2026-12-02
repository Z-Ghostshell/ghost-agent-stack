package api

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/promptdebug"
)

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

var promptDumpIterSuffix = regexp.MustCompile(`-iter\d+\.json$`)

var promptDebugFilenameTS = regexp.MustCompile(`^(\d{8}-\d{6}\.\d{3})`)

func promptDebugValidYMD(s string) bool {
	if len(s) != 8 {
		return false
	}
	for i := 0; i < 8; i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return false
		}
	}
	_, err := time.ParseInLocation("20060102", s, time.Local)
	return err == nil
}

func promptDebugSortKey(filename string) (key int64, ok bool) {
	m := promptDebugFilenameTS.FindStringSubmatch(filename)
	if len(m) < 2 {
		return 0, false
	}
	t, err := time.ParseInLocation("20060102-150405.000", m[1], time.Local)
	if err != nil {
		return 0, false
	}
	return t.UnixNano(), true
}

func promptDumpKind(filename string) string {
	lower := strings.ToLower(filename)
	if strings.HasSuffix(lower, "-whisper.json") ||
		strings.HasSuffix(lower, "-whisper-suc.json") ||
		strings.HasSuffix(lower, "-whisper-failed.json") {
		return "whisper"
	}
	if strings.HasSuffix(lower, "-suc.json") || strings.HasSuffix(lower, "-failed.json") {
		return "action"
	}
	if promptDumpIterSuffix.MatchString(lower) {
		return "iteration"
	}
	return "other"
}

// promptDebugFileCategory classifies relpath segments for walk-based collection.
func promptDebugFileCategory(relSlash string, nSegs int) string {
	segs := strings.Split(relSlash, "/")
	if nSegs == 4 && len(segs) > 0 {
		switch segs[0] {
		case promptdebug.CursorCLISubdir:
			return promptdebug.CursorCLISubdir
		case promptdebug.LLMSubdir:
			return promptdebug.LLMSubdir
		}
	}
	if nSegs == 3 {
		return promptdebug.LLMSubdir
	}
	return ""
}

func promptDumpOutcome(filename string) string {
	lower := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(lower, "-whisper-suc.json"):
		return "suc"
	case strings.HasSuffix(lower, "-whisper-failed.json"):
		return "failed"
	case strings.HasSuffix(lower, "-whisper.json"):
		return ""
	case strings.HasSuffix(lower, "-suc.json"):
		return "suc"
	case strings.HasSuffix(lower, "-failed.json"):
		return "failed"
	default:
		return ""
	}
}

const defaultPromptDebugListMaxDays = 365

func promptDebugListMaxDays() int {
	v := strings.TrimSpace(os.Getenv("PROMPT_DEBUG_LIST_MAX_DAYS"))
	if v == "" {
		return defaultPromptDebugListMaxDays
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return defaultPromptDebugListMaxDays
	}
	return n
}

func promptDebugReservedRootDir(name string) bool {
	switch name {
	case promptdebug.LLMSubdir, promptdebug.CursorCLISubdir, promptdebug.AgentEnvironmentSubdir:
		return true
	default:
		return strings.HasPrefix(name, ".")
	}
}

func promptDebugScanDays(dateSingle, dateFrom, dateTo string, maxDays int) (days []string, truncated bool) {
	if dateSingle != "" {
		return []string{dateSingle}, false
	}
	if dateFrom != "" && dateTo != "" {
		return promptDebugDaysInclusiveRangeDesc(dateFrom, dateTo), false
	}
	loc := time.Local
	now := time.Now().In(loc)
	days = make([]string, 0, maxDays)
	for i := 0; i < maxDays; i++ {
		days = append(days, now.AddDate(0, 0, -i).Format("20060102"))
	}
	return days, true
}

func promptDebugDaysInclusiveRangeDesc(fromYMD, toYMD string) []string {
	t0, err0 := time.ParseInLocation("20060102", fromYMD, time.Local)
	t1, err1 := time.ParseInLocation("20060102", toYMD, time.Local)
	if err0 != nil || err1 != nil || t1.Before(t0) {
		return nil
	}
	var out []string
	for d := t1; !d.Before(t0); d = d.AddDate(0, 0, -1) {
		out = append(out, d.Format("20060102"))
	}
	return out
}

type promptDumpRow struct {
	Path      string
	AgentID   string
	Date      string
	Filename  string
	SizeBytes int64
	UpdatedTs float64
	UpdatedAt string
}

type promptDebugAgentSlot struct {
	agentID string
	base    string
}

func promptDebugReadSortedSubdirs(abs string) []string {
	ents, err := os.ReadDir(abs)
	if err != nil {
		return nil
	}
	names := make([]string, 0)
	for _, ent := range ents {
		if ent.IsDir() && !strings.HasPrefix(ent.Name(), ".") {
			names = append(names, ent.Name())
		}
	}
	sort.Strings(names)
	return names
}

func promptDumpCollectStructured(root string, category string, days []string, wantAgent string) []promptDumpRow {
	var slots []promptDebugAgentSlot
	switch category {
	case promptdebug.CursorCLISubdir:
		cc := filepath.Join(root, promptdebug.CursorCLISubdir)
		for _, name := range promptDebugReadSortedSubdirs(cc) {
			if wantAgent != "" && name != wantAgent {
				continue
			}
			slots = append(slots, promptDebugAgentSlot{
				agentID: name,
				base:    filepath.Join(cc, name),
			})
		}
	case promptdebug.LLMSubdir:
		llm := filepath.Join(root, promptdebug.LLMSubdir)
		for _, name := range promptDebugReadSortedSubdirs(llm) {
			if wantAgent != "" && name != wantAgent {
				continue
			}
			slots = append(slots, promptDebugAgentSlot{
				agentID: name,
				base:    filepath.Join(llm, name),
			})
		}
		rootEnts, _ := os.ReadDir(root)
		for _, ent := range rootEnts {
			if !ent.IsDir() {
				continue
			}
			name := ent.Name()
			if promptDebugReservedRootDir(name) {
				continue
			}
			if wantAgent != "" && name != wantAgent {
				continue
			}
			slots = append(slots, promptDebugAgentSlot{
				agentID: name,
				base:    filepath.Join(root, name),
			})
		}
	default:
		return nil
	}

	out := make([]promptDumpRow, 0)
	daySet := make(map[string]struct{}, len(days))
	for _, d := range days {
		daySet[d] = struct{}{}
	}

	for _, ag := range slots {
		for _, day := range days {
			if _, ok := daySet[day]; !ok {
				continue
			}
			if !promptDebugValidYMD(day) {
				continue
			}
			dayDir := filepath.Join(ag.base, day)
			ents, err := os.ReadDir(dayDir)
			if err != nil {
				continue
			}
			for _, ent := range ents {
				if ent.IsDir() {
					continue
				}
				fname := ent.Name()
				if !strings.HasSuffix(strings.ToLower(fname), ".json") {
					continue
				}
				fullpath := filepath.Join(dayDir, fname)
				fi, err := ent.Info()
				if err != nil {
					fi, err = os.Stat(fullpath)
					if err != nil {
						continue
					}
				}
				if !fi.Mode().IsRegular() {
					continue
				}
				var apiPath string
				switch category {
				case promptdebug.LLMSubdir:
					apiPath = promptdebug.LLMSubdir + "/" + ag.agentID + "/" + day + "/" + fname
				case promptdebug.CursorCLISubdir:
					apiPath = promptdebug.CursorCLISubdir + "/" + ag.agentID + "/" + day + "/" + fname
				}
				ts := fi.ModTime().Unix()
				out = append(out, promptDumpRow{
					Path:      apiPath,
					AgentID:   ag.agentID,
					Date:      day,
					Filename:  fname,
					SizeBytes: fi.Size(),
					UpdatedTs: float64(ts),
					UpdatedAt: fi.ModTime().UTC().Format(time.RFC3339),
				})
			}
		}
	}
	return out
}

// promptDumpCollectWalkDir enumerates every matching JSON under root (expensive; gcsfuse). Use only when precise_total / full scan is requested.
func promptDumpCollectWalkDir(root string, category string) []promptDumpRow {
	var out []promptDumpRow
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(strings.ToLower(path), ".json") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || strings.Contains(rel, "..") {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		segs := strings.Split(relSlash, "/")
		n := len(segs)
		var agentID, dateSeg, fname, apiPath string
		switch {
		case n == 3:
			agentID, dateSeg, fname = segs[0], segs[1], segs[2]
			if agentID == promptdebug.LLMSubdir || agentID == promptdebug.CursorCLISubdir {
				return nil
			}
			if !promptDebugValidYMD(dateSeg) {
				return nil
			}
			apiPath = promptdebug.LLMSubdir + "/" + relSlash
		case n == 4 && segs[0] == promptdebug.LLMSubdir:
			agentID, dateSeg, fname = segs[1], segs[2], segs[3]
			if !promptDebugValidYMD(dateSeg) {
				return nil
			}
			apiPath = relSlash
		case n == 4 && segs[0] == promptdebug.CursorCLISubdir:
			agentID, dateSeg, fname = segs[1], segs[2], segs[3]
			if !promptDebugValidYMD(dateSeg) {
				return nil
			}
			apiPath = relSlash
		default:
			return nil
		}
		if promptDebugFileCategory(relSlash, n) != category {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		ts := info.ModTime().Unix()
		out = append(out, promptDumpRow{
			Path:      apiPath,
			AgentID:   agentID,
			Date:      dateSeg,
			Filename:  fname,
			SizeBytes: info.Size(),
			UpdatedTs: float64(ts),
			UpdatedAt: info.ModTime().UTC().Format(time.RFC3339),
		})
		return nil
	})
	return out
}

func filterPromptDumpRows(rows []promptDumpRow, keep func(promptDumpRow) bool) []promptDumpRow {
	out := make([]promptDumpRow, 0, len(rows))
	for _, row := range rows {
		if keep(row) {
			out = append(out, row)
		}
	}
	return out
}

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

	q := r.URL.Query()
	dateSingle := strings.TrimSpace(q.Get("date"))
	dateFrom := strings.TrimSpace(q.Get("date_from"))
	dateTo := strings.TrimSpace(q.Get("date_to"))
	if (dateFrom != "" && dateTo == "") || (dateFrom == "" && dateTo != "") {
		writeJSON(w, http.StatusBadRequest, errorResp("date_from and date_to must both be set or both omitted"))
		return
	}
	if dateFrom != "" && dateTo != "" {
		if !promptDebugValidYMD(dateFrom) || !promptDebugValidYMD(dateTo) {
			writeJSON(w, http.StatusBadRequest, errorResp("date_from and date_to must be valid YYYYMMDD"))
			return
		}
		if dateFrom > dateTo {
			writeJSON(w, http.StatusBadRequest, errorResp("date_from must be <= date_to"))
			return
		}
	}
	if dateSingle != "" && !promptDebugValidYMD(dateSingle) {
		writeJSON(w, http.StatusBadRequest, errorResp("date must be a valid YYYYMMDD"))
		return
	}

	category := strings.TrimSpace(q.Get("category"))
	if category == "" {
		category = promptdebug.LLMSubdir
	}
	if category != promptdebug.LLMSubdir && category != promptdebug.CursorCLISubdir {
		writeJSON(w, http.StatusBadRequest, errorResp("category must be llm or cursor-cli"))
		return
	}

	limit := 50
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 500 {
			limit = n
		}
	}

	wantAgent := strings.TrimSpace(q.Get("agent_id"))
	fullScan := q.Get("precise_total") == "1" || strings.EqualFold(q.Get("precise_total"), "true")

	var days []string
	var truncated bool
	var allRows []promptDumpRow
	if fullScan {
		truncated = false
		allRows = promptDumpCollectWalkDir(root, category)
	} else {
		days, truncated = promptDebugScanDays(dateSingle, dateFrom, dateTo, promptDebugListMaxDays())
		allRows = promptDumpCollectStructured(root, category, days, wantAgent)
	}

	dateSet := map[string]struct{}{}
	for _, row := range allRows {
		if wantAgent != "" && row.AgentID != wantAgent {
			continue
		}
		dateSet[row.Date] = struct{}{}
	}
	dateList := make([]string, 0, len(dateSet))
	for d := range dateSet {
		dateList = append(dateList, d)
	}
	sort.Slice(dateList, func(i, j int) bool { return dateList[i] > dateList[j] })

	rows := make([]promptDumpRow, len(allRows))
	copy(rows, allRows)

	if wantAgent != "" {
		rows = filterPromptDumpRows(rows, func(row promptDumpRow) bool { return row.AgentID == wantAgent })
	}

	if category == promptdebug.LLMSubdir {
		if k := strings.TrimSpace(q.Get("llm_kind")); k != "" && k != "all" {
			rows = filterPromptDumpRows(rows, func(row promptDumpRow) bool { return promptDumpKind(row.Filename) == k })
		}
	}

	if o := strings.TrimSpace(strings.ToLower(q.Get("llm_outcome"))); o != "" && o != "all" {
		if o != "suc" && o != "failed" {
			writeJSON(w, http.StatusBadRequest, errorResp("llm_outcome must be suc, failed, or all"))
			return
		}
		rows = filterPromptDumpRows(rows, func(row promptDumpRow) bool { return promptDumpOutcome(row.Filename) == o })
	}

	if dateSingle != "" {
		rows = filterPromptDumpRows(rows, func(row promptDumpRow) bool { return row.Date == dateSingle })
	} else if dateFrom != "" && dateTo != "" {
		rows = filterPromptDumpRows(rows, func(row promptDumpRow) bool {
			return row.Date >= dateFrom && row.Date <= dateTo
		})
	}

	sort.Slice(rows, func(i, j int) bool {
		ki, okI := promptDebugSortKey(rows[i].Filename)
		kj, okJ := promptDebugSortKey(rows[j].Filename)
		if okI && okJ && ki != kj {
			return ki > kj
		}
		if okI != okJ {
			return okI
		}
		if rows[i].UpdatedTs != rows[j].UpdatedTs {
			return rows[i].UpdatedTs > rows[j].UpdatedTs
		}
		return rows[i].Path > rows[j].Path
	})
	total := len(rows)
	if len(rows) > limit {
		rows = rows[:limit]
	}

	items := make([]map[string]any, len(rows))
	for i, r := range rows {
		items[i] = map[string]any{
			"path":       r.Path,
			"agent_id":   r.AgentID,
			"date":       r.Date,
			"filename":   r.Filename,
			"size_bytes": r.SizeBytes,
			"updated_ts": r.UpdatedTs,
			"updated_at": r.UpdatedAt,
		}
	}

	agentSet := map[string]struct{}{}
	for _, row := range allRows {
		agentSet[row.AgentID] = struct{}{}
	}
	agents := make([]string, 0, len(agentSet))
	for a := range agentSet {
		agents = append(agents, a)
	}
	sort.Strings(agents)

	totalComplete := fullScan || !truncated
	resp := map[string]any{
		"items":                   items,
		"total":                   total,
		"agents":                  agents,
		"dates":                   dateList,
		"category":                category,
		"truncated_recent_window": truncated,
		"total_complete":          totalComplete,
		"full_scan":               fullScan,
	}
	if truncated && len(days) > 0 {
		resp["oldest_day_scanned"] = days[len(days)-1]
		resp["newest_day_scanned"] = days[0]
	}

	writeJSON(w, http.StatusOK, resp)
}

func promptDebugResolveReadPath(root, rel string) (full string, ok bool) {
	root = filepath.Clean(root)
	if strings.Contains(rel, "..") {
		return "", false
	}
	segs := strings.Split(filepath.ToSlash(rel), "/")
	n := len(segs)
	if n < 3 || !strings.HasSuffix(strings.ToLower(segs[n-1]), ".json") {
		return "", false
	}
	tryUnder := func(relPath string) string {
		f := filepath.Clean(filepath.Join(root, filepath.FromSlash(relPath)))
		if root == f || strings.HasPrefix(f, root+string(filepath.Separator)) {
			return f
		}
		return ""
	}
	switch {
	case n == 3:
		if !promptDebugValidYMD(segs[1]) {
			return "", false
		}
		f := tryUnder(rel)
		if f == "" {
			return "", false
		}
		if st, err := os.Stat(f); err == nil && !st.IsDir() {
			return f, true
		}
		return "", false
	case n == 4 && segs[0] == promptdebug.LLMSubdir:
		if !promptDebugValidYMD(segs[2]) {
			return "", false
		}
		if f := tryUnder(rel); f != "" {
			if st, err := os.Stat(f); err == nil && !st.IsDir() {
				return f, true
			}
		}
		legacy := strings.Join(segs[1:], "/")
		if f := tryUnder(legacy); f != "" {
			if st, err := os.Stat(f); err == nil && !st.IsDir() {
				return f, true
			}
		}
		return "", false
	case n == 4 && segs[0] == promptdebug.CursorCLISubdir:
		if !promptDebugValidYMD(segs[2]) {
			return "", false
		}
		f := tryUnder(rel)
		if f == "" {
			return "", false
		}
		if st, err := os.Stat(f); err == nil && !st.IsDir() {
			return f, true
		}
		return "", false
	default:
		return "", false
	}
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
	full, ok := promptDebugResolveReadPath(root, rel)
	if !ok {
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

func (s *Server) startPromptDebugRetention(ctx context.Context) {
	promptdebug.RunDaily(ctx, s.promptDebugRoot())
}

func (s *Server) cleanupPromptDebugFiles(w http.ResponseWriter, r *http.Request) {
	root := s.promptDebugRoot()
	if root == "" {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("prompt debug disabled (set paths.prompt_debug or GHOST_PROMPT_DEBUG_DIR)"))
		return
	}
	days := promptdebug.RetentionDaysFromEnv()
	if days <= 0 {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("prompt debug retention disabled (set GHOST_PROMPT_DEBUG_RETENTION_DAYS)"))
		return
	}
	res, err := promptdebug.Sweep(root, promptdebug.SweepOptions{Now: time.Now(), RetentionDays: days})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, res)
}
