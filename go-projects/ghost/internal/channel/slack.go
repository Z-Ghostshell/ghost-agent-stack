package channel

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/agent"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/chanctx"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/control"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/dialog"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"
	"github.com/slack-go/slack/socketmode"
)

// SlackConfig holds configuration for the Slack channel.
type SlackConfig struct {
	BotToken string // xoxb-...
	AppToken string // xapp-...
	AgentID  string
}

// SlackChannel bridges Slack to the ghost agent system via Socket Mode.
// Socket Mode uses an outbound WebSocket from our app to Slack,
// so no public URL or ngrok tunnel is required.
type SlackChannel struct {
	cfg    SlackConfig
	cp     *control.Plane
	api    *slack.Client
	client *socketmode.Client
	log    *slog.Logger

	// threadAgent maps (channelID:threadTS) to the agent ID that should handle that thread.
	// Empty threadTS means channel root. Guarded by threadMu.
	threadAgent map[string]string
	threadMu    sync.RWMutex
}

func NewSlackChannel(cfg SlackConfig, cp *control.Plane) *SlackChannel {
	if cfg.AgentID == "" {
		cfg.AgentID = "slack-agent"
	}

	api := slack.New(
		cfg.BotToken,
		slack.OptionAppLevelToken(cfg.AppToken),
	)

	client := socketmode.New(api)

	return &SlackChannel{
		cfg:         cfg,
		cp:          cp,
		api:         api,
		client:      client,
		log:         slog.With("channel", "slack"),
		threadAgent: make(map[string]string),
	}
}

func (s *SlackChannel) Name() string { return "slack" }

// Start connects to Slack via Socket Mode and processes events.
// Blocks until ctx is cancelled.
func (s *SlackChannel) Start(ctx context.Context) error {
	s.log.Info("slack channel starting (socket mode)", "agent_id", s.cfg.AgentID)
	s.ensureAgent(ctx)

	go s.handleEvents(ctx)

	return s.client.RunContext(ctx)
}

func (s *SlackChannel) Stop() error {
	s.log.Info("slack channel stopped")
	return nil
}

func (s *SlackChannel) handleEvents(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case evt, ok := <-s.client.Events:
			if !ok {
				return
			}
			s.dispatch(ctx, evt)
		}
	}
}

func (s *SlackChannel) dispatch(ctx context.Context, evt socketmode.Event) {
	switch evt.Type {
	case socketmode.EventTypeConnecting:
		s.log.Info("connecting to slack")
	case socketmode.EventTypeConnected:
		s.log.Info("connected to slack")
	case socketmode.EventTypeConnectionError:
		s.log.Error("slack connection error", "error", evt.Data)
	case socketmode.EventTypeEventsAPI:
		s.handleEventsAPI(ctx, evt)
	case socketmode.EventTypeSlashCommand:
		go s.handleSlashCommand(ctx, evt)
	case socketmode.EventTypeInteractive:
		s.client.Ack(*evt.Request)
	default:
		s.log.Debug("unhandled socket mode event", "type", evt.Type)
	}
}

func (s *SlackChannel) handleEventsAPI(ctx context.Context, evt socketmode.Event) {
	eventsAPI, ok := evt.Data.(slackevents.EventsAPIEvent)
	if !ok {
		s.log.Warn("unexpected events api payload type")
		return
	}

	s.client.Ack(*evt.Request)

	switch eventsAPI.Type {
	case slackevents.CallbackEvent:
		s.handleCallback(ctx, eventsAPI)
	default:
		s.log.Debug("unhandled events api type", "type", eventsAPI.Type)
	}
}

func (s *SlackChannel) handleCallback(ctx context.Context, evt slackevents.EventsAPIEvent) {
	switch ev := evt.InnerEvent.Data.(type) {
	case *slackevents.AppMentionEvent:
		s.log.Debug("app_mention", "user", ev.User, "channel", ev.Channel, "text", ev.Text)
		go s.routeToAgent(ev.Channel, ev.TimeStamp, stripMention(ev.Text))
	case *slackevents.MessageEvent:
		if ev.ChannelType == "im" && ev.BotID == "" && ev.SubType == "" {
			s.log.Debug("dm", "user", ev.User, "text", ev.Text)
			go s.routeToAgent(ev.Channel, ev.TimeStamp, ev.Text)
		}
	default:
		s.log.Debug("unhandled callback event", "type", evt.InnerEvent.Type)
	}
}

func threadKey(channelID, threadTS string) string {
	return channelID + ":" + threadTS
}

func (s *SlackChannel) getThreadAgent(channelID, threadTS string) string {
	s.threadMu.RLock()
	defer s.threadMu.RUnlock()
	if id, ok := s.threadAgent[threadKey(channelID, threadTS)]; ok {
		return id
	}
	return s.cfg.AgentID
}

func (s *SlackChannel) setThreadAgent(channelID, threadTS, agentID string) {
	s.threadMu.Lock()
	defer s.threadMu.Unlock()
	s.threadAgent[threadKey(channelID, threadTS)] = agentID
}

func (s *SlackChannel) routeToAgent(slackChannel, threadTS, text string) {
	msgRef := slack.NewRefToMessage(slackChannel, threadTS)
	if err := s.api.AddReaction("eyes", msgRef); err != nil {
		s.log.Warn("failed to add eyes reaction", "error", err)
	}
	defer func() {
		if err := s.api.RemoveReaction("eyes", msgRef); err != nil {
			s.log.Debug("failed to remove eyes reaction", "error", err)
		}
	}()

	agentID := s.getThreadAgent(slackChannel, threadTS)
	a, ok := s.cp.GetAgent(agentID)
	if !ok {
		s.log.Error("slack agent not found, creating", "agent_id", agentID)
		s.ensureAgent(context.Background())
		a, ok = s.cp.GetAgent(agentID)
		if !ok {
			// Fall back to default agent if the bound agent was removed
			agentID = s.cfg.AgentID
			a, ok = s.cp.GetAgent(agentID)
			if !ok {
				s.log.Error("failed to create slack agent")
				return
			}
		}
	}

	sub := a.Subscribe()
	defer a.Unsubscribe(sub)

	var channelUsed atomic.Bool
	sendMessage := func(text string) error {
		channelUsed.Store(true)
		opts := []slack.MsgOption{
			slack.MsgOptionText(text, false),
		}
		if threadTS != "" {
			opts = append(opts, slack.MsgOptionTS(threadTS))
		}
		_, _, err := s.api.PostMessage(slackChannel, opts...)
		return err
	}
	var handoff func(string, string) error
	handoff = func(targetAgentID string, summary string) error {
		targetAgent, ok := s.cp.GetAgent(targetAgentID)
		if !ok {
			return fmt.Errorf("agent %q not found", targetAgentID)
		}
		s.setThreadAgent(slackChannel, threadTS, targetAgentID)
		msg := summary
		if msg == "" {
			msg = fmt.Sprintf("Switched to **%s**.", targetAgentID)
		}
		if err := sendMessage(msg); err != nil {
			return err
		}
		// Inject the handoff summary into the new agent's inbox so it can act on it
		// immediately instead of waiting for the next user message.
		ctxForTarget := &chanctx.ChannelContext{SendMessage: sendMessage, Handoff: handoff}
		injectMsg := summary
		if injectMsg == "" {
			injectMsg = "You have been handed the conversation. The user may send a follow-up message."
		}
		go func() {
			targetAgent.Send(&agent.Envelope{
				AgentID: targetAgentID,
				Message: types.Message{
					Role:      "user",
					Content:   injectMsg,
					Timestamp: time.Now(),
				},
				ChannelCtx: ctxForTarget,
			})
		}()
		return nil
	}
	chCtx := &chanctx.ChannelContext{
		SendMessage: sendMessage,
		Handoff:     handoff,
	}

	dialogID := s.resolveDialogID(agentID, slackChannel, threadTS)

	a.Send(&agent.Envelope{
		AgentID: agentID,
		Message: types.Message{
			Role:      "user",
			Content:   text,
			Timestamp: time.Now(),
		},
		ChannelCtx: chCtx,
		DialogID:   dialogID,
	})

	var parts []string
	var attachments []types.Attachment
	var assistantFinal string
	for env := range sub {
		if env == nil || env.DialogID != dialogID {
			continue
		}
		switch env.Message.Role {
		case "assistant":
			if env.Message.Content != "" {
				parts = append(parts, env.Message.Content)
			}
			attachments = append(attachments, env.Message.Attachments...)
			if env.Done {
				assistantFinal = env.Message.Content
			}
		case "tool":
			if env.Message.ToolName != "channel.send" {
				parts = append(parts, fmt.Sprintf("```\n%s\n```", env.Message.Content))
			}
		}
		if env.Done {
			break
		}
	}

	if dialogID != "" {
		s.persistSlackDialogTurn(agentID, dialogID, text, assistantFinal)
	}

	// Fallback: auto-post only if the agent didn't use syscall.channel.send.
	if !channelUsed.Load() {
		if len(parts) == 0 && len(attachments) == 0 {
			return
		}
		if len(parts) > 0 {
			reply := strings.Join(parts, "\n\n")
			opts := []slack.MsgOption{
				slack.MsgOptionText(reply, false),
			}
			if threadTS != "" {
				opts = append(opts, slack.MsgOptionTS(threadTS))
			}
			if _, _, err := s.api.PostMessage(slackChannel, opts...); err != nil {
				s.log.Error("failed to post slack message", "error", err, "channel", slackChannel)
			}
		}
	}

	for _, att := range attachments {
		s.uploadAttachment(slackChannel, threadTS, att)
	}
}

// resolveDialogID asks the per-agent dialog binder for the live dialog
// matching this Slack thread, or lazy-creates one. Returns "" when dialogs
// are disabled for the agent (no binder configured).
//
// The session_key is "slack-<channel>:<threadTS>" so all messages in the
// same thread reuse the same dialog. Slack does not propagate an explicit
// dialog id today; only WS/SSE clients do.
func (s *SlackChannel) resolveDialogID(agentID, slackChannel, threadTS string) string {
	binder := s.cp.DialogBinder(agentID)
	if binder == nil {
		return ""
	}
	sessionKey := "slack-" + slackChannel + ":" + threadTS
	entry, err := binder.Resolve(dialog.SourceSlack, sessionKey, "")
	if err != nil {
		s.log.Warn("dialog: slack resolve failed", "agent_id", agentID, "session_key", sessionKey, "error", err)
		return ""
	}
	return entry.ID
}

// persistSlackDialogTurn bumps the index turn counter and best-effort upserts
// the (user, assistant) pair into GhostVault. Errors are logged only; the
// reply has already gone to Slack.
func (s *SlackChannel) persistSlackDialogTurn(agentID, dialogID, user, assistant string) {
	ix := s.cp.DialogIndex(agentID)
	writer := s.cp.DialogWriter(agentID)
	if ix == nil {
		return
	}
	now := time.Now()
	turnN, err := ix.BumpTurn(dialogID, user, now)
	if err != nil {
		s.log.Warn("dialog: slack bump turn", "dialog_id", dialogID, "error", err)
		return
	}
	revert := func(reason string, upsertErr error) {
		if rerr := ix.RevertTurn(dialogID); rerr != nil {
			s.log.Warn("dialog: slack revert turn after failed persist", "dialog_id", dialogID, "turn", turnN, "reason", reason, "revert_error", rerr, "error", upsertErr)
			return
		}
		if upsertErr != nil {
			s.log.Warn("dialog: slack vault upsert", "dialog_id", dialogID, "turn", turnN, "error", upsertErr)
			return
		}
		s.log.Warn("dialog: slack skip vault persist", "dialog_id", dialogID, "turn", turnN, "reason", reason)
	}
	if writer == nil || !writer.Configured() {
		revert("vault writer not configured", nil)
		return
	}
	entry, err := ix.FindByID(dialogID)
	if err != nil {
		revert("re-read entry failed", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := writer.UpsertTurn(ctx, dialogID, turnN, now, user, assistant, entry.ExpiresAt); err != nil {
		revert("vault upsert failed", err)
		return
	}
	if turnN > 1 {
		if err := writer.RefreshDialogExpiry(ctx, dialogID, entry.ExpiresAt); err != nil {
			s.log.Warn("dialog: slack vault refresh expiry", "dialog_id", dialogID, "error", err)
		}
	}
}

// uploadAttachment reads a file from the workspace volume and uploads it to Slack.
// Only files under /mnt/workspace/ are allowed for security. Attachments that
// already carry their bytes inline (workspace on a remote toolbox-server) skip
// the local read.
func (s *SlackChannel) uploadAttachment(channel, threadTS string, att types.Attachment) {
	data := att.Content
	if len(data) == 0 {
		clean := filepath.Clean(att.FilePath)
		if !strings.HasPrefix(clean, "/mnt/workspace/") {
			s.log.Warn("refusing to upload file outside workspace", "path", att.FilePath)
			return
		}

		var err error
		data, err = os.ReadFile(clean)
		if err != nil {
			s.log.Warn("failed to read attachment file", "path", clean, "error", err)
			return
		}
	}

	if _, err := s.api.UploadFile(slack.UploadFileParameters{
		Reader:          bytes.NewReader(data),
		FileSize:        len(data),
		Filename:        att.FileName,
		Channel:         channel,
		ThreadTimestamp: threadTS,
	}); err != nil {
		s.log.Error("failed to upload file to slack", "file", att.FileName, "error", err)
	}
}

func (s *SlackChannel) ensureAgent(ctx context.Context) {
	if _, ok := s.cp.GetAgent(s.cfg.AgentID); ok {
		return
	}
	_, err := s.cp.CreateAgent(ctx, types.AgentConfig{
		ID:   s.cfg.AgentID,
		Name: s.cfg.AgentID,
	})
	if err != nil {
		s.log.Error("failed to create slack agent", "error", err)
	}
}

// handleSlashCommand processes slash commands (e.g. /ghost switch <agent_id>, /ghost list).
func (s *SlackChannel) handleSlashCommand(ctx context.Context, evt socketmode.Event) {
	s.client.Ack(*evt.Request)

	cmd, ok := evt.Data.(slack.SlashCommand)
	if !ok {
		s.log.Warn("slash command payload not SlashCommand", "type", fmt.Sprintf("%T", evt.Data))
		return
	}

	text := strings.TrimSpace(cmd.Text)
	channelID := cmd.ChannelID
	// Slack slash command payload may not include thread_ts; use "" so binding applies to channel root.
	threadTS := ""

	switch {
	case text == "list":
		agents := s.cp.ListAgents()
		if len(agents) == 0 {
			_, _, _ = s.api.PostMessage(channelID, slack.MsgOptionText("No agents available.", false))
			return
		}
		var ids []string
		for _, a := range agents {
			ids = append(ids, a.ID)
		}
		msg := "Available agents: " + strings.Join(ids, ", ") + "\nUse `/ghost switch <agent_id>` to switch."
		_, _, _ = s.api.PostMessage(channelID, slack.MsgOptionText(msg, false))
	case strings.HasPrefix(text, "switch "):
		agentID := strings.TrimSpace(strings.TrimPrefix(text, "switch "))
		if agentID == "" {
			_, _, _ = s.api.PostMessage(channelID, slack.MsgOptionText("Usage: /ghost switch <agent_id>", false))
			return
		}
		if _, ok := s.cp.GetAgent(agentID); !ok {
			_, _, _ = s.api.PostMessage(channelID, slack.MsgOptionText(fmt.Sprintf("Agent %q not found. Use /ghost list to see available agents.", agentID), false))
			return
		}
		s.setThreadAgent(channelID, threadTS, agentID)
		_, _, _ = s.api.PostMessage(channelID, slack.MsgOptionText(fmt.Sprintf("Switched this conversation to **%s**.", agentID), false))
	default:
		_, _, _ = s.api.PostMessage(channelID, slack.MsgOptionText("Usage: /ghost switch <agent_id> or /ghost list", false))
	}
}

func stripMention(text string) string {
	if idx := strings.Index(text, "> "); idx != -1 && strings.HasPrefix(text, "<@") {
		return strings.TrimSpace(text[idx+2:])
	}
	if strings.HasPrefix(text, "<@") {
		if idx := strings.Index(text, ">"); idx != -1 {
			return strings.TrimSpace(text[idx+1:])
		}
	}
	return text
}
