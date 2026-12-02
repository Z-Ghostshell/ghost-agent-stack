package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/channel"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/control"
)

func (s *Server) listWorldConfigs(w http.ResponseWriter, r *http.Request) {
	dir := config.ConfigDir()
	ents, err := os.ReadDir(dir)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp("read config dir: "+err.Error()))
		return
	}
	var names []string
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		lower := strings.ToLower(n)
		if strings.HasSuffix(lower, ".yaml") || strings.HasSuffix(lower, ".yml") {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	writeJSON(w, http.StatusOK, map[string]any{"config_dir": dir, "configs": names})
}

func (s *Server) worldStatus(w http.ResponseWriter, _ *http.Request) {
	loaded, rel, worldName := s.cp.WorldRuntimeInfo()
	writeJSON(w, http.StatusOK, map[string]any{
		"loaded":      loaded,
		"config_file": rel,
		"world_name":  worldName,
	})
}

func (s *Server) loadWorld(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Config string `json:"config"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid JSON: "+err.Error()))
		return
	}
	body.Config = strings.TrimSpace(body.Config)
	if body.Config == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("config is required (relative path under GHOST_CONFIG_DIR)"))
		return
	}

	dir := config.ConfigDir()
	abs, err := config.ResolveConfigFile(dir, body.Config)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp(err.Error()))
		return
	}

	wc, err := config.LoadWorldCfg(abs)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("load config: "+err.Error()))
		return
	}
	config.ApplyEnvOverrides(&wc)
	config.ApplyWorldIDStoragePaths(&wc)

	if wc.World == "" || wc.Paths.Worlds == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("loaded file must define world and paths.worlds"))
		return
	}

	cc := control.ConfigFromWorldCfg(
		&wc,
		s.cp.PGStore(),
		s.cp.SharedDirs(),
		s.cp.RequireRemoteDevtools(),
		s.cp.SecretsMasterKey(),
		s.cp.SecretsMasterKeyPrevious(),
	)

	configRel := filepath.Base(abs)
	if err := s.cp.LoadWorld(r.Context(), cc, configRel, wc.World); err != nil {
		if errors.Is(err, control.ErrWorldAlreadyLoaded) {
			writeJSON(w, http.StatusConflict, errorResp("world already loaded; unload first"))
			return
		}
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}

	s.syncSlackChannelForWorld(&wc)

	writeJSON(w, http.StatusOK, map[string]any{
		"status":      "loaded",
		"config_file": configRel,
		"world_name":  wc.World,
	})
}

func (s *Server) unloadWorld(w http.ResponseWriter, r *http.Request) {
	s.StopSlackChannels()
	if err := s.cp.UnloadWorld(r.Context()); err != nil {
		if errors.Is(err, control.ErrNoWorldLoaded) {
			writeJSON(w, http.StatusConflict, errorResp("no world loaded"))
			return
		}
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "unloaded"})
}

func (s *Server) syncSlackChannelForWorld(wc *config.WorldCfg) {
	if wc == nil || !wc.Channels.Slack.Enabled {
		return
	}
	botToken := os.Getenv("SLACK_API_KEY")
	appToken := os.Getenv("SLACK_BOT_APP_TOKEN")
	if botToken == "" || appToken == "" {
		slog.Warn("slack enabled in world config but SLACK_API_KEY or SLACK_BOT_APP_TOKEN missing, skipping")
		return
	}
	slackCh := channel.NewSlackChannel(channel.SlackConfig{
		BotToken: botToken,
		AppToken: appToken,
		AgentID:  wc.Channels.Slack.AgentID,
	}, s.cp)
	s.RegisterRuntimeChannel(slackCh)
	slog.Info("slack channel registered (runtime load)", "agent_id", wc.Channels.Slack.AgentID)
}
