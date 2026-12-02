package api

import (
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/agent"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestWebsocketRunRegistryScopesRunIDsByAgentAndOwner(t *testing.T) {
	var runs websocketRunRegistry
	now := time.Now()
	if !runs.Register("run-1", "agent-1", "dialog-1", "session-1", "hello", now) {
		t.Fatal("first run registration failed")
	}
	if !runs.Register("run-1", "agent-2", "dialog-2", "session-2", "hi", now) {
		t.Fatal("same run id for another agent was rejected")
	}
	if runs.Register("run-1", "agent-1", "dialog-1", "session-2", "duplicate", now) {
		t.Fatal("duplicate retained run id was accepted")
	}
	if !runs.Belongs("run-1", "agent-1", "dialog-1", "session-1") {
		t.Fatal("owner session cannot access its run")
	}
	if runs.Belongs("run-1", "agent-1", "dialog-1", "session-2") {
		t.Fatal("another session can access the run")
	}
}

func TestWebsocketRunRegistryRetainsTerminalForOwnerReplay(t *testing.T) {
	var runs websocketRunRegistry
	now := time.Now()
	runs.Register("run-1", "agent-1", "dialog-1", "session-1", "hello", now)
	env := &agent.Envelope{
		AgentID: "agent-1", RunID: "run-1", DialogID: "dialog-1",
		Done: true, Message: types.Message{Role: "assistant", Content: "world"},
	}
	run, ok := runs.Finalize(env, now.Add(time.Second))
	if !ok || run.userContent != "hello" {
		t.Fatalf("Finalize() = (%+v, %v), want stored turn", run, ok)
	}
	if _, duplicate := runs.Finalize(env, now.Add(2*time.Second)); duplicate {
		t.Fatal("duplicate terminal was accepted")
	}
	if got := runs.Terminal("run-1", "agent-1", "dialog-1", "session-2", now); got != nil {
		t.Fatal("terminal replay leaked to another session")
	}
	got := runs.Terminal("run-1", "agent-1", "dialog-1", "session-1", now)
	if got == nil || got.Message.Content != "world" {
		t.Fatalf("owner terminal = %+v, want final envelope", got)
	}
}

func TestWebsocketRunRegistryRollbackAndExpiry(t *testing.T) {
	runs := websocketRunRegistry{retention: time.Second}
	now := time.Now()
	runs.Register("run-1", "agent-1", "dialog-1", "session-1", "hello", now)
	runs.Rollback("run-1", "agent-1", "dialog-1", "session-2")
	if !runs.Belongs("run-1", "agent-1", "dialog-1", "session-1") {
		t.Fatal("wrong owner rolled back run")
	}
	runs.Rollback("run-1", "agent-1", "dialog-1", "session-1")
	if runs.Belongs("run-1", "agent-1", "dialog-1", "session-1") {
		t.Fatal("exact rollback retained run")
	}

	runs.Register("run-2", "agent-1", "dialog-1", "session-1", "hello", now)
	runs.Finalize(&agent.Envelope{
		AgentID: "agent-1", RunID: "run-2", DialogID: "dialog-1",
		Type: "cancelled", Done: true, Message: types.Message{Role: "assistant"},
	}, now)
	if got := runs.Terminal("run-2", "agent-1", "dialog-1", "session-1", now.Add(2*time.Second)); got != nil {
		t.Fatal("expired terminal was retained")
	}
	if !runs.Register("run-2", "agent-1", "dialog-1", "session-1", "again", now.Add(2*time.Second)) {
		t.Fatal("expired run id was not reusable")
	}
}

func TestWebsocketRunRegistryExpiresOrphanedActiveRun(t *testing.T) {
	runs := websocketRunRegistry{retention: time.Hour, activeRetention: time.Second}
	now := time.Now()
	if !runs.Register("run-1", "agent-1", "dialog-1", "session-1", "hello", now) {
		t.Fatal("run registration failed")
	}
	if runs.Belongs("run-1", "agent-1", "dialog-1", "session-1") == false {
		t.Fatal("fresh active run was not retained")
	}
	if got := runs.Terminal("run-1", "agent-1", "dialog-1", "session-1", now.Add(2*time.Second)); got != nil {
		t.Fatal("expired active run unexpectedly had a terminal")
	}
	if runs.Belongs("run-1", "agent-1", "dialog-1", "session-1") {
		t.Fatal("expired active run was retained")
	}
	if !runs.Register("run-1", "agent-1", "dialog-1", "session-1", "again", now.Add(2*time.Second)) {
		t.Fatal("expired active run ID was not reusable")
	}
}

func TestRunTerminalClassification(t *testing.T) {
	cases := []struct {
		name string
		env  *agent.Envelope
		want bool
	}{
		{"normal", &agent.Envelope{Done: true, Message: types.Message{Role: "assistant"}}, true},
		{"cancelled", &agent.Envelope{Type: "cancelled", Done: true}, true},
		{"error", &agent.Envelope{Type: "error", Done: true}, true},
		{"side channel", &agent.Envelope{Type: "canvas_card", Done: true}, false},
		{"partial", &agent.Envelope{Message: types.Message{Role: "assistant"}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isRunTerminal(tc.env); got != tc.want {
				t.Fatalf("isRunTerminal() = %v, want %v", got, tc.want)
			}
		})
	}
}
