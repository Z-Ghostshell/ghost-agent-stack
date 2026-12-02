package api

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/gorilla/websocket"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/chat"
)

// channelWebSocket handles GET /ws/channels/{name} -- read-only WebSocket
// that streams all messages from a shared channel with sender attribution.
func (s *Server) channelWebSocket(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	name := chat.NormalizeChannelName(r.PathValue("name"))
	if name == "" {
		http.Error(w, "channel name required", http.StatusBadRequest)
		return
	}

	hub := s.cp.ChatHub()
	if hub == nil {
		http.Error(w, "chat not available", http.StatusServiceUnavailable)
		return
	}

	sub, err := hub.Subscribe(name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Error("channel websocket upgrade failed", "error", err)
		hub.Unsubscribe(name, sub)
		return
	}
	defer func() {
		hub.Unsubscribe(name, sub)
		_ = conn.Close()
	}()

	log := slog.With("remote", conn.RemoteAddr(), "channel", name)
	log.Info("channel websocket connected")

	closeCh := make(chan struct{})
	go func() {
		defer close(closeCh)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	for {
		select {
		case msg, ok := <-sub.C:
			if !ok {
				return
			}
			data, err := json.Marshal(msg)
			if err != nil {
				continue
			}
			if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
				log.Error("channel websocket write error", "error", err)
				return
			}
		case <-closeCh:
			return
		}
	}
}

// listChannels handles GET /api/channels -- returns all shared channels.
func (s *Server) listChannels(w http.ResponseWriter, r *http.Request) {
	hub := s.cp.ChatHub()
	if hub == nil {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
		return
	}

	channels := hub.ListAllChannels()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(channels)
}
