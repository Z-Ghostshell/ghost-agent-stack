package agent

import (
	"strings"
	"testing"
)

func TestBuildConsolidationUserMessage_Full(t *testing.T) {
	t.Parallel()

	tasks := &TaskSummary{
		Todo: []TaskBrief{{Title: "Update site"}},
	}
	result := BuildConsolidationUserMessage(
		"test-agent",
		"Help users build websites.",
		"**User**: hello\n\n**Assistant**: hi there",
		"company-profile (id: kn-1)",
		tasks,
	)

	checks := []struct {
		label string
		want  string
	}{
		{"agent header", "# Agent: test-agent"},
		{"goal", "## Goal"},
		{"goal content", "Help users build websites."},
		{"raw memory header", "## Raw Memory Entries"},
		{"raw memory content", "hello"},
		{"knowledge header", "## Accessible Knowledge"},
		{"knowledge content", "company-profile"},
		{"task header", "## Task Queue"},
		{"task content", "Update site"},
	}
	for _, c := range checks {
		if !strings.Contains(result, c.want) {
			t.Errorf("%s: expected %q in output", c.label, c.want)
		}
	}
}

func TestBuildConsolidationUserMessage_Minimal(t *testing.T) {
	t.Parallel()

	result := BuildConsolidationUserMessage("a1", "", "some memory", "", nil)

	if !strings.Contains(result, "# Agent: a1") {
		t.Error("missing agent header")
	}
	if !strings.Contains(result, "some memory") {
		t.Error("missing memory content")
	}
	if strings.Contains(result, "## Goal") {
		t.Error("goal section should be omitted when empty")
	}
	if strings.Contains(result, "## Accessible Knowledge") {
		t.Error("knowledge section should be omitted when empty")
	}
	if strings.Contains(result, "## Task Queue") {
		t.Error("task section should be omitted when tasks is nil")
	}
}

func TestBuildConsolidationUserMessage_SectionOrder(t *testing.T) {
	t.Parallel()

	tasks := &TaskSummary{
		Todo: []TaskBrief{{Title: "Do something"}},
	}
	result := BuildConsolidationUserMessage("a1", "My goal", "My memory", "My knowledge", tasks)

	goalIdx := strings.Index(result, "## Goal")
	memIdx := strings.Index(result, "## Raw Memory Entries")
	knowIdx := strings.Index(result, "## Accessible Knowledge")
	taskIdx := strings.Index(result, "## Task Queue")

	ordered := []struct {
		name  string
		first int
		after int
	}{
		{"goal before memory", goalIdx, memIdx},
		{"memory before knowledge", memIdx, knowIdx},
		{"knowledge before tasks", knowIdx, taskIdx},
	}
	for _, o := range ordered {
		if o.first < 0 || o.after < 0 {
			t.Errorf("%s: section not found (first=%d, after=%d)", o.name, o.first, o.after)
			continue
		}
		if o.first >= o.after {
			t.Errorf("%s: wrong order (first=%d, after=%d)", o.name, o.first, o.after)
		}
	}
}
