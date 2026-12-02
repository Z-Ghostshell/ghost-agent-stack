package llm

import "testing"

func TestNormalizeIntent(t *testing.T) {
	cases := map[string]string{
		"agent":   IntentAgent,
		"AGENT":   IntentAgent,
		" agent ": IntentAgent,
		"note":    IntentNote,
		"":        IntentNote,
		"garbage": IntentNote,
		"noteish": IntentNote,
	}
	for in, want := range cases {
		if got := normalizeIntent(in); got != want {
			t.Errorf("normalizeIntent(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestClampConfidence(t *testing.T) {
	cases := []struct {
		in   float64
		want float64
	}{
		{-0.5, 0}, {0, 0}, {0.42, 0.42}, {1, 1}, {1.7, 1},
	}
	for _, c := range cases {
		if got := clampConfidence(c.in); got != c.want {
			t.Errorf("clampConfidence(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestExtractJSONObject(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"bare object", `{"a":1}`, `{"a":1}`},
		{"leading prose", `Sure! {"a":1}`, `{"a":1}`},
		{"fenced", "```json\n{\"a\":1}\n```", `{"a":1}`},
		{"none", "no json here", ""},
		{"only open", "{ oops", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := extractJSONObject(c.in); got != c.want {
				t.Errorf("extractJSONObject(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestParseTitleIntentContent(t *testing.T) {
	t.Run("well-formed agent object", func(t *testing.T) {
		got := parseTitleIntentContent(`{"title":"Email the team","intent":"agent","confidence":0.9}`)
		if got.Title != "Email the team" || got.Intent != IntentAgent || got.Confidence != 0.9 {
			t.Errorf("unexpected parse: %+v", got)
		}
	})

	t.Run("fenced note object", func(t *testing.T) {
		got := parseTitleIntentContent("```json\n{\"title\":\"Grocery ideas\",\"intent\":\"note\",\"confidence\":0.4}\n```")
		if got.Title != "Grocery ideas" || got.Intent != IntentNote || got.Confidence != 0.4 {
			t.Errorf("unexpected parse: %+v", got)
		}
	})

	t.Run("unknown intent falls back to note", func(t *testing.T) {
		got := parseTitleIntentContent(`{"title":"Hmm","intent":"maybe","confidence":2}`)
		if got.Intent != IntentNote {
			t.Errorf("intent = %q, want note", got.Intent)
		}
		if got.Confidence != 1 {
			t.Errorf("confidence = %v, want clamped 1", got.Confidence)
		}
	})

	t.Run("non-json reply becomes a note title", func(t *testing.T) {
		got := parseTitleIntentContent("Just a plain title line")
		if got.Intent != IntentNote {
			t.Errorf("intent = %q, want note", got.Intent)
		}
		if got.Title != "Just a plain title line" {
			t.Errorf("title = %q", got.Title)
		}
	})
}

func TestBuildTitleIntentRequestBody(t *testing.T) {
	t.Run("requests a json object", func(t *testing.T) {
		got := buildTitleIntentRequestBody("gpt-5.6-luna", "hello")
		rf, ok := got["response_format"].(map[string]string)
		if !ok || rf["type"] != "json_object" {
			t.Errorf("expected json_object response_format, got %v", got["response_format"])
		}
	})

	t.Run("reasoning family uses max_completion_tokens and omits temperature", func(t *testing.T) {
		got := buildTitleIntentRequestBody("gpt-5.6-luna", "hello")
		if _, ok := got["max_completion_tokens"]; !ok {
			t.Error("expected max_completion_tokens for gpt-5 family")
		}
		if _, ok := got["temperature"]; ok {
			t.Error("gpt-5 family must not send temperature")
		}
	})

	t.Run("classic model uses max_tokens and temperature", func(t *testing.T) {
		got := buildTitleIntentRequestBody("gpt-4o-mini", "hello")
		if _, ok := got["max_tokens"]; !ok {
			t.Error("expected max_tokens for classic model")
		}
		if _, ok := got["temperature"]; !ok {
			t.Error("classic model should send temperature")
		}
	})
}
