package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Z-Ghostshell/ghost/internal/agent"
	"github.com/Z-Ghostshell/ghost/internal/channel"
	"github.com/Z-Ghostshell/ghost/internal/control"
	"github.com/Z-Ghostshell/ghost/pkg/types"
)

// SessionConfig holds optional session-token authentication settings.
type SessionConfig struct {
	Secret string
	TTL    time.Duration
}

// Server provides the HTTP REST and WebSocket API.
type Server struct {
	addr            string
	cp              *control.Plane
	srv             *http.Server
	channels        []channel.Channel
	channelsMu      sync.Mutex
	baseCtx         context.Context
	shutdownTimeout time.Duration
	sessionSecret   string
	sessionTTL      time.Duration
	adminAPIKey     string
	corsOrigins     []string
}

// NewServer creates the API server. ag may be nil; see AdminGatewayConfig.
func NewServer(addr string, cp *control.Plane, shutdownTimeout time.Duration, sc *SessionConfig, ag *AdminGatewayConfig) *Server {
	if shutdownTimeout <= 0 {
		shutdownTimeout = 30 * time.Second
	}
	s := &Server{addr: addr, cp: cp, shutdownTimeout: shutdownTimeout}
	if sc != nil {
		s.sessionSecret = sc.Secret
		s.sessionTTL = sc.TTL
	}
	if s.sessionTTL <= 0 {
		s.sessionTTL = 30 * time.Minute
	}
	if ag != nil {
		s.adminAPIKey = ag.APIKey
		s.corsOrigins = ag.CORSOrigins
	}
	s.buildMux()
	return s
}

// SetBaseContext stores the process context for runtime-registered channels (e.g. Slack after load-world).
func (s *Server) SetBaseContext(ctx context.Context) {
	s.baseCtx = ctx
}

// RegisterChannel adds a channel to the server. Must be called before Run.
func (s *Server) RegisterChannel(ch channel.Channel) {
	s.channelsMu.Lock()
	s.channels = append(s.channels, ch)
	s.channelsMu.Unlock()
}

// RegisterRuntimeChannel appends a channel and starts it (call after Run).
func (s *Server) RegisterRuntimeChannel(ch channel.Channel) {
	s.channelsMu.Lock()
	s.channels = append(s.channels, ch)
	s.channelsMu.Unlock()
	ctx := s.baseCtx
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		slog.Info("starting runtime channel", "channel", ch.Name())
		if err := ch.Start(ctx); err != nil {
			slog.Error("runtime channel exited", "channel", ch.Name(), "error", err)
		}
	}()
}

// StopSlackChannels stops and removes all Slack channels from the server (world unload).
func (s *Server) StopSlackChannels() {
	s.channelsMu.Lock()
	defer s.channelsMu.Unlock()
	kept := make([]channel.Channel, 0, len(s.channels))
	for _, ch := range s.channels {
		if ch.Name() == "slack" {
			_ = ch.Stop()
			continue
		}
		kept = append(kept, ch)
	}
	s.channels = kept
}

func (s *Server) buildMux() {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/agents", s.createAgent)
	mux.HandleFunc("GET /api/agents", s.listAgents)
	mux.HandleFunc("GET /api/agents/{id}", s.getAgent)
	mux.HandleFunc("POST /api/agents/{id}/start", s.startAgent)
	mux.HandleFunc("POST /api/agents/{id}/stop", s.stopAgent)
	mux.HandleFunc("POST /api/agents/{id}/idle", s.idleAgent)
	mux.HandleFunc("POST /api/agents/{id}/clean", s.cleanAgent)
	mux.HandleFunc("DELETE /api/agents/{id}", s.deleteAgent)
	mux.HandleFunc("GET /api/agents/{id}/briefing", s.agentBriefing)
	mux.HandleFunc("GET /api/agents/{id}/config", s.agentConfig)
	mux.HandleFunc("GET /api/agents/{id}/tools", s.agentTools)
	mux.HandleFunc("GET /api/agents/{id}/tools/brief", s.agentToolsBrief)
	mux.HandleFunc("POST /api/agents/{id}/message", s.sendMessage)
	mux.HandleFunc("PATCH /api/agents/{id}/env", s.patchAgentEnv)
	mux.HandleFunc("GET /api/agents/{id}/secrets", s.getAgentSecrets)
	mux.HandleFunc("POST /api/agents/{id}/secrets", s.postAgentSecrets)
	mux.HandleFunc("GET /api/secrets", s.getDevtoolsSecrets)
	mux.HandleFunc("POST /api/secrets", s.postDevtoolsSecrets)
	mux.HandleFunc("DELETE /api/secrets/{id}", s.deleteDevtoolsSecret)
	mux.HandleFunc("GET /api/agents/{id}/workspace/repos", s.listWorkspaceRepos)
	mux.HandleFunc("POST /api/agents/{id}/workspace/repos", s.createWorkspaceRepo)
	mux.HandleFunc("POST /api/agents/{id}/workspace/repos/{name}/{action}", s.workspaceRepoAction)
	mux.HandleFunc("GET /ws/agents/{id}", s.websocketHandler)
	mux.HandleFunc("GET /api/events", s.queryEvents)
	mux.HandleFunc("GET /api/events/stream", s.streamEventsSSE)
	mux.HandleFunc("GET /ws/events", s.streamEventsWS)
	mux.HandleFunc("POST /api/sessions", s.createSession)
	mux.HandleFunc("GET /api/report/token_usage", s.reportTokenUsage)
	mux.HandleFunc("POST /api/report/token_usage/reset", s.resetTokenUsage)
	mux.HandleFunc("GET /api/report/tool_usage", s.reportToolUsage)
	mux.HandleFunc("POST /api/report/tool_usage/reset", s.resetToolUsage)
	mux.HandleFunc("GET /api/knowledge/brief/{agent_id}", s.knowledgeBriefing)
	mux.HandleFunc("POST /api/knowledge", s.createKnowledge)
	mux.HandleFunc("GET /api/knowledge", s.listKnowledge)
	mux.HandleFunc("GET /api/knowledge/{id}", s.getKnowledge)
	mux.HandleFunc("PUT /api/knowledge/{id}", s.updateKnowledge)
	mux.HandleFunc("DELETE /api/knowledge/{id}", s.deleteKnowledge)
	mux.HandleFunc("DELETE /api/knowledge", s.deleteKnowledgeByTeam)
	mux.HandleFunc("PUT /api/knowledge/{id}/access", s.setKnowledgeAccess)
	mux.HandleFunc("POST /api/knowledge/{id}/access", s.grantKnowledgeAccess)
	mux.HandleFunc("DELETE /api/knowledge/{id}/access/{agent_id}", s.revokeKnowledgeAccess)
	mux.HandleFunc("POST /api/knowledge/{id}/transfer", s.transferKnowledgeOwner)

	mux.HandleFunc("GET /api/memory/{agent_id}", s.listMemories)
	mux.HandleFunc("GET /api/memory/{agent_id}/brief", s.memoryBrief)
	mux.HandleFunc("GET /api/memory/{agent_id}/stats", s.memoryStats)
	mux.HandleFunc("DELETE /api/memory/{agent_id}", s.clearMemory)
	mux.HandleFunc("POST /api/memory/{agent_id}/prune", s.pruneMemory)

	mux.HandleFunc("GET /api/skills/catalog", s.listCatalogSkills)
	mux.HandleFunc("GET /api/skills/catalog/{name}", s.getCatalogSkill)
	mux.HandleFunc("GET /api/skills/agent/{agent_id}", s.listAgentSkills)
	mux.HandleFunc("GET /api/skills/agent/{agent_id}/brief", s.skillBrief)
	mux.HandleFunc("POST /api/skills/agent/{agent_id}", s.acquireSkill)
	mux.HandleFunc("DELETE /api/skills/agent/{agent_id}/{skill_name}", s.dropSkill)

	mux.HandleFunc("GET /api/tasks/brief/{agent_id}", s.taskBriefing)
	mux.HandleFunc("GET /api/tasks/templates/{name}", s.getTaskTemplate)
	mux.HandleFunc("POST /api/tasks", s.createTask)
	mux.HandleFunc("GET /api/tasks", s.listTasks)
	mux.HandleFunc("GET /api/tasks/{id}", s.getTask)
	mux.HandleFunc("PUT /api/tasks/{id}", s.updateTask)
	mux.HandleFunc("DELETE /api/tasks/{id}", s.deleteTask)
	mux.HandleFunc("POST /api/tasks/{id}/intake", s.fillIntake)

	mux.HandleFunc("POST /api/schedules", s.createSchedule)
	mux.HandleFunc("GET /api/schedules", s.listSchedules)
	mux.HandleFunc("GET /api/schedules/{id}", s.getSchedule)
	mux.HandleFunc("DELETE /api/schedules/{id}", s.cancelSchedule)

	mux.HandleFunc("GET /api/admin/prompts", s.listPromptDebugFiles)
	mux.HandleFunc("GET /api/admin/prompts/{path...}", s.getPromptDebugFile)
	mux.HandleFunc("POST /api/admin/prompts/truncate", s.truncatePromptDebugFiles)
	mux.HandleFunc("POST /api/admin/reset/knowledge", s.adminResetKnowledge)
	mux.HandleFunc("POST /api/admin/reset/tasks", s.adminResetTasks)
	mux.HandleFunc("POST /api/admin/reset/agents", s.adminResetAgents)
	mux.HandleFunc("POST /api/admin/reset/memory", s.adminResetMemory)

	mux.HandleFunc("GET /api/admin/worlds/configs", s.listWorldConfigs)
	mux.HandleFunc("GET /api/admin/worlds/status", s.worldStatus)
	mux.HandleFunc("POST /api/admin/worlds/load", s.loadWorld)
	mux.HandleFunc("POST /api/admin/worlds/unload", s.unloadWorld)

	mux.HandleFunc("GET /ws/channels/{name}", s.channelWebSocket)
	mux.HandleFunc("GET /api/channels", s.listChannels)

	mux.HandleFunc("GET /healthz", s.healthz)

	h := http.Handler(mux)
	h = withLogging(h)
	h = withAdminAPIKey(s.adminAPIKey, h)
	h = withCORS(s.corsOrigins, h)

	s.srv = &http.Server{
		Addr:              s.addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
	}
}

// Run starts the server and all registered channels, blocks until context is cancelled.
func (s *Server) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return fmt.Errorf("api: listen %s: %w", s.addr, err)
	}

	s.channelsMu.Lock()
	startChs := append([]channel.Channel(nil), s.channels...)
	s.channelsMu.Unlock()
	for _, ch := range startChs {
		ch := ch
		go func() {
			slog.Info("starting channel", "channel", ch.Name())
			if err := ch.Start(ctx); err != nil {
				slog.Error("channel exited with error", "channel", ch.Name(), "error", err)
			}
		}()
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("api server listening", "addr", s.addr)
		if err := s.srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		slog.Info("api server shutting down", "timeout", s.shutdownTimeout)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), s.shutdownTimeout)
		defer cancel()
		s.channelsMu.Lock()
		stopChs := append([]channel.Channel(nil), s.channels...)
		s.channelsMu.Unlock()
		for _, ch := range stopChs {
			_ = ch.Stop()
		}
		s.cp.Shutdown(shutdownCtx)
		return s.srv.Shutdown(shutdownCtx)
	case err := <-errCh:
		return err
	}
}

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// createAgent (POST /api/agents) creates an agent. Body may include team_id for knowledge access.
func (s *Server) createAgent(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	var cfg types.AgentConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body: "+err.Error()))
		return
	}

	if cfg.ID == "" {
		cfg.ID = fmt.Sprintf("agent-%d", time.Now().UnixNano())
	}
	if cfg.Name == "" {
		cfg.Name = cfg.ID
	}

	a, err := s.cp.CreateAgent(r.Context(), cfg)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}

	if a == nil {
		writeJSON(w, http.StatusCreated, map[string]any{
			"id": cfg.ID, "name": cfg.Name, "kind": string(cfg.Kind), "status": "stopped",
		})
		return
	}
	writeJSON(w, http.StatusCreated, agentResponse(a))
}

func (s *Server) listAgents(w http.ResponseWriter, _ *http.Request) {
	agents := s.cp.ListAgents()
	resp := make([]map[string]any, len(agents))
	for i, a := range agents {
		resp[i] = agentResponse(a)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) getAgent(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	id := r.PathValue("id")
	a, ok := s.cp.GetAgent(id)
	if !ok {
		if !s.cp.RestoreAgent(r.Context(), id) {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
		a, ok = s.cp.GetAgent(id)
		if !ok || a == nil {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
	}
	writeJSON(w, http.StatusOK, agentResponse(a))
}

func (s *Server) startAgent(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	id := r.PathValue("id")
	a, err := s.cp.StartAgent(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, agentResponse(a))
}

func (s *Server) stopAgent(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	id := r.PathValue("id")
	if err := s.cp.StopAgent(id); err != nil {
		writeJSON(w, http.StatusNotFound, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "stopped", "agent_id": id})
}

func (s *Server) idleAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.cp.IdleAgent(id); err != nil {
		writeJSON(w, http.StatusNotFound, errorResp(err.Error()))
		return
	}
	a, ok := s.cp.GetAgent(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, errorResp("agent not found after idle"))
		return
	}
	writeJSON(w, http.StatusOK, agentResponse(a))
}

func (s *Server) cleanAgent(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	id := r.PathValue("id")
	if err := s.cp.CleanAgent(r.Context(), id); err != nil {
		writeJSON(w, http.StatusNotFound, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "cleaned", "agent_id": id})
}

func (s *Server) deleteAgent(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	id := r.PathValue("id")
	if err := s.cp.DeleteAgent(r.Context(), id); err != nil {
		status := http.StatusNotFound
		if errors.Is(err, control.ErrPersistentAgent) {
			status = http.StatusForbidden
		}
		writeJSON(w, status, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted", "agent_id": id})
}

func (s *Server) agentBriefing(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	id := r.PathValue("id")
	briefing, err := s.cp.AgentBriefing(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorResp(err.Error()))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(briefing))
}

func (s *Server) agentConfig(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	id := r.PathValue("id")
	a, ok := s.cp.GetAgent(id)
	if !ok {
		if !s.cp.RestoreAgent(r.Context(), id) {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
		a, ok = s.cp.GetAgent(id)
		if !ok || a == nil {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(a.ConfigMD()))
}

func (s *Server) agentTools(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	id := r.PathValue("id")
	a, ok := s.cp.GetAgent(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
		return
	}
	specs := a.ToolSpecs()
	type toolEntry struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	entries := make([]toolEntry, len(specs))
	for i, sp := range specs {
		entries[i] = toolEntry{Name: sp.Name, Description: sp.Description}
	}
	writeJSON(w, http.StatusOK, entries)
}

func (s *Server) agentToolsBrief(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	id := r.PathValue("id")
	a, ok := s.cp.GetAgent(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
		return
	}
	specs := a.ToolSpecs()
	var b strings.Builder
	for _, sp := range specs {
		fmt.Fprintf(&b, "- %s: %s\n", sp.Name, sp.Description)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

func (s *Server) sendMessage(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	id := r.PathValue("id")
	a, ok := s.cp.GetAgent(id)
	if !ok {
		if !s.cp.RestoreAgent(r.Context(), id) {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
		a, ok = s.cp.GetAgent(id)
		if !ok || a == nil {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
	}

	var msg struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body"))
		return
	}

	env := &agent.Envelope{
		AgentID: id,
		Message: types.Message{
			Role:      "user",
			Content:   msg.Content,
			Timestamp: time.Now(),
		},
	}
	sub := a.Subscribe()
	defer a.Unsubscribe(sub)

	a.Send(env)

	flusher, canFlush := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	for resp := range sub {
		data, _ := json.Marshal(resp)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
		if canFlush {
			flusher.Flush()
		}
		if resp.Done {
			break
		}
	}
}

// ---------------------------------------------------------------------------
// Memory handlers
// ---------------------------------------------------------------------------

func (s *Server) listMemories(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	agentID := r.PathValue("agent_id")
	mems, err := s.cp.ListMemories(r.Context(), agentID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, mems)
}

func (s *Server) memoryBrief(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	agentID := r.PathValue("agent_id")
	brief, err := s.cp.MemoryBrief(r.Context(), agentID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(brief))
}

func (s *Server) memoryStats(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	agentID := r.PathValue("agent_id")
	stats, err := s.cp.GetMemoryStats(r.Context(), agentID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) clearMemory(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	agentID := r.PathValue("agent_id")
	deleted, err := s.cp.ClearMemory(r.Context(), agentID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agent_id": agentID, "deleted": deleted})
}

func (s *Server) pruneMemory(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	agentID := r.PathValue("agent_id")
	var body struct {
		Keep int `json:"keep"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body: "+err.Error()))
		return
	}
	if body.Keep < 0 {
		writeJSON(w, http.StatusBadRequest, errorResp("keep must be >= 0"))
		return
	}
	deleted, err := s.cp.PruneMemory(r.Context(), agentID, body.Keep)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agent_id": agentID, "deleted": deleted, "kept": body.Keep})
}

// ---------------------------------------------------------------------------
// Skill handlers
// ---------------------------------------------------------------------------

func (s *Server) listCatalogSkills(w http.ResponseWriter, _ *http.Request) {
	skills := s.cp.ListCatalogSkills()
	type entry struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	resp := make([]entry, len(skills))
	for i, sk := range skills {
		resp[i] = entry{Name: sk.Name, Description: sk.Description}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) getCatalogSkill(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	sk, err := s.cp.GetCatalogSkill(name)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":        sk.Name,
		"description": sk.Description,
		"knowledge":   sk.Knowledge,
		"tools":       sk.Tools,
	})
}

func (s *Server) listAgentSkills(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	agentID := r.PathValue("agent_id")
	entries, err := s.cp.ListAgentSkills(r.Context(), agentID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, entries)
}

func (s *Server) skillBrief(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	agentID := r.PathValue("agent_id")
	brief, err := s.cp.SkillBrief(r.Context(), agentID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(brief))
}

func (s *Server) acquireSkill(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	agentID := r.PathValue("agent_id")
	var body struct {
		Skill string `json:"skill"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body: "+err.Error()))
		return
	}
	if body.Skill == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("skill name is required"))
		return
	}
	if err := s.cp.AcquireSkill(r.Context(), agentID, body.Skill); err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSON(w, status, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"agent_id": agentID, "skill": body.Skill, "status": "acquired"})
}

func (s *Server) dropSkill(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	agentID := r.PathValue("agent_id")
	skillName := r.PathValue("skill_name")
	if err := s.cp.DropSkill(r.Context(), agentID, skillName); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"agent_id": agentID, "skill": skillName, "status": "dropped"})
}

func agentResponse(a *agent.Agent) map[string]any {
	if a == nil {
		return nil
	}
	h := a.HealthReport()
	return map[string]any{
		"id":        a.ID,
		"name":      a.Config.Name,
		"archetype": a.Config.Archetype,
		"team_id":   a.Config.TeamID,
		"kind":      a.Config.Kind,
		"status":    h.Status,
		"uptime":    h.Uptime,
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func errorResp(msg string) map[string]string {
	return map[string]string{"error": msg}
}

func withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &responseWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(rw, r)
		if strings.HasPrefix(r.URL.Path, "/healthz") {
			return
		}
		attrs := []any{
			"method", r.Method,
			"path", r.URL.Path,
			"status", rw.status,
			"duration", time.Since(start),
		}
		if r.Method == http.MethodGet && rw.status < 400 {
			slog.Debug("http request", attrs...)
		} else {
			slog.Info("http request", attrs...)
		}
	})
}

type responseWriter struct {
	http.ResponseWriter
	status int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.status = code
	rw.ResponseWriter.WriteHeader(code)
}

func (rw *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hj, ok := rw.ResponseWriter.(http.Hijacker); ok {
		return hj.Hijack()
	}
	return nil, nil, fmt.Errorf("underlying ResponseWriter does not implement http.Hijacker")
}
