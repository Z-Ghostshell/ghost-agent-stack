package agent

import (
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestFormatBudget_CapsAndCosts(t *testing.T) {
	t.Parallel()
	got := FormatBudget(types.AgentConfig{
		MaxActionPoints: 220,
		MaxIterations:   80,
		MaxTokens:       32768,
	}, []string{
		"tool.browser_live: navigate/open/screenshot 8, click/type/collect 4, extract 2",
		"tool.web_search 3",
		"syscall.* 0-1",
	})
	for _, want := range []string{
		"action points: 220 max",
		"tool iterations: 80 max",
		"output tokens per reply: 32768 max",
		"- tool.browser_live:",
		"- tool.web_search 3",
		"- syscall.* 0-1",
		"[budget] notice at 50% and 80%",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("FormatBudget missing %q\n%s", want, got)
		}
	}
}

func TestFormatBudget_UnlimitedAP(t *testing.T) {
	t.Parallel()
	got := FormatBudget(types.AgentConfig{}, nil)
	if !strings.Contains(got, "action points: unlimited") {
		t.Errorf("zero MaxActionPoints should render unlimited:\n%s", got)
	}
	if !strings.Contains(got, "tool iterations: 30 max") {
		t.Errorf("default iterations missing:\n%s", got)
	}
}

func TestAssembleUserMessage_BudgetAfterAgent(t *testing.T) {
	t.Parallel()
	md := &config.MDFiles{Agent: "# Agent\nHow-to."}
	out := assembleUserMessage("a1", md, nil, nil, "", nil, "", "", FormatBudget(types.AgentConfig{MaxActionPoints: 10, MaxIterations: 5, MaxTokens: 100}, nil), "hi", true)
	agentClose := strings.Index(out, "</agent>")
	budgetOpen := strings.Index(out, "<budget>")
	budgetClose := strings.Index(out, "</budget>")
	if agentClose < 0 || budgetOpen < 0 || budgetOpen < agentClose {
		t.Fatalf("budget should follow agent: agentClose=%d budgetOpen=%d\n%s", agentClose, budgetOpen, out)
	}
	if budgetClose < budgetOpen {
		t.Fatal("unclosed budget")
	}
	if !strings.Contains(out[budgetOpen:budgetClose], "action points: 10 max") {
		t.Error("budget body missing caps")
	}
}

func TestBuildUserMessage_OmitsBudgetWhenEmpty(t *testing.T) {
	t.Parallel()
	out := BuildUserMessage("a", &config.MDFiles{Soul: "s"}, nil, nil, "", nil, "", "", "hi", true)
	if strings.Contains(out, "<budget>") {
		t.Fatal("empty budget should omit the section")
	}
}

func TestIsOutputTruncated(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"length", "LENGTH", "max_tokens", "MAX_TOKENS", "max_output_tokens"} {
		if !isOutputTruncated(reason) {
			t.Errorf("isOutputTruncated(%q) = false, want true", reason)
		}
	}
	for _, reason := range []string{"", "stop", "tool_calls", "end_turn", "STOP"} {
		if isOutputTruncated(reason) {
			t.Errorf("isOutputTruncated(%q) = true, want false", reason)
		}
	}
}

func TestPendingBudgetNotices_ThresholdsOnce(t *testing.T) {
	t.Parallel()
	fired := map[string]bool{}
	first := pendingBudgetNotices(110, 220, 10, 80, fired)
	if len(first) != 1 || !strings.Contains(first[0], "110/220") || !strings.HasPrefix(first[0], "[budget]") {
		t.Fatalf("50%% notice: %#v", first)
	}
	second := pendingBudgetNotices(120, 220, 11, 80, fired)
	if len(second) != 0 {
		t.Fatalf("50%% should fire once: %#v", second)
	}
	third := pendingBudgetNotices(176, 220, 12, 80, fired)
	if len(third) != 1 || !strings.Contains(third[0], "176/220") {
		t.Fatalf("80%% notice: %#v", third)
	}
	iter := pendingBudgetNotices(176, 220, 64, 80, fired)
	if len(iter) != 1 || !strings.Contains(iter[0], "64/80") {
		t.Fatalf("iter 80%% notice: %#v", iter)
	}
	again := pendingBudgetNotices(200, 220, 70, 80, fired)
	if len(again) != 0 {
		t.Fatalf("already fired: %#v", again)
	}
}

func TestPendingBudgetNotices_JumpPastBothAP(t *testing.T) {
	t.Parallel()
	fired := map[string]bool{}
	got := pendingBudgetNotices(200, 220, 5, 80, fired)
	if len(got) != 1 {
		t.Fatalf("80%% should supersede 50%%: %#v", got)
	}
	if !fired["ap50"] || !fired["ap80"] {
		t.Fatalf("both AP flags should be set: %#v", fired)
	}
}

func TestNewWrapUpRequest_NoTools(t *testing.T) {
	t.Parallel()
	req := newWrapUpRequest([]types.Message{{Role: "user", Content: "hi"}}, "gpt-test", 1024, 0.2, actionPointLimitMsg)
	if req.Tools != nil || len(req.Tools) != 0 {
		t.Fatalf("wrap-up must send no tools: %#v", req.Tools)
	}
	if req.Model != "gpt-test" || req.MaxTokens != 1024 {
		t.Fatalf("request shape: %+v", req)
	}
	last := req.Messages[len(req.Messages)-1]
	if last.Role != "user" || !strings.Contains(last.Content, actionPointLimitMsg) || !strings.Contains(last.Content, "cannot use tools") {
		t.Fatalf("wrap-up user message: %+v", last)
	}
}

func TestWrapUpContent_Fallback(t *testing.T) {
	t.Parallel()
	if got := wrapUpContent(nil, nil, actionPointLimitMsg); got != actionPointLimitMsg {
		t.Errorf("nil resp: %q", got)
	}
	if got := wrapUpContent(&types.ChatResponse{Content: "  "}, nil, iterationLimitMsg); got != iterationLimitMsg {
		t.Errorf("blank content: %q", got)
	}
	if got := wrapUpContent(&types.ChatResponse{Content: "handoff"}, nil, actionPointLimitMsg); got != "handoff" {
		t.Errorf("ok: %q", got)
	}
}
