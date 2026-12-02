package sandbox_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
)

func TestFormatOutput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		result sandbox.Result
		want   string
	}{
		{
			name:   "stdout only",
			result: sandbox.Result{Stdout: "hello\n"},
			want:   "hello",
		},
		{
			name:   "stderr only",
			result: sandbox.Result{Stderr: "error\n"},
			want:   "error",
		},
		{
			name:   "both",
			result: sandbox.Result{Stdout: "out\n", Stderr: "err\n"},
			want:   "out\n--- stderr ---\nerr",
		},
		{
			name:   "empty",
			result: sandbox.Result{},
			want:   "",
		},
		{
			name:   "whitespace trimmed",
			result: sandbox.Result{Stdout: "  hello  \n\n"},
			want:   "hello",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.result.FormatOutput(); got != tt.want {
				t.Errorf("FormatOutput() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDefaultConfig(t *testing.T) {
	t.Parallel()
	cfg := sandbox.DefaultConfig("/tmp/test")

	if cfg.WorkDir != "/tmp/test" {
		t.Errorf("WorkDir = %q", cfg.WorkDir)
	}
	if cfg.Shell != "/bin/bash" {
		t.Errorf("Shell = %q", cfg.Shell)
	}
	if cfg.TimeoutSec != 30 {
		t.Errorf("TimeoutSec = %d", cfg.TimeoutSec)
	}
	if cfg.MaxOutputBytes != 65536 {
		t.Errorf("MaxOutputBytes = %d", cfg.MaxOutputBytes)
	}
}

func TestDenyListBlocks(t *testing.T) {
	t.Parallel()

	cfg := sandbox.DefaultConfig(t.TempDir())
	cfg.DenyCommands = sandbox.DefaultDenyCommands
	e := sandbox.NewExecutor(cfg)
	t.Cleanup(e.Shutdown)

	tests := []struct {
		name    string
		command string
	}{
		{"sudo", "sudo apt install foo"},
		{"kill", "kill -9 1234"},
		{"rm -rf /", "rm -rf /"},
		{"piped sudo", "echo hi | sudo cat"},
		{"chained kill", "ls; kill 123"},
		{"chmod system path", "chmod 777 /etc/passwd"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r, err := e.Run(context.Background(), tt.command)
			if err != nil {
				t.Fatal(err)
			}
			if r.ExitCode != 126 {
				t.Errorf("expected exit code 126 (blocked), got %d", r.ExitCode)
			}
			if !strings.Contains(r.Stderr, "blocked") {
				t.Errorf("expected 'blocked' in stderr, got %q", r.Stderr)
			}
		})
	}
}

func TestDenyListAllows(t *testing.T) {
	t.Parallel()

	cfg := sandbox.DefaultConfig(t.TempDir())
	cfg.DenyCommands = sandbox.DefaultDenyCommands
	e := sandbox.NewExecutor(cfg)
	t.Cleanup(e.Shutdown)

	tests := []struct {
		name    string
		command string
	}{
		{"echo", "echo hello"},
		{"ls", "ls -la"},
		{"cat", "cat /dev/null"},
		{"rm file (not root)", "rm /tmp/nonexistent 2>/dev/null; true"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r, err := e.Run(context.Background(), tt.command)
			if err != nil {
				t.Fatal(err)
			}
			if r.ExitCode == 126 {
				t.Errorf("command should not be blocked: %s", tt.command)
			}
		})
	}
}

func TestRunEcho(t *testing.T) {
	t.Parallel()

	cfg := sandbox.DefaultConfig(t.TempDir())
	e := sandbox.NewExecutor(cfg)
	defer e.Shutdown()

	r, err := e.Run(context.Background(), "echo hello world")
	if err != nil {
		t.Fatal(err)
	}
	if r.ExitCode != 0 {
		t.Errorf("exit code = %d, want 0", r.ExitCode)
	}
	if strings.TrimSpace(r.Stdout) != "hello world" {
		t.Errorf("stdout = %q, want 'hello world'", r.Stdout)
	}
	if r.Duration <= 0 {
		t.Error("expected positive duration")
	}
}

func TestRunNonZeroExit(t *testing.T) {
	t.Parallel()

	cfg := sandbox.DefaultConfig(t.TempDir())
	e := sandbox.NewExecutor(cfg)
	defer e.Shutdown()

	r, err := e.Run(context.Background(), "exit 42")
	if err != nil {
		t.Fatal(err)
	}
	if r.ExitCode != 42 {
		t.Errorf("exit code = %d, want 42", r.ExitCode)
	}
}

func TestRunTimeout(t *testing.T) {
	t.Parallel()

	cfg := sandbox.DefaultConfig(t.TempDir())
	cfg.TimeoutSec = 1
	e := sandbox.NewExecutor(cfg)
	defer e.Shutdown()

	r, err := e.Run(context.Background(), "sleep 30")
	if err != nil {
		t.Fatal(err)
	}
	if r.ExitCode == 0 {
		t.Error("expected non-zero exit code for timed-out command")
	}
}

func TestRunAfterShutdown(t *testing.T) {
	t.Parallel()

	cfg := sandbox.DefaultConfig(t.TempDir())
	e := sandbox.NewExecutor(cfg)
	e.Shutdown()

	_, err := e.Run(context.Background(), "echo hi")
	if err == nil {
		t.Fatal("expected error after shutdown")
	}
}

func TestRunStderr(t *testing.T) {
	t.Parallel()

	cfg := sandbox.DefaultConfig(t.TempDir())
	e := sandbox.NewExecutor(cfg)
	defer e.Shutdown()

	r, err := e.Run(context.Background(), "echo error >&2")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(r.Stderr) != "error" {
		t.Errorf("stderr = %q, want 'error'", r.Stderr)
	}
}
