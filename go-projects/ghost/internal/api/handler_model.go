package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/agent"
)

func (s *Server) patchAgentModel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.cp.PGStore() == nil {
		if _, ok := s.cp.GetAgent(id); !ok {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
	}

	var body agent.ModelOverride
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body"))
		return
	}
	if body.Provider == "" && body.Model == "" && body.WhisperModel == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("at least one of provider, model, or whisper_model must be set"))
		return
	}

	if err := s.cp.PatchAgentModel(id, body); err != nil {
		msg := err.Error()
		switch {
		case strings.Contains(msg, "not found"):
			writeJSON(w, http.StatusNotFound, errorResp(msg))
		case strings.Contains(msg, "unknown provider"):
			writeJSON(w, http.StatusBadRequest, errorResp(msg))
		default:
			writeJSON(w, http.StatusInternalServerError, errorResp(msg))
		}
		return
	}

	effective, base, hasOverride, global, _ := s.cp.AgentModelInfo(id)
	writeJSON(w, http.StatusOK, modelInfoResponse(effective, base, hasOverride, global))
}

func (s *Server) resetAgentModel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.cp.PGStore() == nil {
		if _, ok := s.cp.GetAgent(id); !ok {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
	}

	if err := s.cp.ResetAgentModel(id); err != nil {
		msg := err.Error()
		if strings.Contains(msg, "not found") {
			writeJSON(w, http.StatusNotFound, errorResp(msg))
		} else {
			writeJSON(w, http.StatusInternalServerError, errorResp(msg))
		}
		return
	}

	effective, base, hasOverride, global, _ := s.cp.AgentModelInfo(id)
	writeJSON(w, http.StatusOK, modelInfoResponse(effective, base, hasOverride, global))
}

func (s *Server) getAgentModel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.cp.PGStore() == nil {
		if _, ok := s.cp.GetAgent(id); !ok {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
	}

	effective, base, hasOverride, global, err := s.cp.AgentModelInfo(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorResp(err.Error()))
		return
	}

	writeJSON(w, http.StatusOK, modelInfoResponse(effective, base, hasOverride, global))
}

func modelInfoResponse(effective, base agent.ModelOverride, hasOverride bool, global *agent.ModelOverride) map[string]any {
	out := map[string]any{
		"provider":      effective.Provider,
		"model":         effective.Model,
		"whisper_model": effective.WhisperModel,
		"is_override":   hasOverride,
		"base": map[string]any{
			"provider":      base.Provider,
			"model":         base.Model,
			"whisper_model": base.WhisperModel,
		},
	}
	if global != nil && (global.Provider != "" || global.Model != "" || global.WhisperModel != "") {
		out["has_global_override"] = true
		out["global"] = map[string]any{
			"provider":      global.Provider,
			"model":         global.Model,
			"whisper_model": global.WhisperModel,
		}
	} else {
		out["has_global_override"] = false
	}
	return out
}

func (s *Server) getGlobalModel(w http.ResponseWriter, r *http.Request) {
	_ = r
	writeJSON(w, http.StatusOK, globalModelHTTPResponse(s.cp.GlobalModelSnapshot()))
}

func (s *Server) patchGlobalModel(w http.ResponseWriter, r *http.Request) {
	var body agent.ModelOverride
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body"))
		return
	}
	if body.Provider == "" && body.Model == "" && body.WhisperModel == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("at least one of provider, model, or whisper_model must be set"))
		return
	}
	if err := s.cp.PatchGlobalModel(body); err != nil {
		msg := err.Error()
		if strings.Contains(msg, "unknown provider") {
			writeJSON(w, http.StatusBadRequest, errorResp(msg))
		} else {
			writeJSON(w, http.StatusInternalServerError, errorResp(msg))
		}
		return
	}
	writeJSON(w, http.StatusOK, globalModelHTTPResponse(s.cp.GlobalModelSnapshot()))
}

func (s *Server) resetGlobalModel(w http.ResponseWriter, r *http.Request) {
	_ = r
	if err := s.cp.ResetGlobalModel(); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, globalModelHTTPResponse(nil))
}

func globalModelHTTPResponse(global *agent.ModelOverride) map[string]any {
	if global == nil || (global.Provider == "" && global.Model == "" && global.WhisperModel == "") {
		return map[string]any{
			"has_global_override": false,
			"provider":            "",
			"model":               "",
			"whisper_model":       "",
		}
	}
	return map[string]any{
		"has_global_override": true,
		"provider":            global.Provider,
		"model":               global.Model,
		"whisper_model":       global.WhisperModel,
	}
}
