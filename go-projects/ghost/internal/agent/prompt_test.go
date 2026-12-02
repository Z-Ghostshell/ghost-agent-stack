package agent

import (
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestBuildSystemPrompt_Structure(t *testing.T) {
	t.Parallel()

	wc := WorldContext{
		WorldMD: "# World\nTest world.",
		LawsMD:  "# Laws\nBe good.",
	}

	prompt := BuildSystemPrompt(wc)

	if !strings.Contains(prompt, "# World") {
		t.Error("prompt should contain world context")
	}
	if !strings.Contains(prompt, "# Laws") {
		t.Error("prompt should contain laws")
	}
	if !strings.Contains(prompt, "How You Operate") {
		t.Error("prompt should contain operating instructions")
	}
	if strings.Contains(prompt, "## Available Tools") {
		t.Error("system prompt should NOT contain available tools section")
	}
	if strings.Contains(prompt, "## Active Skills") {
		t.Error("system prompt should NOT contain active skills section")
	}
	if strings.Contains(prompt, "<briefing") {
		t.Error("system prompt should NOT contain briefing (moved to user message)")
	}
	if strings.Contains(prompt, "<soul>") {
		t.Error("system prompt should NOT contain soul (moved to user message)")
	}
	if strings.Contains(prompt, "<goal>") {
		t.Error("system prompt should NOT contain goal (moved to user message)")
	}
}

func TestBuildChatPrompt_OmitsAgentBriefing(t *testing.T) {
	t.Parallel()

	system := BuildChatSystemPrompt()
	user := assembleChatUserMessage(&config.MDFiles{
		Soul: "soul text",
		Goal: "goal text",
		User: "user.md body",
	}, "<active_dialog>\nprior turn\n</active_dialog>", "what is 2+2?", true)

	for _, section := range []string{"<skills>", "<knowledge>", "<tasks>", "<memory>", "<soul>", "<goal>", "<budget>", "How You Operate"} {
		if strings.Contains(system, section) || strings.Contains(user, section) {
			t.Errorf("chat prompt contains %s\nsystem:\n%s\nuser:\n%s", section, system, user)
		}
	}
	if !strings.Contains(system, "chat mode") {
		t.Error("system prompt should tell the model it cannot see notes")
	}
	if !strings.Contains(user, "<now>") || !strings.Contains(user, "user.md body") || !strings.Contains(user, "<active_dialog>") {
		t.Fatalf("chat user message missing clock, user, or dialog:\n%s", user)
	}
	if !strings.HasSuffix(user, "The user says:\nwhat is 2+2?") {
		t.Fatalf("chat user message = %q", user)
	}
}

func TestBuildSystemPrompt_NoKnowledgeNoMemory(t *testing.T) {
	t.Parallel()

	prompt := BuildSystemPrompt(WorldContext{})

	if strings.Contains(prompt, "<knowledge>") {
		t.Error("prompt should not contain knowledge section")
	}
	if strings.Contains(prompt, "Previous Context") {
		t.Error("prompt should not contain memory section")
	}
}

func TestBuildSystemPrompt_NoSkillsOrTools(t *testing.T) {
	t.Parallel()

	prompt := BuildSystemPrompt(WorldContext{})

	if strings.Contains(prompt, "## Active Skills") {
		t.Error("system prompt should not contain active skills section")
	}
	if strings.Contains(prompt, "## Available Tools") {
		t.Error("system prompt should not contain available tools section")
	}
}

func TestBuildSystemPrompt_Ordering(t *testing.T) {
	t.Parallel()

	wc := WorldContext{
		WorldMD: "# World\nTest.",
		LawsMD:  "# Laws\nRules.",
	}

	prompt := BuildSystemPrompt(wc)

	worldIdx := strings.Index(prompt, "# World")
	lawsIdx := strings.Index(prompt, "# Laws")
	operateIdx := strings.Index(prompt, "## How You Operate")

	if worldIdx >= lawsIdx {
		t.Error("world should appear before laws")
	}
	if lawsIdx >= operateIdx {
		t.Error("laws should appear before operating instructions")
	}
}

func TestBuildUserMessage_WithContext(t *testing.T) {
	t.Parallel()

	md := &config.MDFiles{
		Soul: "# Soul\nI am a test agent.",
		Goal: "# Goal\nDo test things.",
	}
	knowledge := "Business info here."
	memory := "User said hello."
	message := "what is our company about"

	result := BuildUserMessage("test-agent", md, nil, nil, knowledge, nil, memory, "", message, true)

	if !strings.Contains(result, `<briefing agent="test-agent">`) {
		t.Error("should contain briefing opening tag with agent attribute")
	}
	if !strings.Contains(result, "</briefing>") {
		t.Error("should contain briefing closing tag")
	}
	if !strings.Contains(result, "<soul>") {
		t.Error("should contain soul tag")
	}
	if !strings.Contains(result, "# Soul") {
		t.Error("should contain soul content")
	}
	if !strings.Contains(result, "<goal>") {
		t.Error("should contain goal tag")
	}
	if !strings.Contains(result, "<knowledge>") {
		t.Error("should contain knowledge tag")
	}
	if !strings.Contains(result, "Business info here.") {
		t.Error("should contain knowledge content")
	}
	if !strings.Contains(result, "<memory>") {
		t.Error("should contain memory tag")
	}
	if !strings.Contains(result, "User said hello.") {
		t.Error("should contain memory content")
	}
	if !strings.Contains(result, "The user says:") {
		t.Error("should label end-user message")
	}
	if !strings.HasSuffix(result, message) {
		t.Error("should end with the actual message")
	}
}

func TestBuildUserMessage_WhisperWake(t *testing.T) {
	t.Parallel()

	md := &config.MDFiles{
		Soul: "# Soul\nI am a test agent.",
		Goal: "# Goal\nDo test things.",
	}

	result := BuildUserMessage("test-agent", md, nil, nil, "", nil, "", "", "Process your task queue.", false)

	if !strings.Contains(result, `<briefing agent="test-agent">`) {
		t.Error("should contain briefing block")
	}
	if strings.Contains(result, "The user says:") {
		t.Error("whisper wake should NOT label message as user")
	}
	if !strings.HasSuffix(result, "Process your task queue.") {
		t.Error("should end with the wake message")
	}
}

func TestBuildUserMessage_NoContext(t *testing.T) {
	t.Parallel()

	md := &config.MDFiles{}
	result := BuildUserMessage("test-agent", md, nil, nil, "", nil, "", "", "hello world", true)

	if !strings.Contains(result, `<briefing agent="test-agent">`) {
		t.Error("should always contain briefing block with agent attribute")
	}
	if !strings.Contains(result, "The user says:") {
		t.Error("should label user message")
	}
	if !strings.HasSuffix(result, "hello world") {
		t.Error("should end with the message")
	}
}

func TestBuildUserMessage_KnowledgeOnly(t *testing.T) {
	t.Parallel()

	md := &config.MDFiles{
		Soul: "# Soul\nTest.",
	}
	result := BuildUserMessage("test", md, nil, nil, "Some notes.", nil, "", "", "hello", true)

	if !strings.Contains(result, "<knowledge>") {
		t.Error("should contain knowledge tag")
	}
	if strings.Contains(result, "<memory>") {
		t.Error("should not contain memory when memory is empty")
	}
}

func TestBuildUserMessage_WithTasks(t *testing.T) {
	t.Parallel()

	md := &config.MDFiles{Soul: "# Soul\nTest."}
	tasks := &TaskSummary{
		Todo: []TaskBrief{
			{ID: "task-1", Title: "Update Profile", Priority: 1},
			{ID: "task-2", Title: "Setup Team", Priority: 0},
		},
		Wip:           []TaskBrief{{ID: "task-3", Title: "Build Site"}},
		FinishedToday: 2,
	}

	result := BuildUserMessage("test", md, nil, nil, "", tasks, "", "", "check tasks", false)

	if !strings.Contains(result, "<tasks>") {
		t.Error("should contain tasks tag")
	}
	if !strings.Contains(result, "### TODO (2)") {
		t.Error("should show TODO count")
	}
	if !strings.Contains(result, "[P1] Update Profile (task-1)") {
		t.Error("should show task with priority and ID")
	}
	if !strings.Contains(result, "### In Progress (1)") {
		t.Error("should show WIP section")
	}
	if !strings.Contains(result, "Finished today: 2") {
		t.Error("should show finished count")
	}
}

func TestFormatTaskSnapshot_Nil(t *testing.T) {
	t.Parallel()
	if FormatTaskSnapshot(nil) != "" {
		t.Error("nil snapshot should return empty string")
	}
}

func TestFormatTaskSnapshot_Empty(t *testing.T) {
	t.Parallel()
	result := FormatTaskSnapshot(&TaskSummary{})
	if !strings.Contains(result, "### TODO (0)") {
		t.Error("empty snapshot should show TODO (0)")
	}
	if !strings.Contains(result, "No pending tasks.") {
		t.Error("empty snapshot should say no pending tasks")
	}
}

func TestFormatTaskSnapshot_WithTasks(t *testing.T) {
	t.Parallel()
	ts := &TaskSummary{
		Todo: []TaskBrief{
			{ID: "abc", Title: "Do X", Priority: 2},
		},
		Wip: []TaskBrief{
			{ID: "def", Title: "Doing Y"},
		},
		FinishedToday: 5,
	}
	result := FormatTaskSnapshot(ts)

	if !strings.Contains(result, "### TODO (1)") {
		t.Error("should show TODO count")
	}
	if !strings.Contains(result, "[P2] Do X (abc)") {
		t.Error("should format todo items")
	}
	if !strings.Contains(result, "### In Progress (1)") {
		t.Error("should show WIP section")
	}
	if !strings.Contains(result, "Doing Y (def)") {
		t.Error("should format wip items")
	}
	if !strings.Contains(result, "Finished today: 5") {
		t.Error("should show finished count")
	}
}

func TestFormatTaskSnapshot_WithDescriptions(t *testing.T) {
	t.Parallel()
	ts := &TaskSummary{
		Todo: []TaskBrief{
			{ID: "t1", Title: "Update Website", Description: "Change the tagline and add a new service", Priority: 1},
			{ID: "t2", Title: "Fix Bug", Priority: 0},
		},
		Wip: []TaskBrief{
			{ID: "t3", Title: "Deploy Service", Description: "Roll out v2 to production"},
		},
	}
	result := FormatTaskSnapshot(ts)

	if !strings.Contains(result, "[P1] Update Website (t1)\n  Change the tagline and add a new service\n") {
		t.Errorf("should render todo description indented below title, got:\n%s", result)
	}
	if !strings.Contains(result, "[P0] Fix Bug (t2)\n") {
		t.Error("should render todo without description when empty")
	}
	if strings.Contains(result, "Fix Bug (t2)\n  ") {
		t.Error("should not render indented line for empty description")
	}
	if !strings.Contains(result, "Deploy Service (t3)\n  Roll out v2 to production") {
		t.Errorf("should render wip description indented below title, got:\n%s", result)
	}
}

// ---------------------------------------------------------------------------
// FormatSkillSnapshot tests
// ---------------------------------------------------------------------------

func TestFormatSkillSnapshot_Nil(t *testing.T) {
	t.Parallel()
	if FormatSkillSnapshot(nil) != "" {
		t.Error("nil skills should return empty string")
	}
}

func TestFormatSkillSnapshot_Empty(t *testing.T) {
	t.Parallel()
	if FormatSkillSnapshot([]SkillBrief{}) != "" {
		t.Error("empty skills should return empty string")
	}
}

func TestFormatSkillSnapshot_WithEntries(t *testing.T) {
	t.Parallel()
	skills := []SkillBrief{
		{Name: "task-management", Description: "Manage task queues. Use when processing tasks."},
		{Name: "build-website", Description: "Build websites from templates. Use when asked to create a site."},
	}
	result := FormatSkillSnapshot(skills)

	if !strings.Contains(result, "**task-management**") {
		t.Error("should contain task-management skill name in bold")
	}
	if !strings.Contains(result, "**build-website**") {
		t.Error("should contain build-website skill name in bold")
	}
	if !strings.Contains(result, "Manage task queues.") {
		t.Error("should contain task-management description")
	}
	if !strings.Contains(result, "Build websites from templates.") {
		t.Error("should contain build-website description")
	}
	lines := strings.Split(result, "\n")
	for _, line := range lines {
		if line != "" && !strings.HasPrefix(line, "- ") {
			t.Errorf("each line should be a markdown list item, got: %q", line)
		}
	}
}

func TestBuildUserMessage_WithSkills(t *testing.T) {
	t.Parallel()

	md := &config.MDFiles{
		Soul: "# Soul\nTest agent.",
		Goal: "Do things.",
	}
	skills := []SkillBrief{
		{Name: "task-management", Description: "Manage tasks."},
	}

	result := BuildUserMessage("test", md, nil, skills, "", nil, "", "", "hi", true)

	if !strings.Contains(result, "<skills>") {
		t.Error("should contain skills opening tag")
	}
	if !strings.Contains(result, "</skills>") {
		t.Error("should contain skills closing tag")
	}
	if !strings.Contains(result, "**task-management**") {
		t.Error("should contain skill name")
	}

	goalIdx := strings.Index(result, "</goal>")
	skillIdx := strings.Index(result, "<skills>")
	knowIdx := strings.Index(result, "<knowledge>")
	if goalIdx >= skillIdx {
		t.Error("skills should appear after goal")
	}
	if knowIdx >= 0 && skillIdx >= knowIdx {
		t.Error("skills should appear before knowledge")
	}
}

func TestBuildUserMessage_NoSkillsOmitted(t *testing.T) {
	t.Parallel()

	result := BuildUserMessage("test", &config.MDFiles{}, nil, nil, "", nil, "", "", "hi", true)
	if strings.Contains(result, "<skills>") {
		t.Error("nil skills should not produce skills tag")
	}
}

func TestBuildUserMessage_EmptySkillsOmitted(t *testing.T) {
	t.Parallel()

	result := BuildUserMessage("test", &config.MDFiles{}, nil, []SkillBrief{}, "", nil, "", "", "hi", true)
	if strings.Contains(result, "<skills>") {
		t.Error("empty skills should not produce skills tag")
	}
}

func TestBuildUserMessage_AgentSection(t *testing.T) {
	t.Parallel()

	md := &config.MDFiles{
		Soul:  "# Soul\nTest.",
		Agent: "# Agent\nHow to use tools and tasks.",
	}
	result := BuildUserMessage("test", md, nil, nil, "", nil, "", "", "hi", true)

	if !strings.Contains(result, "<agent>") {
		t.Error("should contain agent opening tag")
	}
	if !strings.Contains(result, "</agent>") {
		t.Error("should contain agent closing tag")
	}
	if !strings.Contains(result, "How to use tools and tasks.") {
		t.Error("should contain agent content")
	}
}

func TestBuildUserMessage_EmptyAgentOmitted(t *testing.T) {
	t.Parallel()

	result := BuildUserMessage("test", &config.MDFiles{}, nil, nil, "", nil, "", "", "hi", true)
	if strings.Contains(result, "<agent>") {
		t.Error("empty agent should not produce agent tag")
	}
}

func TestBuildSystemPrompt_ToolsMD(t *testing.T) {
	t.Parallel()

	wc := WorldContext{
		WorldMD: "# World\nTest.",
		LawsMD:  "# Laws\nRules.",
		ToolsMD: "# Tools\nTool reference.",
	}
	prompt := BuildSystemPrompt(wc)

	if !strings.Contains(prompt, "# Tools") {
		t.Error("system prompt should contain tools.md content")
	}
	if !strings.Contains(prompt, "Tool reference.") {
		t.Error("system prompt should contain tools.md body")
	}

	toolsIdx := strings.Index(prompt, "# Tools")
	operateIdx := strings.Index(prompt, "## How You Operate")
	if toolsIdx >= operateIdx {
		t.Error("tools.md should appear before How You Operate")
	}
}

// ---------------------------------------------------------------------------
// Briefing assembly tests
// ---------------------------------------------------------------------------

func TestBuildUserMessage_BriefingSectionOrdering(t *testing.T) {
	t.Parallel()

	md := &config.MDFiles{
		Soul:  "# Soul\nI am the agent.",
		Goal:  "Do work.",
		Agent: "# Agent\nHow to use tools.",
		User:  "Custom user block.",
	}
	skills := []SkillBrief{
		{Name: "task-management", Description: "Manage tasks."},
	}
	tasks := &TaskSummary{
		Todo: []TaskBrief{{ID: "t1", Title: "Task A", Priority: 1}},
	}

	result := BuildUserMessage("agent-1", md, nil, skills, "Knowledge content", tasks, "Memory content", "", "hello", true)

	soulIdx := strings.Index(result, "<soul>")
	goalIdx := strings.Index(result, "<goal>")
	agentIdx := strings.Index(result, "<agent>")
	userIdx := strings.Index(result, "Custom user block.")
	skillIdx := strings.Index(result, "<skills>")
	knowIdx := strings.Index(result, "<knowledge>")
	taskIdx := strings.Index(result, "<tasks>")
	memIdx := strings.Index(result, "<memory>")
	endBriefing := strings.Index(result, "</briefing>")
	userSays := strings.Index(result, "The user says:")

	for _, pair := range []struct {
		name   string
		before int
		after  int
	}{
		{"soul before goal", soulIdx, goalIdx},
		{"goal before agent", goalIdx, agentIdx},
		{"agent before user block", agentIdx, userIdx},
		{"user block before skills", userIdx, skillIdx},
		{"skills before knowledge", skillIdx, knowIdx},
		{"knowledge before tasks", knowIdx, taskIdx},
		{"tasks before memory", taskIdx, memIdx},
		{"memory before end briefing", memIdx, endBriefing},
		{"end briefing before user says", endBriefing, userSays},
	} {
		if pair.before < 0 || pair.after < 0 {
			t.Errorf("%s: one of the sections not found (before=%d, after=%d)", pair.name, pair.before, pair.after)
		} else if pair.before >= pair.after {
			t.Errorf("%s: wrong order (before=%d, after=%d)", pair.name, pair.before, pair.after)
		}
	}
}

func TestBuildUserMessage_FullBriefingContent(t *testing.T) {
	t.Parallel()

	md := &config.MDFiles{
		Soul: "# Soul\nBusiness-Manager agent.",
		Goal: "Maintain business profile.",
	}
	tasks := &TaskSummary{
		Todo: []TaskBrief{
			{ID: "task-abc", Title: "Update Profile", Priority: 10},
			{ID: "task-def", Title: "Setup Team", Priority: 5},
		},
		Wip:           []TaskBrief{{ID: "task-ghi", Title: "Build Site"}},
		FinishedToday: 3,
	}

	result := BuildUserMessage(
		"biz-mgr-mobile_grooming_123",
		md,
		nil,
		nil,
		"## Business Profile\n\n**Name:** Acme Inc",
		tasks,
		"User asked about the company.",
		"",
		"what is our company about",
		true,
	)

	checks := map[string]string{
		"briefing open":     `<briefing agent="biz-mgr-mobile_grooming_123">`,
		"briefing close":    "</briefing>",
		"soul tag":          "<soul>",
		"soul content":      "Business-Manager agent.",
		"goal tag":          "<goal>",
		"goal content":      "Maintain business profile.",
		"knowledge tag":     "<knowledge>",
		"knowledge content": "**Name:** Acme Inc",
		"tasks tag":         "<tasks>",
		"todo task":         "[P10] Update Profile (task-abc)",
		"second todo":       "[P5] Setup Team (task-def)",
		"wip section":       "### In Progress (1)",
		"wip task":          "Build Site (task-ghi)",
		"finished count":    "Finished today: 3",
		"memory tag":        "<memory>",
		"memory content":    "User asked about the company.",
		"user says label":   "The user says:",
		"message content":   "what is our company about",
	}

	for desc, text := range checks {
		if !strings.Contains(result, text) {
			t.Errorf("briefing should contain %s: %q", desc, text)
		}
	}
}

func TestBuildUserMessage_OnlyAgentScopedData(t *testing.T) {
	t.Parallel()

	md := &config.MDFiles{Soul: "# Soul\nAgent A."}
	tasks := &TaskSummary{
		Todo: []TaskBrief{{ID: "t-own", Title: "My Task", Priority: 1}},
	}

	result := BuildUserMessage("agent-a", md, nil, nil, "Agent A knowledge only", tasks, "", "", "hi", true)

	if !strings.Contains(result, "Agent A knowledge only") {
		t.Error("should contain agent-scoped knowledge")
	}
	if !strings.Contains(result, "My Task") {
		t.Error("should contain agent-scoped task")
	}
	if !strings.Contains(result, `<briefing agent="agent-a">`) {
		t.Error("should contain this agent's identity in briefing tag")
	}
	if strings.Contains(result, "agent-b") {
		t.Error("should not contain another agent's data")
	}
}

func TestBuildUserMessage_EmptySectionsOmitted(t *testing.T) {
	t.Parallel()

	result := BuildUserMessage("test", &config.MDFiles{}, nil, nil, "", nil, "", "", "hi", true)

	if strings.Contains(result, "<knowledge>") {
		t.Error("empty knowledge should be omitted")
	}
	if strings.Contains(result, "<tasks>") {
		t.Error("nil tasks should be omitted")
	}
	if strings.Contains(result, "<memory>") {
		t.Error("empty memory should be omitted")
	}
	if strings.Contains(result, "<goal>") {
		t.Error("empty goal should be omitted")
	}
	if !strings.Contains(result, `<briefing agent="test">`) {
		t.Error("briefing tag should always be present with agent attribute")
	}
}

func TestBuildUserMessage_EmptyTaskSummaryShowsNoTasks(t *testing.T) {
	t.Parallel()

	tasks := &TaskSummary{}
	result := BuildUserMessage("test", &config.MDFiles{}, nil, nil, "", tasks, "", "", "hi", false)

	if !strings.Contains(result, "<tasks>") {
		t.Error("non-nil task summary should produce tasks tag")
	}
	if !strings.Contains(result, "No pending tasks.") {
		t.Error("empty task list should show 'No pending tasks.'")
	}
}

func TestBuildUserMessage_UserBlockIncluded(t *testing.T) {
	t.Parallel()

	md := &config.MDFiles{
		Soul: "# Soul\nTest.",
		User: "## Custom Instructions\n\nDo things a specific way.",
	}

	result := BuildUserMessage("test", md, nil, nil, "", nil, "", "", "hi", true)

	if !strings.Contains(result, "## Custom Instructions") {
		t.Error("user MD block should be included in briefing")
	}
	if !strings.Contains(result, "Do things a specific way.") {
		t.Error("user MD content should be included")
	}
}

// ---------------------------------------------------------------------------
// Format helper tests
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// BuildUserMessageWithDialog — dialog-aware wrapper
// ---------------------------------------------------------------------------

func TestBuildUserMessageWithDialog_EmptyActsLikeBase(t *testing.T) {
	t.Parallel()
	md := &config.MDFiles{Soul: "# Soul\nTest."}
	base := BuildUserMessage("a", md, nil, nil, "", nil, "", "", "hi", true)
	wrapped := BuildUserMessageWithDialog("a", md, nil, nil, "", nil, "", "", "hi", true)
	if base != wrapped {
		t.Fatalf("empty activeDialog should produce identical output")
	}
}

func TestBuildUserMessageWithDialog_InsertsSlot(t *testing.T) {
	t.Parallel()
	md := &config.MDFiles{Soul: "# Soul\nTest."}
	active := "<active_dialog id=\"d1\" turns=\"2\">\nhello\n</active_dialog>\n"
	out := BuildUserMessageWithDialog("a", md, nil, nil, "", nil, "memo", active, "hi", true)
	memClose := strings.Index(out, "</memory>")
	dialogIdx := strings.Index(out, "<active_dialog")
	briefEnd := strings.Index(out, "</briefing>")
	userSays := strings.Index(out, "The user says:")
	if memClose < 0 || dialogIdx < 0 || briefEnd < 0 || userSays < 0 {
		t.Fatalf("markers missing in %s", out)
	}
	if memClose >= dialogIdx || dialogIdx >= briefEnd || briefEnd >= userSays {
		t.Errorf("active_dialog must sit after </memory> and before </briefing>; got memClose=%d dialog=%d briefEnd=%d user=%d", memClose, dialogIdx, briefEnd, userSays)
	}
	if !strings.Contains(out, "<memory>") {
		t.Errorf("memory slot should still be present")
	}
}

func TestFormatKnowledgeBriefing_Empty(t *testing.T) {
	t.Parallel()
	if FormatKnowledgeBriefing("") != "" {
		t.Error("empty knowledge should return empty string")
	}
}

func TestFormatKnowledgeBriefing_WithContent(t *testing.T) {
	t.Parallel()
	result := FormatKnowledgeBriefing("## Profile\nAcme Inc")
	if !strings.Contains(result, "<knowledge>") {
		t.Error("should contain knowledge opening tag")
	}
	if !strings.Contains(result, "</knowledge>") {
		t.Error("should contain knowledge closing tag")
	}
	if !strings.Contains(result, "Acme Inc") {
		t.Error("should contain knowledge content")
	}
}

func TestFormatTaskBriefing_Nil(t *testing.T) {
	t.Parallel()
	if FormatTaskBriefing(nil) != "" {
		t.Error("nil task summary should return empty string")
	}
}

func TestFormatTaskBriefing_WithTasks(t *testing.T) {
	t.Parallel()
	ts := &TaskSummary{
		Todo: []TaskBrief{{ID: "t1", Title: "Do X", Priority: 1}},
	}
	result := FormatTaskBriefing(ts)
	if !strings.Contains(result, "<tasks>") {
		t.Error("should contain tasks opening tag")
	}
	if !strings.Contains(result, "</tasks>") {
		t.Error("should contain tasks closing tag")
	}
	if !strings.Contains(result, "Do X") {
		t.Error("should contain task content")
	}
}

// ---------------------------------------------------------------------------
// Knowledge briefing tests
// ---------------------------------------------------------------------------

func TestFormatKnowledgeBriefing_RealisticContent(t *testing.T) {
	t.Parallel()

	knowledge := `Use syscall.knowledge.read to load the full content of any entry.

- Business profile (id: 019ce44c-7c81-7bb5-bb3f-cff0288c8395)
- Agent team (id: 019ce44c-7c85-700d-9d48-c2f42b7068ef)`

	result := FormatKnowledgeBriefing(knowledge)

	if !strings.HasPrefix(result, "<knowledge>\n") {
		t.Error("should start with <knowledge> tag")
	}
	if !strings.HasSuffix(result, "\n</knowledge>\n") {
		t.Error("should end with </knowledge> tag")
	}
	if !strings.Contains(result, "Business profile") {
		t.Error("should contain business profile title")
	}
	if !strings.Contains(result, "Agent team") {
		t.Error("should contain agent team title")
	}
	if !strings.Contains(result, "019ce44c-7c81") {
		t.Error("should contain knowledge ID")
	}
	if !strings.Contains(result, "syscall.knowledge.read") {
		t.Error("should contain read instruction preamble")
	}
	if strings.Count(result, "<knowledge>") != 1 {
		t.Error("should have exactly one opening knowledge tag")
	}
	if strings.Count(result, "</knowledge>") != 1 {
		t.Error("should have exactly one closing knowledge tag")
	}
}

func TestFormatKnowledgeBriefing_MultipleEntries(t *testing.T) {
	t.Parallel()

	knowledge := "- Entry A (id: id-a)\n- Entry B (id: id-b)"
	result := FormatKnowledgeBriefing(knowledge)

	if !strings.Contains(result, "Entry A") {
		t.Error("should contain first entry title")
	}
	if !strings.Contains(result, "Entry B") {
		t.Error("should contain second entry title")
	}
	if !strings.Contains(result, "id-a") {
		t.Error("should contain first entry ID")
	}
	if !strings.Contains(result, "id-b") {
		t.Error("should contain second entry ID")
	}
}

func TestFormatKnowledgeBriefing_PreservesInternalStructure(t *testing.T) {
	t.Parallel()

	knowledge := "- Profile (id: abc-123)"
	result := FormatKnowledgeBriefing(knowledge)

	inner := strings.TrimPrefix(result, "<knowledge>\n")
	inner = strings.TrimSuffix(inner, "\n</knowledge>\n")
	if inner != knowledge {
		t.Errorf("inner content should be preserved exactly; got %q", inner)
	}
}

// ---------------------------------------------------------------------------
// Task briefing tests
// ---------------------------------------------------------------------------

func TestFormatTaskBriefing_Empty(t *testing.T) {
	t.Parallel()
	result := FormatTaskBriefing(&TaskSummary{})
	if !strings.HasPrefix(result, "<tasks>\n") {
		t.Error("should start with <tasks> tag")
	}
	if !strings.HasSuffix(result, "\n</tasks>\n") {
		t.Error("should end with </tasks> tag")
	}
	if !strings.Contains(result, "No pending tasks.") {
		t.Error("empty summary should show no pending tasks")
	}
}

func TestFormatTaskBriefing_RealisticQueue(t *testing.T) {
	t.Parallel()

	ts := &TaskSummary{
		Todo: []TaskBrief{
			{ID: "task-abc", Title: "Update Business Profile", Priority: 10},
			{ID: "task-def", Title: "Initial Agent Team", Priority: 5},
		},
		Wip: []TaskBrief{
			{ID: "task-ghi", Title: "Delegate Website Build"},
		},
		FinishedToday: 2,
	}
	result := FormatTaskBriefing(ts)

	if !strings.HasPrefix(result, "<tasks>\n") {
		t.Error("should start with <tasks> tag")
	}
	if !strings.HasSuffix(result, "\n</tasks>\n") {
		t.Error("should end with </tasks> tag")
	}
	if !strings.Contains(result, "### TODO (2)") {
		t.Error("should show 2 todo items")
	}
	if !strings.Contains(result, "[P10] Update Business Profile (task-abc)") {
		t.Error("should show first todo with priority and ID")
	}
	if !strings.Contains(result, "[P5] Initial Agent Team (task-def)") {
		t.Error("should show second todo with priority and ID")
	}
	if !strings.Contains(result, "### In Progress (1)") {
		t.Error("should show WIP section")
	}
	if !strings.Contains(result, "Delegate Website Build (task-ghi)") {
		t.Error("should show WIP task")
	}
	if !strings.Contains(result, "Finished today: 2") {
		t.Error("should show finished today count")
	}
	if strings.Count(result, "<tasks>") != 1 {
		t.Error("should have exactly one opening tasks tag")
	}
}

func TestFormatTaskBriefing_FinishedOnlyShowsCount(t *testing.T) {
	t.Parallel()

	ts := &TaskSummary{FinishedToday: 5}
	result := FormatTaskBriefing(ts)

	if !strings.Contains(result, "No pending tasks.") {
		t.Error("should show no pending tasks when todo is empty")
	}
	if !strings.Contains(result, "Finished today: 5") {
		t.Error("should show finished count")
	}
}

// ---------------------------------------------------------------------------
// Briefing integration: knowledge and tasks in full briefing
// ---------------------------------------------------------------------------

func TestBuildUserMessage_KnowledgeInBriefingTags(t *testing.T) {
	t.Parallel()

	knowledge := "- Profile (id: id-prof)\n- Team (id: id-team)"
	md := &config.MDFiles{Soul: "# Soul\nAgent."}
	result := BuildUserMessage("agent-x", md, nil, nil, knowledge, nil, "", "", "hi", true)

	knowOpen := strings.Index(result, "<knowledge>")
	knowClose := strings.Index(result, "</knowledge>")
	briefClose := strings.Index(result, "</briefing>")

	if knowOpen < 0 || knowClose < 0 {
		t.Fatal("knowledge tags not found")
	}
	if knowOpen >= knowClose {
		t.Error("knowledge open tag should precede close tag")
	}
	if knowClose >= briefClose {
		t.Error("knowledge close tag should precede briefing close tag")
	}

	inner := result[knowOpen+len("<knowledge>\n") : knowClose]
	if !strings.Contains(inner, "id-prof") {
		t.Error("knowledge inner content should contain profile entry")
	}
	if !strings.Contains(inner, "id-team") {
		t.Error("knowledge inner content should contain team entry")
	}
	if strings.Contains(inner, "<soul>") || strings.Contains(inner, "<tasks>") {
		t.Error("knowledge section should not contain other section tags")
	}
}

func TestBuildUserMessage_TasksInBriefingTags(t *testing.T) {
	t.Parallel()

	tasks := &TaskSummary{
		Todo:          []TaskBrief{{ID: "t1", Title: "Build Widget", Priority: 3}},
		FinishedToday: 1,
	}
	md := &config.MDFiles{Soul: "# Soul\nAgent."}
	result := BuildUserMessage("agent-x", md, nil, nil, "", tasks, "", "", "hi", false)

	taskOpen := strings.Index(result, "<tasks>")
	taskClose := strings.Index(result, "</tasks>")
	briefClose := strings.Index(result, "</briefing>")

	if taskOpen < 0 || taskClose < 0 {
		t.Fatal("tasks tags not found")
	}
	if taskOpen >= taskClose {
		t.Error("tasks open tag should precede close tag")
	}
	if taskClose >= briefClose {
		t.Error("tasks close tag should precede briefing close tag")
	}

	inner := result[taskOpen+len("<tasks>\n") : taskClose]
	if !strings.Contains(inner, "Build Widget") {
		t.Error("tasks inner content should contain task title")
	}
	if !strings.Contains(inner, "Finished today: 1") {
		t.Error("tasks inner content should contain finished count")
	}
	if strings.Contains(inner, "<knowledge>") || strings.Contains(inner, "<soul>") {
		t.Error("tasks section should not contain other section tags")
	}
}

func TestBuildUserMessage_AllSectionsCanonical(t *testing.T) {
	t.Parallel()

	md := &config.MDFiles{
		Soul: "# Soul\nThe soul.",
		Goal: "# Goal\nThe goal.",
	}
	skills := []SkillBrief{
		{Name: "build-website", Description: "Build websites."},
	}
	knowledge := "## K\n\nKnowledge data"
	tasks := &TaskSummary{
		Todo: []TaskBrief{{ID: "t1", Title: "T", Priority: 0}},
	}
	memory := "User said something."

	result := BuildUserMessage("a1", md, nil, skills, knowledge, tasks, memory, "", "msg", true)

	soulOpen := strings.Index(result, "<soul>")
	soulClose := strings.Index(result, "</soul>")
	goalOpen := strings.Index(result, "<goal>")
	goalClose := strings.Index(result, "</goal>")
	skillOpen := strings.Index(result, "<skills>")
	skillClose := strings.Index(result, "</skills>")
	knowOpen := strings.Index(result, "<knowledge>")
	knowClose := strings.Index(result, "</knowledge>")
	taskOpen := strings.Index(result, "<tasks>")
	taskClose := strings.Index(result, "</tasks>")
	memOpen := strings.Index(result, "<memory>")
	memClose := strings.Index(result, "</memory>")

	for _, tag := range []struct {
		name        string
		open, close int
	}{
		{"soul", soulOpen, soulClose},
		{"goal", goalOpen, goalClose},
		{"skills", skillOpen, skillClose},
		{"knowledge", knowOpen, knowClose},
		{"tasks", taskOpen, taskClose},
		{"memory", memOpen, memClose},
	} {
		if tag.open < 0 {
			t.Errorf("<%s> tag not found", tag.name)
		}
		if tag.close < 0 {
			t.Errorf("</%s> tag not found", tag.name)
		}
	}

	boundaries := []struct {
		name string
		idx  int
	}{
		{"soul open", soulOpen},
		{"soul close", soulClose},
		{"goal open", goalOpen},
		{"goal close", goalClose},
		{"skill open", skillOpen},
		{"skill close", skillClose},
		{"know open", knowOpen},
		{"know close", knowClose},
		{"task open", taskOpen},
		{"task close", taskClose},
		{"mem open", memOpen},
		{"mem close", memClose},
	}
	for i := 1; i < len(boundaries); i++ {
		if boundaries[i-1].idx >= boundaries[i].idx {
			t.Errorf("section boundary %q (%d) should precede %q (%d)",
				boundaries[i-1].name, boundaries[i-1].idx,
				boundaries[i].name, boundaries[i].idx)
		}
	}
}

// ---------------------------------------------------------------------------
// Ghost Whisper user message tests
// ---------------------------------------------------------------------------

func TestBuildWhisperUserMessage_FullBriefing(t *testing.T) {
	t.Parallel()

	cfg := types.AgentConfig{
		ID:   "mgr-123",
		Name: "Business-Manager",
		Kind: types.AgentKindPersistent,
	}

	snap := &AgentSnapshot{
		Goal: "Process tasks and maintain knowledge.",
		Tasks: &TaskSummary{
			Todo: []TaskBrief{
				{ID: "t1", Title: "Update Profile", Priority: 5, Created: time.Now().Add(-10 * time.Minute)},
				{ID: "t2", Title: "Setup Team", Priority: 3, Created: time.Now().Add(-5 * time.Minute)},
			},
			Wip:           []TaskBrief{{ID: "t3", Title: "Build Site", Created: time.Now().Add(-1 * time.Minute)}},
			FinishedToday: 7,
		},
		Knowledge: "## Business Profile\n\nAcme Corp",
		Memory:    "Last activation: processed 2 tasks.",
	}

	msg := BuildWhisperUserMessage("mgr-123", cfg, snap)

	checks := map[string]string{
		"agent name":      "Business-Manager",
		"agent id":        "mgr-123",
		"kind":            "persistent",
		"goal header":     "## Goal",
		"goal content":    "Process tasks and maintain knowledge.",
		"todo count":      "TODO: 2",
		"todo task title": "Update Profile",
		"wip count":       "WIP: 1",
		"finished count":  "Finished today: 7",
		"memory header":   "## Recent Memory",
		"memory content":  "Last activation: processed 2 tasks.",
		"knowledge hdr":   "## Accessible Knowledge",
		"knowledge body":  "Acme Corp",
	}

	for desc, text := range checks {
		if !strings.Contains(msg, text) {
			t.Errorf("whisper briefing should contain %s: %q", desc, text)
		}
	}
}

func TestBuildWhisperUserMessage_NilTasks(t *testing.T) {
	t.Parallel()

	cfg := types.AgentConfig{
		ID:   "agent-1",
		Name: "TestAgent",
		Kind: types.AgentKindPersistent,
	}

	snap := &AgentSnapshot{Goal: "Do stuff."}

	msg := BuildWhisperUserMessage("agent-1", cfg, snap)

	if !strings.Contains(msg, "(no task data available)") {
		t.Error("nil tasks should show 'no task data available'")
	}
	if strings.Contains(msg, "## Accessible Knowledge") {
		t.Error("empty knowledge should not produce a section")
	}
	if strings.Contains(msg, "## Recent Memory") {
		t.Error("empty memory should not produce a section")
	}
}

func TestBuildWhisperUserMessage_SectionOrdering(t *testing.T) {
	t.Parallel()

	cfg := types.AgentConfig{
		ID:   "a-1",
		Name: "Agent",
		Kind: types.AgentKindPersistent,
	}

	snap := &AgentSnapshot{
		Goal: "Goal text.",
		Tasks: &TaskSummary{
			Todo: []TaskBrief{{ID: "t1", Title: "T", Priority: 0, Created: time.Now()}},
		},
		Knowledge: "K",
		Memory:    "M",
	}

	msg := BuildWhisperUserMessage("a-1", cfg, snap)

	goalIdx := strings.Index(msg, "## Goal")
	taskIdx := strings.Index(msg, "## Task Queue")
	memIdx := strings.Index(msg, "## Recent Memory")
	knowIdx := strings.Index(msg, "## Accessible Knowledge")

	for _, pair := range []struct {
		name   string
		before int
		after  int
	}{
		{"goal before tasks", goalIdx, taskIdx},
		{"tasks before memory", taskIdx, memIdx},
		{"memory before knowledge", memIdx, knowIdx},
	} {
		if pair.before < 0 || pair.after < 0 {
			t.Errorf("%s: section not found (before=%d, after=%d)", pair.name, pair.before, pair.after)
		} else if pair.before >= pair.after {
			t.Errorf("%s: wrong order (before=%d, after=%d)", pair.name, pair.before, pair.after)
		}
	}
}
