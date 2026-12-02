package control

import "testing"

// TestAllKnownBuiltinToolsIncludesTaskIntake ensures syscall.task.intake is part of the
// canonical list used when ## Tool Access is active (buildToolRegistry filters allKnownBuiltinTools).
// Omitting it prevents registration even though registerBuiltinTools has a case for it.
func TestAllKnownBuiltinToolsIncludesTaskIntake(t *testing.T) {
	t.Parallel()
	for _, n := range allKnownBuiltinTools {
		if n == "syscall.task.intake" {
			return
		}
	}
	t.Fatal("allKnownBuiltinTools must include syscall.task.intake for tool-access registration")
}

func TestAllKnownBuiltinToolsIncludesTaskGetSelf(t *testing.T) {
	t.Parallel()
	for _, n := range allKnownBuiltinTools {
		if n == "syscall.task.getself" {
			return
		}
	}
	t.Fatal("allKnownBuiltinTools must include syscall.task.getself for tool-access registration")
}

// TestAllKnownBuiltinToolsIncludesConnectionTools guards the new connection/mail
// tool names: registerBuiltinTools has cases for them but they never register
// unless they also appear in allKnownBuiltinTools.
func TestAllKnownBuiltinToolsIncludesConnectionTools(t *testing.T) {
	t.Parallel()
	want := []string{
		"syscall.http.discover",
		"syscall.mail.list_inbox", "syscall.mail.get_email", "syscall.mail.get_thread",
		"syscall.mail.list_threads", "syscall.mail.reply", "syscall.mail.send", "syscall.mail.update_status",
		"syscall.mail.get_attachment",
	}
	have := make(map[string]bool, len(allKnownBuiltinTools))
	for _, n := range allKnownBuiltinTools {
		have[n] = true
	}
	for _, n := range want {
		if !have[n] {
			t.Errorf("allKnownBuiltinTools missing %q", n)
		}
	}
}

// TestAllKnownBuiltinToolsIncludesCanvasPush guards syscall.canvas.push the same
// way: registerBuiltinTools has a case for it, but with ## Tool Access active the
// name must also be in the canonical list or the assist scenarios silently lose
// their only way to reach the client.
func TestAllKnownBuiltinToolsIncludesCanvasPush(t *testing.T) {
	t.Parallel()
	for _, n := range allKnownBuiltinTools {
		if n == "syscall.canvas.push" {
			return
		}
	}
	t.Fatal("allKnownBuiltinTools must include syscall.canvas.push for tool-access registration")
}

// TestAllKnownBuiltinToolsIncludesCanvasSet guards syscall.canvas.set the same
// way for the problem-solve assist scenario's document canvas.
func TestAllKnownBuiltinToolsIncludesCanvasSet(t *testing.T) {
	t.Parallel()
	for _, n := range allKnownBuiltinTools {
		if n == "syscall.canvas.set" {
			return
		}
	}
	t.Fatal("allKnownBuiltinTools must include syscall.canvas.set for tool-access registration")
}

// TestAllKnownBuiltinToolsIncludesWebTools guards the web-research pair the same way:
// registerBuiltinTools has cases for them, but with ## Tool Access active a name
// missing from this list is silently never registered, so the ghostline-research
// skill would load with no way to reach the internet.
func TestAllKnownBuiltinToolsIncludesWebTools(t *testing.T) {
	t.Parallel()
	want := []string{"tool.web_search", "tool.web_read"}
	have := make(map[string]bool, len(allKnownBuiltinTools))
	for _, n := range allKnownBuiltinTools {
		have[n] = true
	}
	for _, n := range want {
		if !have[n] {
			t.Errorf("allKnownBuiltinTools missing %q", n)
		}
	}
}

// TestAllKnownBuiltinToolsIncludesReminderTools guards the reminder family the
// same way. registerBuiltinTools has a case for all four, but a name missing
// from this list never registers under ## Tool Access — the agent would then
// answer "I've set that reminder" with no tool behind it, which is worse than
// an error because nothing fires and nobody finds out until the day passes.
func TestAllKnownBuiltinToolsIncludesReminderTools(t *testing.T) {
	t.Parallel()
	want := []string{
		"syscall.reminder.set", "syscall.reminder.list",
		"syscall.reminder.cancel", "syscall.reminder.report",
	}
	have := make(map[string]bool, len(allKnownBuiltinTools))
	for _, n := range allKnownBuiltinTools {
		have[n] = true
	}
	for _, n := range want {
		if !have[n] {
			t.Errorf("allKnownBuiltinTools missing %q", n)
		}
	}
}

// TestGhostProcessEnvAllowlistIncludesSerpAPI guards the search provider key: a key
// set through the dashboard is applied to the process env only if it is on the
// allowlist, so omitting it makes SerpAPI silently unreachable with no error.
func TestGhostProcessEnvAllowlistIncludesSerpAPI(t *testing.T) {
	t.Parallel()
	for _, k := range []string{"SERPAPI_API_KEY", "SERPAPI_BASE_URL"} {
		if !IsGhostProcessEnvKey(k) {
			t.Errorf("ghostProcessEnvAllowlist missing %q", k)
		}
	}
}

func TestMetadataConnections_ParsesJSONShapes(t *testing.T) {
	t.Parallel()
	// Simulate a JSON round-trip: metadata values arrive as []any of map[string]any.
	meta := map[string]any{
		"connections": []any{
			map[string]any{
				"name":         "agent-mail",
				"role":         "mail",
				"base_url":     "https://mail/api/v1/ext",
				"auth_headers": map[string]any{"X-API-Key": "$MAIL_KEY"},
			},
			map[string]any{
				"name":             "inbox-app",
				"base_url":         "https://gw/api/v1/ext",
				"auth_headers":     map[string]any{"X-API-Key": "$INBOX_KEY"},
				"static_headers":   map[string]any{"X-GIS-Agent-Id": "$AGENT_ID"},
				"inject_dialog_id": true,
			},
		},
	}
	got := metadataConnections(meta)
	if len(got) != 2 {
		t.Fatalf("expected 2 descriptors, got %d", len(got))
	}
	if got[0].Name != "agent-mail" || got[0].Role != "mail" || got[0].AuthHeaders["X-API-Key"] != "$MAIL_KEY" {
		t.Errorf("descriptor 0 mis-parsed: %+v", got[0])
	}
	if !got[1].InjectDialogID || got[1].StaticHeaders["X-GIS-Agent-Id"] != "$AGENT_ID" {
		t.Errorf("descriptor 1 mis-parsed: %+v", got[1])
	}
	if metadataConnections(nil) != nil {
		t.Error("nil metadata should yield nil")
	}
	if metadataConnections(map[string]any{}) != nil {
		t.Error("missing key should yield nil")
	}
}

func TestMetadataConnections_SkipsMalformedElement(t *testing.T) {
	t.Parallel()
	// One good descriptor + one type-mismatched element (inject_dialog_id as
	// string). The good one must survive.
	meta := map[string]any{
		"connections": []any{
			map[string]any{"name": "good", "role": "mail", "base_url": "https://m/api"},
			map[string]any{"name": "bad", "inject_dialog_id": "not-a-bool"},
		},
	}
	got := metadataConnections(meta)
	if len(got) != 1 || got[0].Name != "good" {
		t.Fatalf("expected only the good descriptor to survive, got %+v", got)
	}
}
