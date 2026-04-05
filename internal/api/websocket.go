package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost/internal/agent"
	"github.com/Z-Ghostshell/ghost/internal/chanctx"
	"github.com/Z-Ghostshell/ghost/internal/session"
	"github.com/Z-Ghostshell/ghost/pkg/types"
	"github.com/gorilla/websocket"
)

// sendGreeting marshals a greeting envelope and enqueues it on sendCh.
// Silently returns if the greeting text is empty or the buffer is full.
func sendGreeting(agentID string, text string, sendCh chan<- []byte, log *slog.Logger) {
	env := &agent.Envelope{
		AgentID: agentID,
		Type:    "greeting",
		Message: types.Message{
			Role:      "assistant",
			Content:   text,
			Timestamp: time.Now(),
		},
		Done: true,
	}
	data, err := json.Marshal(env)
	if err != nil {
		log.Error("marshal greeting envelope", "error", err)
		return
	}
	select {
	case sendCh <- data:
	default:
		log.Warn("greeting send buffer full")
	}
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

const (
	maxImagesPerMessage = 5
	maxImageB64Bytes    = 10 * 1024 * 1024 // ~7.5 MB decoded
)

// sanitizeImages enforces per-message image limits. Oversized or excess images
// are dropped with a warning log.
func sanitizeImages(images []types.ImagePart, log *slog.Logger) []types.ImagePart {
	if len(images) == 0 {
		return nil
	}
	if len(images) > maxImagesPerMessage {
		log.Warn("too many images, truncating", "count", len(images), "max", maxImagesPerMessage)
		images = images[:maxImagesPerMessage]
	}
	out := make([]types.ImagePart, 0, len(images))
	for _, img := range images {
		if len(img.Data) > maxImageB64Bytes {
			log.Warn("image too large, skipping", "size", len(img.Data), "max", maxImageB64Bytes, "mime", img.MimeType)
			continue
		}
		if img.MimeType == "" {
			img.MimeType = "image/png"
		}
		out = append(out, img)
	}
	return out
}

func (s *Server) websocketHandler(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	if s.sessionSecret != "" {
		token := r.URL.Query().Get("token")
		if token == "" {
			writeJSON(w, http.StatusUnauthorized, errorResp("token required"))
			return
		}
		if err := session.Validate(s.sessionSecret, token, id); err != nil {
			code := http.StatusUnauthorized
			msg := "invalid token"
			if errors.Is(err, session.ErrExpiredToken) {
				msg = "token expired"
			} else if errors.Is(err, session.ErrAgentMismatch) {
				msg = "token agent mismatch"
			}
			writeJSON(w, code, errorResp(msg))
			return
		}
	}

	if !s.cp.WorldLoaded() {
		w.Header().Set("X-Ghost-World-Loaded", "0")
		writeJSON(w, http.StatusServiceUnavailable, worldNotLoadedResp())
		return
	}

	a, ok := s.cp.GetAgent(id)
	if !ok {
		if !s.cp.RestoreAgent(r.Context(), id) {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
		a, _ = s.cp.GetAgent(id)
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Error("websocket upgrade failed", "error", err)
		return
	}
	defer func() { _ = conn.Close() }()

	log := slog.With("agent_id", id, "remote", conn.RemoteAddr())
	log.Info("websocket connected")

	sub := a.Subscribe()
	defer a.Unsubscribe(sub)

	closeCh := make(chan struct{})

	// sendCh carries serialised envelopes from channel.send tool calls.
	// Writing is serialised through the write loop below to avoid concurrent
	// writes to the WebSocket connection.
	sendCh := make(chan []byte, 16)
	sendMessage := func(text string) error {
		env := &agent.Envelope{
			AgentID: id,
			Type:    "channel",
			Message: types.Message{
				Role:      "assistant",
				Content:   text,
				Timestamp: time.Now(),
			},
			Done: true,
		}
		data, err := json.Marshal(env)
		if err != nil {
			return err
		}
		select {
		case sendCh <- data:
			return nil
		default:
			return fmt.Errorf("channel send buffer full")
		}
	}
	sendProgress := func(text string) error {
		env := &agent.Envelope{
			AgentID: id,
			Type:    "activity",
			Message: types.Message{
				Role:      "assistant",
				Content:   text,
				Timestamp: time.Now(),
			},
			Done: true,
		}
		data, err := json.Marshal(env)
		if err != nil {
			return err
		}
		select {
		case sendCh <- data:
			return nil
		default:
			return fmt.Errorf("channel send buffer full")
		}
	}
	chCtx := &chanctx.ChannelContext{SendMessage: sendMessage, SendProgress: sendProgress}

	// Read loop: client -> agent
	go func() {
		defer close(closeCh)
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure) {
					log.Error("websocket read error", "error", err)
				}
				return
			}

			var payload struct {
				Content     string             `json:"content"`
				Type        string             `json:"type,omitempty"`
				Images      []types.ImagePart  `json:"images,omitempty"`
				RepoContext *types.RepoContext `json:"repo_context,omitempty"`
			}
			if err := json.Unmarshal(msg, &payload); err != nil {
				log.Warn("invalid message format", "error", err)
				continue
			}

			if payload.Type == "greeting" || strings.TrimSpace(payload.Content) == "" {
				text := strings.TrimSpace(a.GreetingText())
				if text != "" {
					sendGreeting(id, text, sendCh, log)
				}
				continue
			}

			images := sanitizeImages(payload.Images, log)

			content := strings.TrimSpace(payload.Content)
			if hint := formatRepoContextHint(payload.RepoContext); hint != "" {
				content = hint + content
			}

			a.Send(&agent.Envelope{
				AgentID: id,
				Message: types.Message{
					Role:      "user",
					Content:   content,
					Images:    images,
					Timestamp: time.Now(),
				},
				ChannelCtx: chCtx,
			})
		}
	}()

	// Write loop: agent -> client
	for {
		select {
		case env, ok := <-sub:
			if !ok {
				return
			}
			data, err := json.Marshal(env)
			if err != nil {
				log.Error("marshal outbox message", "error", err)
				continue
			}
			if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
				log.Error("websocket write error", "error", err)
				return
			}
		case data := <-sendCh:
			if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
				log.Error("websocket write error (channel.send)", "error", err)
				return
			}
		case <-closeCh:
			return
		}
	}
}

func formatRepoContextHint(c *types.RepoContext) string {
	if c == nil {
		return ""
	}
	name := strings.TrimSpace(c.Name)
	if name == "" {
		return ""
	}
	p := strings.TrimSpace(c.Path)
	if p == "" {
		p = "$AGENT_WORKSPACE/repos/" + name
	}
	br := strings.TrimSpace(c.Branch)
	if br == "" {
		br = "unknown"
	}
	return fmt.Sprintf("[Repo context: %s (%s) at %s]\n\n", name, br, p)
}
