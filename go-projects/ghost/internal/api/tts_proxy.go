package api

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/llm"
)

var ttsHTTPClient = &http.Client{
	Timeout: 120 * time.Second,
}

// ttsSpeechMaxBody is the maximum bytes read from the TTS router for one synthesis (streaming or buffered).
const ttsSpeechMaxBody = 64 << 20

type ttsFlushWriter struct {
	http.ResponseWriter
}

func (fw ttsFlushWriter) Write(p []byte) (int, error) {
	n, err := fw.ResponseWriter.Write(p)
	if f, ok := fw.ResponseWriter.(http.Flusher); ok && f != nil {
		f.Flush()
	}
	return n, err
}

func copyTTSUpstreamHeaders(dst, src http.Header) {
	if ct := src.Get("Content-Type"); ct != "" {
		dst.Set("Content-Type", ct)
	}
	if te := src.Get("Transfer-Encoding"); te != "" {
		dst.Set("Transfer-Encoding", te)
	}
	if cl := src.Get("Content-Length"); cl != "" {
		dst.Set("Content-Length", cl)
	}
}

func ghostTtsRouterBaseURL() string {
	if v := strings.TrimSpace(os.Getenv("GIS_TTS_ROUTER_BASE_URL")); v != "" {
		return v
	}
	return llm.RouterBaseURL()
}

func ghostTtsRouterAPIKey() string {
	if v := strings.TrimSpace(os.Getenv("GIS_TTS_ROUTER_API_KEY")); v != "" {
		return v
	}
	return llm.RouterAPIKey()
}

func (s *Server) ttsConfigured() bool {
	return ghostTtsRouterBaseURL() != "" && ghostTtsRouterAPIKey() != ""
}

func (s *Server) ttsUpstreamURL(path string, rawQuery string) string {
	base := strings.TrimRight(ghostTtsRouterBaseURL(), "/")
	u := base + path
	if rawQuery != "" {
		u += "?" + rawQuery
	}
	return u
}

func (s *Server) proxyTTSGET(w http.ResponseWriter, r *http.Request, upstreamPath string) {
	if !s.ttsConfigured() {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("tts router not configured"))
		return
	}
	upURL := s.ttsUpstreamURL(upstreamPath, r.URL.RawQuery)
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, upURL, nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	req.Header.Set("Authorization", "Bearer "+ghostTtsRouterAPIKey())
	resp, err := ttsHTTPClient.Do(req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResp("upstream request failed: "+err.Error()))
		return
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResp("read upstream failed: "+err.Error()))
		return
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)
}

func (s *Server) ttsModels(w http.ResponseWriter, r *http.Request) {
	s.proxyTTSGET(w, r, "/v1/models")
}

func (s *Server) ttsVoices(w http.ResponseWriter, r *http.Request) {
	s.proxyTTSGET(w, r, "/v1/audio/voices")
}

func (s *Server) ttsSpeech(w http.ResponseWriter, r *http.Request) {
	if !s.ttsConfigured() {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("tts router not configured"))
		return
	}
	upURL := s.ttsUpstreamURL("/v1/audio/speech", "")
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("read body failed"))
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, upURL, bytes.NewReader(body))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	req.Header.Set("Authorization", "Bearer "+ghostTtsRouterAPIKey())
	if ct := r.Header.Get("Content-Type"); ct != "" {
		req.Header.Set("Content-Type", ct)
	} else {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := ttsHTTPClient.Do(req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResp("upstream request failed: "+err.Error()))
		return
	}
	defer func() { _ = resp.Body.Close() }()
	copyTTSUpstreamHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	out := ttsFlushWriter{ResponseWriter: w}
	_, err = io.Copy(out, io.LimitReader(resp.Body, ttsSpeechMaxBody))
	if err != nil {
		return
	}
}
