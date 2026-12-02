package actionenv

import (
	"path/filepath"
	"testing"
)

func TestPromptDebugRootFromBundlePath(t *testing.T) {
	cases := []struct {
		bundle string
		want   string
		ok     bool
	}{
		{"prompt_debug/world9/agent-environment/marketing-team/20260424-222426.004", "prompt_debug" + string(filepath.Separator) + "world9", true},
		{filepath.Join("a", "b", "agent-environment", "x", "r"), filepath.Join("a", "b"), true},
	}
	for _, tc := range cases {
		got, ok := PromptDebugRootFromBundlePath(tc.bundle)
		if ok != tc.ok {
			t.Errorf("%q: ok got %v want %v", tc.bundle, ok, tc.ok)
			continue
		}
		if !ok {
			continue
		}
		want := filepath.Clean(tc.want)
		if filepath.Clean(got) != want {
			t.Errorf("%q: got %q want %q", tc.bundle, got, want)
		}
	}
	if _, ok := PromptDebugRootFromBundlePath("no/marker/here"); ok {
		t.Fatal("expected false")
	}
}
