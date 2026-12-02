package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
)

type workspaceRepoEntry struct {
	Name   string `json:"name"`
	Branch string `json:"branch"`
	Remote string `json:"remote"`
	Status string `json:"status"`
}

func validWorkspaceRepoName(name string) bool {
	if name == "" || len(name) > 200 {
		return false
	}
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func (s *Server) logWorkspaceDevtoolsFailure(agentID, operation string, err error, res *sandbox.Result) {
	env := s.cp.RedactedDevtoolsEnvForLog(agentID)
	args := []any{
		"agent_id", agentID,
		"operation", operation,
		"github_token_in_ghost_env", s.cp.GitHubTokenInGhostDevtoolsEnv(agentID),
		"devtools_env", env,
	}
	if err != nil {
		args = append(args, "error", err)
	}
	if res != nil {
		args = append(args,
			"exit_code", res.ExitCode,
			"stdout", truncateForLog(res.Stdout, 800),
			"stderr", truncateForLog(res.Stderr, 800),
		)
	}
	slog.Warn("workspace repos devtools command failed", args...)
}

func (s *Server) listWorkspaceRepos(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResp("method not allowed"))
		return
	}
	id := r.PathValue("id")
	if _, ok := s.cp.GetAgent(id); !ok {
		if !s.cp.RestoreAgent(r.Context(), id) {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	res, err := s.cp.RunDevtoolsCommand(ctx, id, "github-repo list --json")
	if err != nil {
		s.logWorkspaceDevtoolsFailure(id, "github-repo list --json", err, res)
		writeJSON(w, http.StatusBadRequest, errorResp(err.Error()))
		return
	}
	if res.ExitCode != 0 {
		s.logWorkspaceDevtoolsFailure(id, "github-repo list --json", nil, res)
		writeJSON(w, http.StatusBadRequest, errorResp(strings.TrimSpace(res.Stderr+res.Stdout)))
		return
	}
	var repos []workspaceRepoEntry
	if err := json.Unmarshal([]byte(strings.TrimSpace(res.Stdout)), &repos); err != nil {
		slog.Error("github-repo list --json parse failed", "agent_id", id, "error", err, "stdout", truncateForLog(res.Stdout, 500), "devtools_env", s.cp.RedactedDevtoolsEnvForLog(id))
		writeJSON(w, http.StatusInternalServerError, errorResp("failed to parse repo list"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repos": repos})
}

func truncateForLog(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

func (s *Server) createWorkspaceRepo(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResp("method not allowed"))
		return
	}
	id := r.PathValue("id")
	if _, ok := s.cp.GetAgent(id); !ok {
		if !s.cp.RestoreAgent(r.Context(), id) {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
	}
	var body struct {
		URL    string `json:"url"`
		Name   string `json:"name,omitempty"`
		Branch string `json:"branch,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body"))
		return
	}
	body.URL = strings.TrimSpace(body.URL)
	if body.URL == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("url is required"))
		return
	}
	var cmd strings.Builder
	cmd.WriteString("github-repo clone ")
	cmd.WriteString(shellSingleQuote(body.URL))
	if strings.TrimSpace(body.Name) != "" {
		if !validWorkspaceRepoName(strings.TrimSpace(body.Name)) {
			writeJSON(w, http.StatusBadRequest, errorResp("invalid name"))
			return
		}
		cmd.WriteString(" --name ")
		cmd.WriteString(shellSingleQuote(strings.TrimSpace(body.Name)))
	}
	if strings.TrimSpace(body.Branch) != "" {
		cmd.WriteString(" --branch ")
		cmd.WriteString(shellSingleQuote(strings.TrimSpace(body.Branch)))
	}

	ctx, cancel := context.WithTimeout(r.Context(), 300*time.Second)
	defer cancel()
	res, err := s.cp.RunDevtoolsCommand(ctx, id, cmd.String())
	if err != nil {
		s.logWorkspaceDevtoolsFailure(id, "github-repo clone", err, res)
		writeJSON(w, http.StatusBadRequest, errorResp(err.Error()))
		return
	}
	if res.ExitCode != 0 {
		s.logWorkspaceDevtoolsFailure(id, "github-repo clone", nil, res)
		writeJSON(w, http.StatusBadRequest, errorResp(strings.TrimSpace(res.Stderr+res.Stdout)))
		return
	}
	branch := strings.TrimSpace(body.Branch)
	nameGuess := strings.TrimSpace(body.Name)
	if nameGuess == "" {
		// Best-effort: re-list to find branch (clone output includes branch).
		nameGuess = guessRepoNameFromCloneOutput(res.Stdout)
	}
	if branch == "" && nameGuess != "" {
		ctx2, cancel2 := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel2()
		if r2, err2 := s.cp.RunDevtoolsCommand(ctx2, id, "github-repo list --json"); err2 == nil && r2.ExitCode == 0 {
			var repos []workspaceRepoEntry
			if json.Unmarshal([]byte(strings.TrimSpace(r2.Stdout)), &repos) == nil {
				for _, e := range repos {
					if e.Name == nameGuess {
						branch = e.Branch
						break
					}
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "cloned",
		"name":   nameGuess,
		"branch": branch,
		"output": strings.TrimSpace(res.Stdout),
	})
}

func guessRepoNameFromCloneOutput(out string) string {
	// "Cloned: repos/foo/ (main)"
	const needle = "Cloned: repos/"
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, needle) {
			continue
		}
		rest := strings.TrimPrefix(line, needle)
		if idx := strings.Index(rest, "/"); idx > 0 {
			return rest[:idx]
		}
	}
	return ""
}

func (s *Server) workspaceRepoAction(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResp("method not allowed"))
		return
	}
	id := r.PathValue("id")
	name := r.PathValue("name")
	action := r.PathValue("action")
	if !validWorkspaceRepoName(name) {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid repo name"))
		return
	}
	switch action {
	case "pull", "push", "status", "remove":
	default:
		writeJSON(w, http.StatusBadRequest, errorResp("unknown action"))
		return
	}
	if _, ok := s.cp.GetAgent(id); !ok {
		if !s.cp.RestoreAgent(r.Context(), id) {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
	}
	var cmd string
	switch action {
	case "remove":
		cmd = fmt.Sprintf("github-repo remove %s", shellSingleQuote(name))
	default:
		cmd = fmt.Sprintf("github-repo %s %s", action, shellSingleQuote(name))
	}
	ctx, cancel := context.WithTimeout(r.Context(), 300*time.Second)
	defer cancel()
	res, err := s.cp.RunDevtoolsCommand(ctx, id, cmd)
	if err != nil {
		s.logWorkspaceDevtoolsFailure(id, "github-repo "+action, err, res)
		writeJSON(w, http.StatusBadRequest, errorResp(err.Error()))
		return
	}
	if res.ExitCode != 0 {
		s.logWorkspaceDevtoolsFailure(id, "github-repo "+action, nil, res)
		writeJSON(w, http.StatusBadRequest, errorResp(strings.TrimSpace(res.Stderr+res.Stdout)))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": action,
		"name":   name,
		"output": strings.TrimSpace(res.Stdout),
		"stderr": strings.TrimSpace(res.Stderr),
		"exit":   res.ExitCode,
		"result": formatSandboxResultBrief(res),
	})
}

func formatSandboxResultBrief(res *sandbox.Result) string {
	if res == nil {
		return ""
	}
	out := strings.TrimSpace(res.Stdout)
	if out != "" {
		return out
	}
	return strings.TrimSpace(res.Stderr)
}
