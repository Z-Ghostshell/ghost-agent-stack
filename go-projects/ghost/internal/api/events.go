package api

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gorilla/websocket"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/events"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func parseEventFilter(r *http.Request) events.Filter {
	q := r.URL.Query()
	f := events.Filter{
		AgentIDs: q["agent_id"],
		ParentID: q.Get("parent_id"),
		Cursor:   q.Get("cursor"),
	}

	for _, k := range q["kind"] {
		f.Kinds = append(f.Kinds, types.EventKind(k))
	}

	if v := q.Get("importance"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			f.MinImportance = types.EventImportance(n)
		}
	}

	if v := q.Get("since"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.Since = t
		}
	}
	if v := q.Get("until"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.Until = t
		}
	}

	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			f.Limit = n
		}
	}

	if q.Get("order") == "desc" {
		f.Order = events.OrderDesc
	}

	return f
}

// queryEvents handles GET /api/events -- historical event queries.
func (s *Server) queryEvents(w http.ResponseWriter, r *http.Request) {
	f := parseEventFilter(r)
	store := s.cp.EventStore()

	evts, nextCursor, err := store.Query(r.Context(), f)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"events":      evts,
		"next_cursor": nextCursor,
	})
}

// streamEventsSSE handles GET /api/events/stream -- SSE real-time stream.
func (s *Server) streamEventsSSE(w http.ResponseWriter, r *http.Request) {
	f := parseEventFilter(r)
	store := s.cp.EventStore()

	ch, unsub := store.Subscribe(r.Context(), f)
	defer unsub()

	flusher, canFlush := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return
			}
			data, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
			if canFlush {
				flusher.Flush()
			}
		case <-r.Context().Done():
			return
		}
	}
}

// streamEventsWS handles GET /ws/events -- WebSocket real-time stream.
func (s *Server) streamEventsWS(w http.ResponseWriter, r *http.Request) {
	f := parseEventFilter(r)
	store := s.cp.EventStore()

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Error("event websocket upgrade failed", "error", err)
		return
	}
	defer func() { _ = conn.Close() }()

	log := slog.With("remote", conn.RemoteAddr(), "endpoint", "ws/events")
	log.Info("event websocket connected", "agent_ids", f.AgentIDs, "kinds", f.Kinds)

	ch, unsub := store.Subscribe(r.Context(), f)
	defer unsub()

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
		case ev, ok := <-ch:
			if !ok {
				return
			}
			data, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
				log.Error("event websocket write error", "error", err)
				return
			}
		case <-closeCh:
			return
		}
	}
}
