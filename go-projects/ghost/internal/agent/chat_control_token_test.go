package agent

import (
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/chanctx"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestRewriteChatControlToken(t *testing.T) {
	ts := time.Date(2026, 5, 16, 12, 0, 0, 0, time.UTC)

	type tc struct {
		name        string
		env         *Envelope
		wantAgentID string
		wantContent string
		wantToken   string
		samePtr     bool // if true, expect got == env (no allocation)
	}

	cases := []tc{
		{
			name: "nil",
			env:  nil,
		},
		{
			name: "exact_whisper",
			env: &Envelope{
				AgentID: "user-1",
				Message: types.Message{Role: "user", Content: "<<whisper>>", Timestamp: ts},
			},
			wantAgentID: "whisper",
			wantContent: ChatControlWhisperWakeMessage,
			wantToken:   "whisper",
		},
		{
			name: "whisper_trimmed",
			env: &Envelope{
				AgentID: "user-1",
				Message: types.Message{Role: "user", Content: "  <<whisper>>  \n", Timestamp: ts},
			},
			wantAgentID: "whisper",
			wantContent: ChatControlWhisperWakeMessage,
			wantToken:   "whisper",
		},
		{
			name: "prefix_extra_text",
			env: &Envelope{
				AgentID: "user-1",
				Message: types.Message{Role: "user", Content: "<<whisper>> more", Timestamp: ts},
			},
			samePtr: true,
		},
		{
			name: "suffix_only",
			env: &Envelope{
				AgentID: "user-1",
				Message: types.Message{Role: "user", Content: "x<<whisper>>", Timestamp: ts},
			},
			samePtr: true,
		},
		{
			name: "wrong_case",
			env: &Envelope{
				AgentID: "user-1",
				Message: types.Message{Role: "user", Content: "<<Whisper>>", Timestamp: ts},
			},
			samePtr: true,
		},
		{
			name: "newline_inside",
			env: &Envelope{
				AgentID: "user-1",
				Message: types.Message{Role: "user", Content: "<<whis\nper>>", Timestamp: ts},
			},
			samePtr: true,
		},
		{
			name: "with_images",
			env: &Envelope{
				AgentID: "user-1",
				Message: types.Message{
					Role: "user", Content: "<<whisper>>", Timestamp: ts,
					Images: []types.ImagePart{{Data: "a", MimeType: "image/png"}},
				},
			},
			samePtr: true,
		},
		{
			name: "with_audio",
			env: &Envelope{
				AgentID: "user-1",
				Message: types.Message{
					Role: "user", Content: "<<whisper>>", Timestamp: ts,
					Audio: []types.AudioPart{{Data: "a", MimeType: "audio/wav"}},
				},
			},
			samePtr: true,
		},
		{
			name: "assistant_role",
			env: &Envelope{
				AgentID: "user-1",
				Message: types.Message{Role: "assistant", Content: "<<whisper>>", Timestamp: ts},
			},
			samePtr: true,
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got := rewriteChatControlToken(tt.env)
			if tt.env == nil {
				if got != nil {
					t.Fatalf("got %#v want nil", got)
				}
				return
			}
			if tt.samePtr {
				if got != tt.env {
					t.Fatalf("expected same envelope pointer, got different")
				}
				return
			}
			if got == nil {
				t.Fatal("got nil")
				return
			}
			if got == tt.env {
				t.Fatal("expected new envelope for rewrite")
			}
			if got.AgentID != tt.wantAgentID {
				t.Fatalf("AgentID: got %q want %q", got.AgentID, tt.wantAgentID)
			}
			if got.Message.Content != tt.wantContent {
				t.Fatalf("Content: got %q want %q", got.Message.Content, tt.wantContent)
			}
			if got.ControlToken != tt.wantToken {
				t.Fatalf("ControlToken: got %q want %q", got.ControlToken, tt.wantToken)
			}
			if !got.Message.Timestamp.Equal(ts) {
				t.Fatalf("Timestamp not preserved")
			}
		})
	}
}

func TestRewriteChatControlTokenPreservesChannelCtx(t *testing.T) {
	ts := time.Now()
	dummyCtx := &chanctx.ChannelContext{}
	env := &Envelope{
		AgentID:            "slack-user",
		ChannelCtx:         dummyCtx,
		Type:               "x",
		Done:               true,
		DisabledToolGroups: []string{"vault"},
		DialogID:           "dialog-1",
		DialogMode:         "chat",
		Message:            types.Message{Role: "user", Content: "<<whisper>>", Timestamp: ts},
	}
	got := rewriteChatControlToken(env)
	if got.ChannelCtx != dummyCtx {
		t.Fatal("ChannelCtx not preserved")
	}
	if got.Type != "x" || got.Done != true {
		t.Fatal("Type/Done not preserved")
	}
	if len(got.DisabledToolGroups) != 1 || got.DisabledToolGroups[0] != "vault" || got.DialogID != "dialog-1" || got.DialogMode != "chat" {
		t.Fatal("DisabledToolGroups/DialogID/DialogMode not preserved")
	}
}
