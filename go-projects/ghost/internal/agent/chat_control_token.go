package agent

import (
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const (
	// ChatControlTokenWhisper is the exact user text that triggers a manual whisper wake.
	ChatControlTokenWhisper = "<<whisper>>"

	// ChatControlWhisperWakeMessage is the synthetic activation line for manual whisper
	// (distinct from heartbeat tick defaults for logs/traces).
	ChatControlWhisperWakeMessage = "You were activated by a manual whisper (chat control token). Process your task queue."
)

// rewriteChatControlToken returns env unchanged unless the message is a lone,
// text-only <<whisper>> token (trimmed exact match). On match it returns a new
// envelope that reuses the internal whisper wake path without mutating the input.
func rewriteChatControlToken(env *Envelope) *Envelope {
	if env == nil {
		return nil
	}
	if env.Message.Role != "user" {
		return env
	}
	if len(env.Message.Images) > 0 || len(env.Message.Audio) > 0 {
		return env
	}
	if strings.TrimSpace(env.Message.Content) != ChatControlTokenWhisper {
		return env
	}
	return &Envelope{
		AgentID:            "whisper",
		Done:               env.Done,
		Type:               env.Type,
		DisabledToolGroups: env.DisabledToolGroups,
		ChannelCtx:         env.ChannelCtx,
		ControlToken:       "whisper",
		DialogID:           env.DialogID,
		DialogMode:         env.DialogMode,
		Message: types.Message{
			Role:      "user",
			Content:   ChatControlWhisperWakeMessage,
			Timestamp: env.Message.Timestamp,
		},
	}
}
