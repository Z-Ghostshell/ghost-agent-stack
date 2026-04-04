package sandbox

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Config holds sandbox constraints for process execution.
type Config struct {
	WorkDir         string
	Env             []string
	Shell           string
	TimeoutSec      int
	MaxOutputBytes  int64
	AgentID         string
	MemoryLimitMB   int64
	CPUQuotaPercent int
	MaxPIDs         int
	DenyCommands    []string
}

func DefaultConfig(workDir string) Config {
	return Config{
		WorkDir:        workDir,
		Shell:          "/bin/bash",
		TimeoutSec:     30,
		MaxOutputBytes: 65536,
	}
}

// Artifact represents a file produced by a tool execution.
type Artifact struct {
	Path     string
	Size     int64
	MimeType string
}

// Result captures the output of a sandboxed command.
type Result struct {
	Stdout    string
	Stderr    string
	ExitCode  int
	Duration  time.Duration
	Artifacts []Artifact
}

// Runner is the interface for command executors.
// Both the local process-level Executor and remote HTTP-based executors
// implement this interface so WorkspaceTool can use either transparently.
type Runner interface {
	Run(ctx context.Context, command string) (*Result, error)
	Shutdown()
}

// ProgressEvent represents a streaming progress update from a running command.
type ProgressEvent struct {
	Line string // raw stdout line from the subprocess
}

// StreamingRunner extends Runner with the ability to stream stdout
// line-by-line as the command runs. Executors that support streaming
// (e.g. RemoteExecutor with /exec-stream) implement this interface.
type StreamingRunner interface {
	Runner
	RunStream(ctx context.Context, command string, onProgress func(ProgressEvent)) (*Result, error)
}

// Executor runs commands inside a process-level sandbox.
// It tracks in-flight processes for graceful shutdown and enforces
// cgroup resource limits and a command deny-list.
type Executor struct {
	cfg          Config
	denyPatterns []*regexp.Regexp
	cgroupOK     bool

	mu       sync.Mutex
	inflight sync.WaitGroup
	closed   bool
}

func NewExecutor(cfg Config) *Executor {
	e := &Executor{
		cfg:          cfg,
		denyPatterns: compileDenyPatterns(cfg.DenyCommands),
	}

	if cfg.AgentID != "" && hasCgroupLimits(cfg) {
		if err := setupCgroup(cfg.AgentID, cfg.MemoryLimitMB, cfg.CPUQuotaPercent, cfg.MaxPIDs); err != nil {
			slog.Warn("cgroup setup failed, running without resource limits",
				"agent", cfg.AgentID, "error", err)
		} else {
			e.cgroupOK = true
		}
	}

	return e
}

func hasCgroupLimits(cfg Config) bool {
	return cfg.MemoryLimitMB > 0 || cfg.CPUQuotaPercent > 0 || cfg.MaxPIDs > 0
}

// Run executes a shell command with sandbox constraints.
// The command is checked against the deny-list before spawning.
// On Linux, the child process is placed into the agent's cgroup.
func (e *Executor) Run(ctx context.Context, command string) (*Result, error) {
	if err := checkDenyList(command, e.denyPatterns); err != nil {
		return &Result{
			Stderr:   err.Error(),
			ExitCode: 126,
		}, nil
	}

	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil, fmt.Errorf("sandbox: executor is shut down")
	}
	e.inflight.Add(1)
	e.mu.Unlock()
	defer e.inflight.Done()

	timeout := time.Duration(e.cfg.TimeoutSec) * time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, e.cfg.Shell, "-c", command)
	cmd.Dir = e.cfg.WorkDir

	env := append([]string{}, e.cfg.Env...)
	if len(env) == 0 {
		env = []string{
			"PATH=/usr/local/bin:/usr/bin:/bin",
			"HOME=" + e.cfg.WorkDir,
		}
	}
	cmd.Env = env

	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid: true,
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitWriter{w: &stdout, limit: e.cfg.MaxOutputBytes}
	cmd.Stderr = &limitWriter{w: &stderr, limit: e.cfg.MaxOutputBytes}

	start := time.Now()

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("sandbox: start command: %w", err)
	}

	if e.cgroupOK {
		if err := addPIDToCgroup(e.cfg.AgentID, cmd.Process.Pid); err != nil {
			slog.Debug("cgroup: failed to add pid", "agent", e.cfg.AgentID,
				"pid", cmd.Process.Pid, "error", err)
		}
	}

	err := cmd.Wait()
	duration := time.Since(start)

	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else if ctx.Err() != nil {
			exitCode = 124
		} else {
			return nil, fmt.Errorf("sandbox: wait command: %w", err)
		}
	}

	return &Result{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		ExitCode: exitCode,
		Duration: duration,
	}, nil
}

// Shutdown prevents new commands, waits for in-flight ones,
// and cleans up the agent's cgroup if one was created.
func (e *Executor) Shutdown() {
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
	e.inflight.Wait()

	if e.cgroupOK {
		if err := cleanupCgroup(e.cfg.AgentID); err != nil {
			slog.Debug("cgroup cleanup failed", "agent", e.cfg.AgentID, "error", err)
		}
	}
}

// limitWriter wraps a writer and stops writing after limit bytes.
type limitWriter struct {
	w       *bytes.Buffer
	limit   int64
	written int64
}

func (lw *limitWriter) Write(p []byte) (int, error) {
	remaining := lw.limit - lw.written
	if remaining <= 0 {
		return len(p), nil
	}
	if int64(len(p)) > remaining {
		p = p[:remaining]
	}
	n, err := lw.w.Write(p)
	lw.written += int64(n)
	return n, err
}

// FormatOutput combines stdout and stderr into a single output string,
// trimming trailing whitespace.
func (r *Result) FormatOutput() string {
	out := strings.TrimSpace(r.Stdout)
	if r.Stderr != "" {
		errOut := strings.TrimSpace(r.Stderr)
		if out != "" {
			out += "\n--- stderr ---\n" + errOut
		} else {
			out = errOut
		}
	}
	return out
}
