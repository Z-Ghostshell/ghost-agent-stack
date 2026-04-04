package tools

import (
	"strings"
	"testing"
)

func TestBuildPythonCommand_Basic(t *testing.T) {
	t.Parallel()
	cmd := buildPythonCommand("print(1)", "", nil)
	if !strings.Contains(cmd, "base64 -d") || !strings.Contains(cmd, `python3 "$script"`) {
		t.Fatalf("unexpected command:\n%s", cmd)
	}
	if strings.Contains(cmd, "cd ") {
		t.Errorf("should not cd without cwd:\n%s", cmd)
	}
}

func TestBuildPythonCommand_CwdAndArgs(t *testing.T) {
	t.Parallel()
	cmd := buildPythonCommand("print(0)", "sub/dir", []string{"a", "b"})
	if !strings.Contains(cmd, `(cd 'sub/dir' && python3 "$root/$script"`) {
		t.Fatalf("expected cd subshell, got:\n%s", cmd)
	}
	if !strings.Contains(cmd, `'a'`) || !strings.Contains(cmd, `'b'`) {
		t.Fatalf("expected quoted args, got:\n%s", cmd)
	}
}

func TestCoerceStringSliceParam(t *testing.T) {
	t.Parallel()
	if _, err := coerceStringSliceParam("x"); err == nil {
		t.Fatal("want error for non-array")
	}
	got, err := coerceStringSliceParam([]any{"a", "b"})
	if err != nil || len(got) != 2 || got[0] != "a" {
		t.Fatalf("got %v %v", got, err)
	}
	if _, err := coerceStringSliceParam([]any{"a", 1}); err == nil {
		t.Fatal("want error for non-string element")
	}
}
