package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/agent"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/chanctx"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/dialog"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/session"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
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
	maxAudiosPerMessage = 5
	maxAudioB64Bytes    = 10 * 1024 * 1024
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

// allowedAudioMime lists MIME types accepted for inline user audio (Gemini inlineData).
var allowedAudioMime = map[string]struct{}{
	"audio/wav":       {},
	"audio/x-wav":     {},
	"audio/wave":      {},
	"audio/mpeg":      {},
	"audio/mp3":       {},
	"audio/mp4":       {},
	"audio/m4a":       {},
	"audio/x-m4a":     {},
	"audio/webm":      {},
	"audio/ogg":       {},
	"audio/flac":      {},
	"audio/aac":       {},
	"application/ogg": {},
}

// sanitizeAudio enforces per-message audio limits and MIME allowlist.
func sanitizeAudio(parts []types.AudioPart, log *slog.Logger) []types.AudioPart {
	if len(parts) == 0 {
		return nil
	}
	if len(parts) > maxAudiosPerMessage {
		log.Warn("too many audio clips, truncating", "count", len(parts), "max", maxAudiosPerMessage)
		parts = parts[:maxAudiosPerMessage]
	}
	out := make([]types.AudioPart, 0, len(parts))
	for _, p := range parts {
		if len(p.Data) > maxAudioB64Bytes {
			log.Warn("audio too large, skipping", "size", len(p.Data), "max", maxAudioB64Bytes, "mime", p.MimeType)
			continue
		}
		mt := strings.ToLower(strings.TrimSpace(p.MimeType))
		if mt == "" {
			log.Warn("audio missing mime type, skipping")
			continue
		}
		if _, ok := allowedAudioMime[mt]; !ok {
			log.Warn("audio mime type not allowed, skipping", "mime", mt)
			continue
		}
		p.MimeType = mt
		out = append(out, p)
	}
	return out
}

func (s *Server) websocketHandler(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	ownerSessionID := ""
	if s.sessionSecret != "" {
		token := r.URL.Query().Get("token")
		if token == "" {
			writeJSON(w, http.StatusUnauthorized, errorResp("token required"))
			return
		}
		identity, err := session.Parse(s.sessionSecret, token, id)
		if err != nil {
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
		ownerSessionID = identity.SessionID
	} else {
		ownerSessionID = uuid.NewString()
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

	// The signed session identity survives reconnects and scopes both dialog
	// binding and correlated run delivery to this authenticated app session.
	sessionKey := "ws-" + ownerSessionID
	if s.cp.DialogBinder(id) == nil {
		s.cp.EnsureDialogWiring(id)
	}
	binder := s.cp.DialogBinder(id)
	writer := s.cp.DialogWriter(id)
	ix := s.cp.DialogIndex(id)
	// Agent subscriptions are agent-wide. Track dialogs seen by this socket for
	// legacy run-less clients. Correlated run ownership lives on the server so a
	// replacement socket can receive a run that survived a transport disconnect.
	var socketDialogs sync.Map

	closeCh := make(chan struct{})

	// sendCh carries serialised envelopes from channel.send tool calls.
	// Writing is serialised through the write loop below to avoid concurrent
	// writes to the WebSocket connection. Run terminals are reconciled through
	// the exact-run status endpoint rather than replayed wholesale on reconnect.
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
				Content            string              `json:"content"`
				Type               string              `json:"type,omitempty"`
				Images             []types.ImagePart   `json:"images,omitempty"`
				Audio              []types.AudioPart   `json:"audio,omitempty"`
				RepoContext        *types.RepoContext  `json:"repo_context,omitempty"`
				VaultContext       *types.VaultContext `json:"vault_context,omitempty"`
				NoteRefs           []types.NoteRef     `json:"note_refs,omitempty"`
				FolderRefs         []types.FolderRef   `json:"folder_refs,omitempty"`
				DialogID           string              `json:"dialog_id,omitempty"`
				RunID              string              `json:"run_id,omitempty"`
				SecretSend         bool                `json:"secret_send,omitempty"`
				DisabledToolGroups []string            `json:"disabled_tool_groups,omitempty"`
			}
			if err := json.Unmarshal(msg, &payload); err != nil {
				log.Warn("invalid message format", "error", err)
				continue
			}

			images := sanitizeImages(payload.Images, log)
			audioParts := sanitizeAudio(payload.Audio, log)
			hasMedia := len(images) > 0 || len(audioParts) > 0

			if payload.Type == "greeting" {
				text := strings.TrimSpace(a.GreetingText())
				if text != "" {
					sendGreeting(id, text, sendCh, log)
				}
				continue
			}

			rawContent := strings.TrimSpace(payload.Content)
			storedUser := rawContent
			if payload.SecretSend {
				storedUser = tools.SecretSendUserStub
			}
			dialogID := resolveDialog(binder, dialog.SourceWS, sessionKey, payload.DialogID, log)
			agentContent, disabledGroups, dialogMode := applyDialogMode(
				indexedDialogMode(ix, dialogID),
				rawContent,
				payload.RepoContext,
				payload.VaultContext,
				payload.NoteRefs,
				payload.FolderRefs,
				payload.DisabledToolGroups,
			)

			if !hasMedia && strings.TrimSpace(agentContent) == "" {
				text := strings.TrimSpace(a.GreetingText())
				if text != "" {
					sendGreeting(id, text, sendCh, log)
				}
				continue
			}

			if dialogID != "" {
				socketDialogs.Store(dialogID, struct{}{})
			}
			env := &agent.Envelope{
				AgentID: id,
				RunID:   payload.RunID,
				Message: types.Message{
					Role:      "user",
					Content:   agentContent,
					Images:    images,
					Audio:     audioParts,
					Timestamp: time.Now(),
				},
				ChannelCtx:         chCtx,
				DialogID:           dialogID,
				DialogMode:         dialogMode,
				DisabledToolGroups: disabledGroups,
				SecretSend:         payload.SecretSend,
			}
			registered := payload.RunID == "" || s.websocketRuns.Register(
				payload.RunID, id, dialogID, ownerSessionID, storedUser, time.Now(),
			)
			if registered && payload.SecretSend && payload.RunID != "" {
				s.websocketRuns.MarkSecret(payload.RunID, id, dialogID)
			}
			if !registered || !a.Send(env) {
				if registered && payload.RunID != "" {
					s.websocketRuns.Rollback(payload.RunID, id, dialogID, ownerSessionID)
				}
				log.Warn("run rejected", "run_id", payload.RunID, "dialog_id", dialogID)
				duplicate, err := json.Marshal(&agent.Envelope{
					AgentID:  id,
					RunID:    payload.RunID,
					DialogID: dialogID,
					Type:     "error",
					Done:     true,
					Message: types.Message{
						Role:      "assistant",
						Content:   "This request could not be started because its run ID is already in use.",
						Timestamp: time.Now(),
					},
				})
				if err == nil {
					select {
					case sendCh <- duplicate:
					case <-closeCh:
						return
					}
				}
				continue
			}
			if payload.RunID == "" {
				s.pendingDialogTurns.Store(id, &dialogTurn{runID: "", dialogID: dialogID, content: storedUser, secret: payload.SecretSend, at: time.Now()})
			}
		}
	}()

	// Write loop: agent -> client
	for {
		select {
		case env, ok := <-sub:
			if !ok {
				return
			}
			if env == nil {
				continue
			}
			if env.DialogID == "" {
				continue
			}
			if env.RunID != "" {
				if !s.websocketRuns.Belongs(env.RunID, id, env.DialogID, ownerSessionID) {
					continue
				}
			} else if _, belongs := socketDialogs.Load(env.DialogID); !belongs {
				continue
			}
			if ix != nil {
				if _, err := ix.FindByIDAndKind(env.DialogID, dialog.KindUser); err != nil {
					continue
				}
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
			// Correlated run bookkeeping and persistence are handled by the
			// server observer independently of this transport. Keep only the
			// legacy run-less path local to the socket.
			if env.RunID == "" && env.Type == "transcript" && env.DialogID != "" {
				s.pendingDialogTurns.UpdateContent(id, "", env.DialogID, env.Message.Content)
			}
			if env.RunID == "" && env.Done && env.Type == "" && env.Message.Role == "assistant" && env.DialogID != "" {
				pair := s.pendingDialogTurns.Take(id, "", env.DialogID)
				if pair != nil && writer != nil && ix != nil {
					go func() {
						persistCtx, cancel := context.WithTimeout(context.Background(), dialogPersistTimeout)
						defer cancel()
						unlock := s.dialogPersistence.LockDialog(env.DialogID)
						defer unlock()
						persistDialogTurn(persistCtx, ix, writer, env.DialogID, pair.content, env.Message.Content, log)
					}()
				}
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

func indexedDialogMode(ix *dialog.Index, dialogID string) string {
	if ix == nil || dialogID == "" {
		return dialog.ModeNote
	}
	entry, err := ix.FindByIDAndKind(dialogID, dialog.KindUser)
	if err != nil || entry == nil {
		return dialog.ModeNote
	}
	return dialog.EffectiveMode(entry.Mode)
}

// applyDialogMode enforces a chat dialog on every transport. Chat turns keep
// repo hints, drop vault/note/folder hints, and always disable the vault tool
// group. The returned mode is what the agent loop uses to pick the prompt.
func applyDialogMode(mode, raw string, repo *types.RepoContext, vault *types.VaultContext, refs []types.NoteRef, folders []types.FolderRef, groups []string) (string, []string, string) {
	if dialog.EffectiveMode(mode) != dialog.ModeChat {
		return prependContextHints(raw, repo, vault, refs, folders), groups, dialog.ModeNote
	}
	return prependContextHints(raw, repo, nil, nil, nil), ensureDisabledGroup(groups, disabledToolGroupVault), dialog.ModeChat
}

func ensureDisabledGroup(groups []string, group string) []string {
	for _, existing := range groups {
		if existing == group {
			out := make([]string, len(groups))
			copy(out, groups)
			return out
		}
	}
	out := make([]string, 0, len(groups)+1)
	out = append(out, groups...)
	out = append(out, group)
	return out
}

const disabledToolGroupVault = "vault"

func prependContextHints(raw string, repo *types.RepoContext, vault *types.VaultContext, refs []types.NoteRef, folders []types.FolderRef) string {
	var b strings.Builder
	if hint := formatRepoContextHint(repo); hint != "" {
		b.WriteString(hint)
	}
	if hint := formatVaultContextHint(vault); hint != "" {
		b.WriteString(hint)
	}
	if hint := formatNoteRefsHint(refs); hint != "" {
		b.WriteString(hint)
	}
	if hint := formatFolderRefsHint(folders); hint != "" {
		b.WriteString(hint)
	}
	b.WriteString(raw)
	return b.String()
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

func formatVaultContextHint(c *types.VaultContext) string {
	if c == nil {
		return ""
	}
	path := strings.TrimSpace(c.Path)
	if path == "" {
		return ""
	}
	col := strings.TrimSpace(c.Collection)
	if col == "" {
		col = "unknown"
	}
	role := strings.TrimSpace(c.Role)
	if role == "" {
		role = "target"
	}
	var notes []string
	if c.DraftStale {
		notes = append(notes, "stale draft — discard in Pending before editing")
	} else if c.HasDraft {
		notes = append(notes, "staged draft exists")
	}
	suffix := ""
	if len(notes) > 0 {
		suffix = "; " + strings.Join(notes, "; ")
	}
	return fmt.Sprintf("[Vault %s: %s (collection: %s%s)]\n\n", role, path, col, suffix)
}

func formatNoteRefsHint(refs []types.NoteRef) string {
	if len(refs) == 0 {
		return ""
	}
	parts := make([]string, 0, len(refs))
	for _, ref := range refs {
		path := strings.TrimSpace(ref.Path)
		if path == "" {
			continue
		}
		col := strings.TrimSpace(ref.Collection)
		if col != "" {
			parts = append(parts, fmt.Sprintf("%s (%s)", path, col))
		} else {
			parts = append(parts, path)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return fmt.Sprintf("[Note refs: %s]\n\n", strings.Join(parts, ", "))
}

// Defensive bounds on client-supplied folder listings. The client is the user's
// own app and already caps these, so these only stop a malformed payload from
// crowding out the conversation.
const (
	maxFolderRefsPerMessage = 5
	maxFolderNamesPerRef    = 60
	maxFolderNameLen        = 120
)

// plural returns "" for 1 and "s" otherwise, so counts read naturally.
func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// clampNames trims blanks, drops overlong entries, and caps the list length.
func clampNames(names []string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" || len(n) > maxFolderNameLen {
			continue
		}
		out = append(out, n)
		if len(out) >= maxFolderNamesPerRef {
			break
		}
	}
	return out
}

// formatFolderRefsHint renders @-mentioned folders as a one-line map per folder.
// Like formatNoteRefsHint this passes names only — never file contents — so the
// agent can aim syscall.vault.read instead of guessing paths.
//
// A folder whose contents were not listed (in flight, failed, or too large to
// inline) reports its count and names the tool to call. Partial lists are never
// emitted: a truncated listing costs tokens and still reads to the model as the
// whole folder.
func formatFolderRefsHint(refs []types.FolderRef) string {
	if len(refs) == 0 {
		return ""
	}
	if len(refs) > maxFolderRefsPerMessage {
		refs = refs[:maxFolderRefsPerMessage]
	}
	// One bracketed line per folder, like the repo/vault/note hints. A single
	// joined line would be ambiguous: the per-folder detail already contains
	// both "; " and ", " as separators.
	var out strings.Builder
	for _, ref := range refs {
		// Normalize so "notes/proj" and "notes/proj/" render identically.
		path := strings.TrimRight(strings.TrimSpace(ref.Path), "/")
		if path == "" {
			continue
		}
		var detail strings.Builder
		if col := strings.TrimSpace(ref.Collection); col != "" {
			fmt.Fprintf(&detail, "collection: %s; ", col)
		}

		files := clampNames(ref.Files)
		subfolders := clampNames(ref.Subfolders)

		switch {
		case !ref.Listed:
			if ref.TotalFiles > 0 {
				fmt.Fprintf(&detail, "%d file%s", ref.TotalFiles, plural(ref.TotalFiles))
			} else {
				detail.WriteString("contents")
			}
			fmt.Fprintf(&detail, " not listed — call syscall.vault.list with prefix %q", path+"/")
		case len(files) == 0 && len(subfolders) == 0:
			detail.WriteString("empty")
		default:
			fmt.Fprintf(&detail, "%d file%s", len(files), plural(len(files)))
			if len(files) > 0 {
				fmt.Fprintf(&detail, ": %s", strings.Join(files, ", "))
			}
			if len(subfolders) > 0 {
				withSlash := make([]string, 0, len(subfolders))
				for _, s := range subfolders {
					withSlash = append(withSlash, strings.TrimRight(s, "/")+"/")
				}
				fmt.Fprintf(&detail, "; %d subfolder%s (not expanded): %s",
					len(withSlash), plural(len(withSlash)), strings.Join(withSlash, ", "))
			}
		}
		fmt.Fprintf(&out, "[Folder ref: %s/ (%s)]\n\n", path, detail.String())
	}
	return out.String()
}
