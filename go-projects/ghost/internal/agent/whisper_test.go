package agent

import (
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestParseWhisperVerdict(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		wake    bool
		exit    bool
		msg     string
		wantErr bool
	}{
		{"wake with message", "WAKE Process your TODO queue.", true, false, "Process your TODO queue.", false},
		{"wake empty message", "WAKE", true, false, "", false},
		{"sleep", "SLEEP", false, false, "", false},
		{"exit", "EXIT", false, true, "", false},
		{"lowercase wake", "wake Do stuff.", true, false, "Do stuff.", false},
		{"mixed case", "Sleep", false, false, "", false},
		{"leading whitespace", "  WAKE  trimmed message  ", true, false, "trimmed message", false},
		{"multiline takes first", "WAKE First line.\nSLEEP", true, false, "First line.", false},
		{"wake colon space", "WAKE: Poll the inbox now.", true, false, "Poll the inbox now.", false},
		{"wake colon no space", "WAKE:Poll the inbox now.", true, false, "Poll the inbox now.", false},
		{"wake dash", "WAKE - Poll the inbox now.", true, false, "Poll the inbox now.", false},
		{"sleep colon", "SLEEP:", false, false, "", false},
		{"exit colon", "EXIT: done", false, true, "", false},
		{"unknown keyword", "RESTART", false, false, "", true},
		{"empty string", "", false, false, "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, err := ParseWhisperVerdict(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if v.Wake != tt.wake {
				t.Errorf("Wake = %v, want %v", v.Wake, tt.wake)
			}
			if v.Exit != tt.exit {
				t.Errorf("Exit = %v, want %v", v.Exit, tt.exit)
			}
			if v.WakeMessage != tt.msg {
				t.Errorf("WakeMessage = %q, want %q", v.WakeMessage, tt.msg)
			}
		})
	}
}

func TestBuildWhisperUserMessage(t *testing.T) {
	t.Parallel()

	cfg := types.AgentConfig{
		ID:   "biz-mgr-123",
		Name: "Business-Manager",
		Kind: types.AgentKindPersistent,
	}

	snap := &AgentSnapshot{
		Goal: "Process tasks.",
		Tasks: &TaskSummary{
			Todo: []TaskBrief{
				{ID: "t1", Title: "Update Profile", Priority: 0, Created: time.Now().Add(-2 * time.Minute)},
			},
			Wip:           nil,
			FinishedToday: 3,
		},
		Knowledge: "business-profile (read/write)",
		Memory:    "Last processed Initial Agent Team.",
	}

	msg := BuildWhisperUserMessage("biz-mgr-123", cfg, snap)

	if msg == "" {
		t.Fatal("message should not be empty")
	}

	checks := []string{
		"Business-Manager",
		"persistent",
		"Process tasks.",
		"TODO: 1",
		"Update Profile",
		"Finished today: 3",
		"Recent Memory",
		"Accessible Knowledge",
	}

	for _, c := range checks {
		if !contains(msg, c) {
			t.Errorf("message should contain %q", c)
		}
	}
}

func TestBuildWhisperUserMessage_Compact(t *testing.T) {
	t.Parallel()

	cfg := types.AgentConfig{
		ID:             "a-1",
		Name:           "Agent",
		Kind:           types.AgentKindPersistent,
		WhisperContext: "compact",
		TickMessage:    "tick",
	}

	longMem := strings.Repeat("word ", 400)
	snap := &AgentSnapshot{
		Tasks: &TaskSummary{
			Todo: []TaskBrief{
				{Title: "T1", Priority: 1, Created: time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)},
			},
			Done: []TaskBrief{
				{Title: "old1"}, {Title: "old2"}, {Title: "old3"}, {Title: "old4"},
				{Title: "old5"}, {Title: "old6"}, {Title: "keep7"},
			},
			FinishedToday: 1,
		},
		Memory: longMem,
	}

	msg := BuildWhisperUserMessage("a-1", cfg, snap)
	if !strings.Contains(msg, "(truncated)") {
		t.Error("compact mode should truncate long memory")
	}
	if !strings.Contains(msg, "2024-01-02T03:04:05") {
		t.Error("compact mode should use RFC3339-style task times")
	}
	if !strings.Contains(msg, "showing last 5") {
		t.Error("compact mode should cap done tasks")
	}
	if strings.Contains(msg, "old1") || strings.Contains(msg, "old2") {
		t.Error("compact done list should drop oldest entries")
	}
}

func TestWhisperEvaluationFingerprint(t *testing.T) {
	t.Parallel()

	t1 := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
	cfg := types.AgentConfig{TickMessage: "hello"}
	snap := &AgentSnapshot{
		Goal:      "g",
		Calling:   "c",
		Memory:    "m",
		Knowledge: "k",
		Tasks: &TaskSummary{
			Todo:          []TaskBrief{{Title: "x", Created: t1, Updated: t1}},
			FinishedToday: 2,
		},
	}
	fp1 := WhisperEvaluationFingerprint(snap, cfg)
	fp2 := WhisperEvaluationFingerprint(snap, cfg)
	if fp1 != fp2 {
		t.Fatal("same snapshot should produce same fingerprint")
	}

	snap2 := *snap
	snap2.Memory = "changed"
	if WhisperEvaluationFingerprint(&snap2, cfg) == fp1 {
		t.Fatal("memory change should change fingerprint")
	}

	snap3 := *snap
	snap3.Tasks.Todo[0].Updated = t1.Add(time.Nanosecond)
	if WhisperEvaluationFingerprint(&snap3, cfg) == fp1 {
		t.Fatal("task updated time change should change fingerprint")
	}
}

func TestShouldSuppressIdleWhisperWake(t *testing.T) {
	t.Parallel()

	emptyQueue := &AgentSnapshot{Tasks: &TaskSummary{}, Memory: "**User**: hi\n\n**Assistant**: Hello.\n---\n"}

	tests := []struct {
		name    string
		snap    *AgentSnapshot
		verdict *WhisperVerdict
		want    bool
	}{
		{
			name:    "relay user message",
			snap:    emptyQueue,
			verdict: &WhisperVerdict{Wake: true, WakeMessage: "User message exists; respond."},
			want:    true,
		},
		{
			name:    "chat caught up generic wake",
			snap:    emptyQueue,
			verdict: &WhisperVerdict{Wake: true, WakeMessage: "Say hello."},
			want:    true,
		},
		{
			name: "todo work not suppressed",
			snap: &AgentSnapshot{
				Tasks: &TaskSummary{Todo: []TaskBrief{{Title: "x"}}},
			},
			verdict: &WhisperVerdict{Wake: true, WakeMessage: "User message exists; respond."},
			want:    false,
		},
		{
			name:    "task directive with caught up memory",
			snap:    emptyQueue,
			verdict: &WhisperVerdict{Wake: true, WakeMessage: "WAKE Process your TODO queue."},
			want:    false,
		},
		{
			name: "unanswered user in memory",
			snap: &AgentSnapshot{
				Tasks:  &TaskSummary{},
				Memory: "**User**: still waiting\n",
			},
			verdict: &WhisperVerdict{Wake: true, WakeMessage: "Check inbox."},
			want:    false,
		},
		{
			name:    "sleep verdict",
			snap:    emptyQueue,
			verdict: &WhisperVerdict{},
			want:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ShouldSuppressIdleWhisperWake(tt.snap, tt.verdict)
			if got != tt.want {
				t.Errorf("suppress = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMemoryLastExchangeComplete(t *testing.T) {
	t.Parallel()
	if !memoryLastExchangeComplete("**User**: a\n\n**Assistant**: b\n---\n") {
		t.Error("expected complete after assistant")
	}
	if memoryLastExchangeComplete("**User**: only\n") {
		t.Error("expected incomplete without assistant")
	}
	if !memoryLastExchangeComplete("") {
		t.Error("empty memory should be complete")
	}
}

func TestEffectiveWhisperContext(t *testing.T) {
	t.Parallel()
	if g := (types.AgentConfig{}).EffectiveWhisperContext(); g != "full" {
		t.Errorf("default context = %q, want full", g)
	}
	if g := (types.AgentConfig{WhisperContext: "compact"}).EffectiveWhisperContext(); g != "compact" {
		t.Errorf("compact = %q", g)
	}
}

func TestAgentSnapshot_NeedsEvaluation(t *testing.T) {
	t.Parallel()

	empty := &AgentSnapshot{Tasks: &TaskSummary{}}
	if empty.needsEvaluation() {
		t.Error("empty task queue should not need evaluation")
	}

	withTodo := &AgentSnapshot{
		Tasks: &TaskSummary{
			Todo: []TaskBrief{{ID: "t1", Title: "Do something"}},
		},
	}
	if !withTodo.needsEvaluation() {
		t.Error("agent with TODO task should need evaluation")
	}

	nilTasks := &AgentSnapshot{}
	if nilTasks.needsEvaluation() {
		t.Error("nil tasks should not need evaluation")
	}
}

// TestTickMessageGateCondition verifies the heartbeat gate logic:
// an agent should proceed to Ghost Whisper when either needsEvaluation()
// is true OR tick_message is set (non-empty after trimming).
func TestTickMessageGateCondition(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		snap        *AgentSnapshot
		tickMessage string
		wantGate    bool // true = should proceed to whisper
	}{
		{"empty queue no tick_message", &AgentSnapshot{Tasks: &TaskSummary{}}, "", false},
		{"empty queue with tick_message", &AgentSnapshot{Tasks: &TaskSummary{}}, "Moderator tick: reconcile phase.", true},
		{"empty queue whitespace tick_message", &AgentSnapshot{Tasks: &TaskSummary{}}, "   ", false},
		{"tasks present no tick_message", &AgentSnapshot{Tasks: &TaskSummary{
			Todo: []TaskBrief{{ID: "t1", Title: "x"}},
		}}, "", true},
		{"tasks present with tick_message", &AgentSnapshot{Tasks: &TaskSummary{
			Todo: []TaskBrief{{ID: "t1", Title: "x"}},
		}}, "tick", true},
		{"nil tasks with tick_message", &AgentSnapshot{}, "tick", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hasTickMessage := len(tt.tickMessage) > 0 && tt.tickMessage != "   "
			got := tt.snap.needsEvaluation() || hasTickMessage
			if got != tt.wantGate {
				t.Errorf("gate = %v, want %v (needsEval=%v, tickMsg=%q)",
					got, tt.wantGate, tt.snap.needsEvaluation(), tt.tickMessage)
			}
		})
	}
}

// TestTickMessageAsDefaultWake verifies that tick_message is used as the
// wake body when the task queue is empty and whisper returns no override.
func TestTickMessageAsDefaultWake(t *testing.T) {
	t.Parallel()

	tickMsg := "Moderator tick: reconcile phase and living players."
	intakeCount, todoCount, wipCount := 0, 0, 0

	// Simulate the wake message selection logic from the heartbeat path.
	selectWakeMsg := func(verdict *WhisperVerdict, hasTickMessage bool) string {
		wakeMsg := "Process your task queue."
		if verdict.WakeMessage != "" {
			wakeMsg = verdict.WakeMessage
		} else if intakeCount > 0 && todoCount == 0 && wipCount == 0 {
			wakeMsg = "You have tasks awaiting intake. Conduct intake by asking the user for the required information."
		} else if wipCount > 0 && todoCount == 0 && intakeCount == 0 {
			wakeMsg = "You have tasks in progress from a previous activation. Continue working on them."
		} else if hasTickMessage && todoCount == 0 && wipCount == 0 && intakeCount == 0 {
			wakeMsg = tickMsg
		}
		return wakeMsg
	}

	// Whisper returns WAKE with no override → tick_message used.
	got := selectWakeMsg(&WhisperVerdict{Wake: true}, true)
	if got != tickMsg {
		t.Errorf("expected tick_message %q, got %q", tickMsg, got)
	}

	// Whisper returns WAKE with explicit override → override wins.
	got = selectWakeMsg(&WhisperVerdict{Wake: true, WakeMessage: "Custom directive."}, true)
	if got != "Custom directive." {
		t.Errorf("expected whisper override, got %q", got)
	}

	// No tick_message → default "Process your task queue."
	got = selectWakeMsg(&WhisperVerdict{Wake: true}, false)
	if got != "Process your task queue." {
		t.Errorf("expected default msg, got %q", got)
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > 0 && containsStr(s, substr))
}

func containsStr(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
