package api

import (
	"net/http"
	"sort"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/usage"
)

// reportTZ is the timezone used for calendar-day boundaries in usage reports.
// DB buckets are stored by UTC day, but report windows ("today", "last 7 days")
// use this timezone so the admin panel aligns with the operator's local clock.
var reportTZ = mustLoadLocation("America/Los_Angeles")

func mustLoadLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic("report: load timezone " + name + ": " + err.Error())
	}
	return loc
}

type tokenUsageEntry struct {
	AgentID      string `json:"agent_id"`
	Provider     string `json:"provider"`
	Model        string `json:"model"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	TotalTokens  int64  `json:"total_tokens"`
	ActionPoints int64  `json:"action_points"`
	Calls        int64  `json:"calls"`
	LLMFailures  int64  `json:"llm_failures"`
}

type tokenUsageTotals struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	TotalTokens  int64 `json:"total_tokens"`
	ActionPoints int64 `json:"action_points"`
	Calls        int64 `json:"calls"`
	LLMFailures  int64 `json:"llm_failures"`
}

type tokenUsageWindow struct {
	Agents []tokenUsageEntry `json:"agents"`
	Totals tokenUsageTotals  `json:"totals"`
}

func (s *Server) reportTokenUsage(w http.ResponseWriter, r *http.Request) {
	filterIDs := r.URL.Query()["agent_id"]
	allowed := make(map[string]bool, len(filterIDs))
	for _, id := range filterIDs {
		allowed[id] = true
	}

	windowParam := r.URL.Query().Get("window")

	result := make(map[string]*tokenUsageWindow)

	if windowParam == "" || windowParam == "since_reboot" {
		result["since_reboot"] = buildWindowFromMemory(s.cp.TokenStats(), allowed)
	}

	now := time.Now().In(reportTZ)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)

	type windowDef struct {
		name   string
		cutoff time.Time
	}
	dbWindows := []windowDef{
		{"today", today},
		{"last_7_days", today.AddDate(0, 0, -6)},
		{"last_30_days", today.AddDate(0, 0, -29)},
		{"since_reset", time.Time{}},
	}

	for _, wd := range dbWindows {
		if windowParam != "" && windowParam != wd.name {
			continue
		}
		buckets, err := s.cp.TokenUsageSince(r.Context(), wd.cutoff)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, errorResp("failed to query token usage: "+err.Error()))
			return
		}
		result[wd.name] = buildWindowFromBuckets(buckets, allowed)
	}

	// Arbitrary calendar-day cutoff, e.g. ?since=2026-07-01 for a UTC
	// calendar-month window. Emitted independently of `window` so callers can
	// combine it with agent_id filtering. Buckets are stored by UTC day, so
	// summing days >= the parsed date is exact.
	if sinceParam := r.URL.Query().Get("since"); sinceParam != "" {
		cutoff, err := time.ParseInLocation("2006-01-02", sinceParam, time.UTC)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResp("invalid since date (want YYYY-MM-DD): "+err.Error()))
			return
		}
		buckets, err := s.cp.TokenUsageSince(r.Context(), cutoff)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, errorResp("failed to query token usage: "+err.Error()))
			return
		}
		result["since"] = buildWindowFromBuckets(buckets, allowed)
	}

	writeJSON(w, http.StatusOK, result)
}

func (s *Server) resetTokenUsage(w http.ResponseWriter, r *http.Request) {
	if err := s.cp.TokenUsageReset(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp("failed to reset token usage: "+err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "reset",
		"reset_at": time.Now().UTC(),
	})
}

func buildWindowFromMemory(stats []usage.AgentStats, allowed map[string]bool) *tokenUsageWindow {
	var entries []tokenUsageEntry
	var totals tokenUsageTotals
	for _, st := range stats {
		if len(allowed) > 0 && !allowed[st.AgentID] {
			continue
		}
		total := st.InputTokens + st.OutputTokens
		entries = append(entries, tokenUsageEntry{
			AgentID:      st.AgentID,
			Provider:     st.Provider,
			Model:        st.Model,
			InputTokens:  st.InputTokens,
			OutputTokens: st.OutputTokens,
			TotalTokens:  total,
			ActionPoints: st.ActionPoints,
			Calls:        st.Calls,
			LLMFailures:  st.LLMFailures,
		})
		totals.InputTokens += st.InputTokens
		totals.OutputTokens += st.OutputTokens
		totals.TotalTokens += total
		totals.ActionPoints += st.ActionPoints
		totals.Calls += st.Calls
		totals.LLMFailures += st.LLMFailures
	}
	sortEntries(entries)
	if entries == nil {
		entries = []tokenUsageEntry{}
	}
	return &tokenUsageWindow{Agents: entries, Totals: totals}
}

func buildWindowFromBuckets(buckets []store.TokenUsageBucket, allowed map[string]bool) *tokenUsageWindow {
	var entries []tokenUsageEntry
	var totals tokenUsageTotals
	for _, b := range buckets {
		if len(allowed) > 0 && !allowed[b.AgentID] {
			continue
		}
		total := b.InputTokens + b.OutputTokens
		entries = append(entries, tokenUsageEntry{
			AgentID:      b.AgentID,
			Provider:     b.Provider,
			Model:        b.Model,
			InputTokens:  b.InputTokens,
			OutputTokens: b.OutputTokens,
			TotalTokens:  total,
			ActionPoints: b.ActionPoints,
			Calls:        b.Calls,
			LLMFailures:  b.LLMFailures,
		})
		totals.InputTokens += b.InputTokens
		totals.OutputTokens += b.OutputTokens
		totals.TotalTokens += total
		totals.ActionPoints += b.ActionPoints
		totals.Calls += b.Calls
		totals.LLMFailures += b.LLMFailures
	}
	sortEntries(entries)
	if entries == nil {
		entries = []tokenUsageEntry{}
	}
	return &tokenUsageWindow{Agents: entries, Totals: totals}
}

func sortEntries(entries []tokenUsageEntry) {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].AgentID != entries[j].AgentID {
			return entries[i].AgentID < entries[j].AgentID
		}
		if entries[i].Provider != entries[j].Provider {
			return entries[i].Provider < entries[j].Provider
		}
		return entries[i].Model < entries[j].Model
	})
}

// ---------------------------------------------------------------------------
// Tool Usage
// ---------------------------------------------------------------------------

type toolUsageEntry struct {
	ToolName    string `json:"tool_name"`
	Calls       int64  `json:"calls"`
	OutputBytes int64  `json:"output_bytes"`
}

type toolUsageTotals struct {
	Calls       int64 `json:"calls"`
	OutputBytes int64 `json:"output_bytes"`
	LLMFailures int64 `json:"llm_failures"`
}

type toolUsageWindow struct {
	Tools  []toolUsageEntry `json:"tools"`
	Totals toolUsageTotals  `json:"totals"`
}

func (s *Server) reportToolUsage(w http.ResponseWriter, r *http.Request) {
	filterNames := r.URL.Query()["tool_name"]
	allowed := make(map[string]bool, len(filterNames))
	for _, n := range filterNames {
		allowed[n] = true
	}

	windowParam := r.URL.Query().Get("window")

	result := make(map[string]*toolUsageWindow)

	if windowParam == "" || windowParam == "since_reboot" {
		tw := buildToolWindowFromMemory(s.cp.ToolStats(), allowed)
		tw.Totals.LLMFailures = sumLLMFailuresFromAgentStats(s.cp.TokenStats())
		result["since_reboot"] = tw
	}

	now := time.Now().In(reportTZ)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)

	type windowDef struct {
		name   string
		cutoff time.Time
	}
	dbWindows := []windowDef{
		{"today", today},
		{"last_7_days", today.AddDate(0, 0, -6)},
		{"last_30_days", today.AddDate(0, 0, -29)},
		{"since_reset", time.Time{}},
	}

	for _, wd := range dbWindows {
		if windowParam != "" && windowParam != wd.name {
			continue
		}
		buckets, err := s.cp.ToolUsageSince(r.Context(), wd.cutoff)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, errorResp("failed to query tool usage: "+err.Error()))
			return
		}
		tw := buildToolWindowFromBuckets(buckets, allowed)
		tokenBuckets, err := s.cp.TokenUsageSince(r.Context(), wd.cutoff)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, errorResp("failed to query token usage for llm_failures: "+err.Error()))
			return
		}
		tw.Totals.LLMFailures = sumLLMFailuresFromTokenBuckets(tokenBuckets)
		result[wd.name] = tw
	}

	writeJSON(w, http.StatusOK, result)
}

func (s *Server) resetToolUsage(w http.ResponseWriter, r *http.Request) {
	if err := s.cp.ToolUsageReset(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp("failed to reset tool usage: "+err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "reset",
		"reset_at": time.Now().UTC(),
	})
}

func buildToolWindowFromMemory(stats []usage.ToolStats, allowed map[string]bool) *toolUsageWindow {
	var entries []toolUsageEntry
	var totals toolUsageTotals
	for _, st := range stats {
		if len(allowed) > 0 && !allowed[st.ToolName] {
			continue
		}
		entries = append(entries, toolUsageEntry{
			ToolName:    st.ToolName,
			Calls:       st.Calls,
			OutputBytes: st.OutputBytes,
		})
		totals.Calls += st.Calls
		totals.OutputBytes += st.OutputBytes
	}
	sortToolEntries(entries)
	if entries == nil {
		entries = []toolUsageEntry{}
	}
	return &toolUsageWindow{Tools: entries, Totals: totals}
}

func buildToolWindowFromBuckets(buckets []store.ToolUsageBucket, allowed map[string]bool) *toolUsageWindow {
	var entries []toolUsageEntry
	var totals toolUsageTotals
	for _, b := range buckets {
		if len(allowed) > 0 && !allowed[b.ToolName] {
			continue
		}
		entries = append(entries, toolUsageEntry{
			ToolName:    b.ToolName,
			Calls:       b.Calls,
			OutputBytes: b.OutputBytes,
		})
		totals.Calls += b.Calls
		totals.OutputBytes += b.OutputBytes
	}
	sortToolEntries(entries)
	if entries == nil {
		entries = []toolUsageEntry{}
	}
	return &toolUsageWindow{Tools: entries, Totals: totals}
}

func sortToolEntries(entries []toolUsageEntry) {
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].ToolName < entries[j].ToolName
	})
}

func sumLLMFailuresFromAgentStats(stats []usage.AgentStats) int64 {
	var n int64
	for _, st := range stats {
		n += st.LLMFailures
	}
	return n
}

func sumLLMFailuresFromTokenBuckets(buckets []store.TokenUsageBucket) int64 {
	var n int64
	for _, b := range buckets {
		n += b.LLMFailures
	}
	return n
}
