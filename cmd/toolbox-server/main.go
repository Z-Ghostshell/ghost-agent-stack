package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Z-Ghostshell/ghost/internal/cloudlog"
)

func main() {
	port := flag.Int("port", 9090, "listen port")
	shell := flag.String("shell", "/bin/bash", "shell to use for command execution")
	workdir := flag.String("workdir", "", "working directory for commands (defaults to current dir)")
	multiAgent := flag.Bool("multi-agent", false, "enable per-agent mount namespace isolation")
	sharedReadonly := flag.String("shared-readonly", "", "path to shared read-only resources (bind-mounted into agent namespaces)")
	sharedDirsFlag := flag.String("shared-dirs", "", "comma-separated prefix:path pairs for workspace.read (e.g. site-templates:/mnt/shared-readonly/site-templates)")
	toolchainPath := flag.String("toolchain-path", "", "extra PATH prefix for sandboxed agent processes (e.g. /opt/toolchain/shims:/opt/toolchain/python/bin)")
	flag.Parse()

	if *workdir == "" {
		wd, _ := os.Getwd()
		*workdir = wd
	}

	// Fall back to environment variables when flags aren't provided.
	if *sharedDirsFlag == "" {
		*sharedDirsFlag = os.Getenv("SHARED_DIRS")
	}
	if *sharedReadonly == "" {
		*sharedReadonly = os.Getenv("SHARED_READONLY")
	}
	if *toolchainPath == "" {
		*toolchainPath = os.Getenv("TOOLCHAIN_PATH")
	}

	logger, logShutdown, err := cloudlog.Init(context.Background())
	if err != nil {
		slog.Error("failed to initialize cloudlog", "error", err)
		os.Exit(1)
	}
	defer logShutdown()
	slog.SetDefault(logger)

	srv := &server{
		shell:          *shell,
		workdir:        *workdir,
		multiAgent:     *multiAgent,
		sharedReadonly: *sharedReadonly,
		sharedDirs:     parseSharedDirs(*sharedDirsFlag),
		toolchainPath:  *toolchainPath,
	}

	if *multiAgent {
		srv.userMgr = newAgentUserManager()
		_ = os.MkdirAll("/workspace", 0o755)
		slog.Info("multi-agent namespace isolation enabled")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /exec", srv.handleExec)
	mux.HandleFunc("POST /exec-stream", srv.handleExecStream)
	mux.HandleFunc("POST /workspace/read", srv.handleWorkspaceRead)
	mux.HandleFunc("POST /workspace/write", srv.handleWorkspaceWrite)
	mux.HandleFunc("GET /healthz", srv.handleHealthz)

	addr := fmt.Sprintf(":%d", *port)
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		slog.Info("toolbox-server listening", "addr", addr, "workdir", *workdir, "multi_agent", *multiAgent)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("server error", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}

type server struct {
	shell          string
	workdir        string
	multiAgent     bool
	sharedReadonly string
	sharedDirs     map[string]string // virtual prefix -> physical path
	toolchainPath  string
	userMgr        *agentUserManager
}

type execRequest struct {
	Command        string            `json:"command"`
	TimeoutSec     int               `json:"timeout_sec"`
	MaxOutputBytes int64             `json:"max_output_bytes"`
	ArtifactDir    string            `json:"artifact_dir,omitempty"`
	Workdir        string            `json:"workdir,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
	Cgroup         *cgroupLimits     `json:"cgroup,omitempty"`
}

type execResponse struct {
	Stdout     string     `json:"stdout"`
	Stderr     string     `json:"stderr"`
	ExitCode   int        `json:"exit_code"`
	DurationMs int64      `json:"duration_ms"`
	Artifacts  []artifact `json:"artifacts,omitempty"`
}

type artifact struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	MimeType string `json:"mime_type"`
}

// execContext holds a prepared command and its associated artifact directory.
type execContext struct {
	cmd         *exec.Cmd
	artifactDir string
	agentID     string // set when cgroup limits should be applied after Start()
}

// prepareExec builds the command for execution. In multi-agent mode with a
// known AGENT_ID, it wraps the command in a mount namespace with privilege
// dropping. Otherwise it falls back to the legacy direct-exec path.
func (s *server) prepareExec(ctx context.Context, req execRequest) (*execContext, error) {
	agentID := req.Env["AGENT_ID"]

	if s.multiAgent && agentID != "" {
		user, err := s.userMgr.getOrCreate(agentID)
		if err != nil {
			return nil, fmt.Errorf("create agent user: %w", err)
		}

		workspaceDir := filepath.Join(s.workdir, agentID)
		if w := strings.TrimSpace(req.Workdir); w != "" && filepath.IsAbs(w) {
			cw := filepath.Clean(w)
			root := filepath.Clean(s.workdir)
			if cw != root && isUnderDir(cw, root) {
				workspaceDir = cw
			}
		}
		_ = os.MkdirAll(workspaceDir, 0o755)
		// Chown to the agent user so the sandboxed process can write.
		// The directory is root-owned after MkdirAll; without chown the
		// agent gets EPERM.
		_ = os.Chown(workspaceDir, user.uid, user.gid)

		args := sandboxArgs(s.shell, req.Command, user, workspaceDir)
		cmd := exec.CommandContext(ctx, args[0], args[1:]...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Env = sandboxEnv(user, req.Env, s.toolchainPath)

		artifactDir := workspaceDir
		if req.ArtifactDir != "" {
			artifactDir = req.ArtifactDir
		}

		// Set up per-agent cgroup if limits are provided.
		var cgroupAgent string
		if req.Cgroup != nil {
			if err := setupCgroup(agentID, *req.Cgroup); err != nil {
				slog.Warn("cgroup setup failed", "agent", agentID, "error", err)
			} else {
				cgroupAgent = agentID
			}
		}

		return &execContext{cmd: cmd, artifactDir: artifactDir, agentID: cgroupAgent}, nil
	}

	cmdDir, envList := s.resolveExecLegacy(req)
	cmd := exec.CommandContext(ctx, s.shell, "-c", req.Command)
	cmd.Dir = cmdDir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if len(envList) > 0 {
		cmd.Env = append(os.Environ(), envList...)
	}

	return &execContext{cmd: cmd, artifactDir: req.ArtifactDir}, nil
}

func (s *server) handleExec(w http.ResponseWriter, r *http.Request) {
	var req execRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}
	if req.Command == "" {
		http.Error(w, `{"error":"command required"}`, http.StatusBadRequest)
		return
	}
	if req.TimeoutSec <= 0 {
		req.TimeoutSec = 60
	}
	if req.MaxOutputBytes <= 0 {
		req.MaxOutputBytes = 65536
	}

	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(req.TimeoutSec)*time.Second)
	defer cancel()

	ec, err := s.prepareExec(ctx, req)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusInternalServerError)
		return
	}

	var beforeFiles map[string]struct{}
	if ec.artifactDir != "" {
		beforeFiles = snapshotDir(ec.artifactDir)
	}

	var stdout, stderr bytes.Buffer
	ec.cmd.Stdout = &limitWriter{w: &stdout, limit: req.MaxOutputBytes}
	ec.cmd.Stderr = &limitWriter{w: &stderr, limit: req.MaxOutputBytes}

	start := time.Now()
	startErr := ec.cmd.Start()
	if startErr == nil && ec.agentID != "" {
		_ = addPIDToCgroup(ec.agentID, ec.cmd.Process.Pid)
	}
	var runErr error
	if startErr != nil {
		runErr = startErr
	} else {
		runErr = ec.cmd.Wait()
	}
	duration := time.Since(start)

	exitCode := 0
	if runErr != nil {
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else if ctx.Err() != nil {
			exitCode = 124
		}
	}

	resp := execResponse{
		Stdout:     stdout.String(),
		Stderr:     stderr.String(),
		ExitCode:   exitCode,
		DurationMs: duration.Milliseconds(),
	}
	if ec.artifactDir != "" {
		resp.Artifacts = diffDir(ec.artifactDir, beforeFiles)
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

// streamEvent is one NDJSON line written during /exec-stream.
type streamEvent struct {
	Type       string     `json:"type"`                  // "stdout", "stderr", "done"
	Line       string     `json:"line,omitempty"`        // raw line content (stdout/stderr)
	ExitCode   int        `json:"exit_code,omitempty"`   // only on "done"
	DurationMs int64      `json:"duration_ms,omitempty"` // only on "done"
	Artifacts  []artifact `json:"artifacts,omitempty"`   // only on "done"
	Error      string     `json:"error,omitempty"`       // only on "done" if execution failed
}

func (s *server) handleExecStream(w http.ResponseWriter, r *http.Request) {
	var req execRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}
	if req.Command == "" {
		http.Error(w, `{"error":"command required"}`, http.StatusBadRequest)
		return
	}
	if req.TimeoutSec <= 0 {
		req.TimeoutSec = 60
	}

	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(req.TimeoutSec)*time.Second)
	defer cancel()

	ec, err := s.prepareExec(ctx, req)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusInternalServerError)
		return
	}

	var beforeFiles map[string]struct{}
	if ec.artifactDir != "" {
		beforeFiles = snapshotDir(ec.artifactDir)
	}

	stdoutPipe, err := ec.cmd.StdoutPipe()
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"stdout pipe: %v"}`, err), http.StatusInternalServerError)
		return
	}
	stderrPipe, err := ec.cmd.StderrPipe()
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"stderr pipe: %v"}`, err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	flusher, canFlush := w.(http.Flusher)

	enc := json.NewEncoder(w)
	writeLine := func(evt streamEvent) {
		_ = enc.Encode(evt)
		if canFlush {
			flusher.Flush()
		}
	}

	start := time.Now()
	if err := ec.cmd.Start(); err != nil {
		writeLine(streamEvent{Type: "done", Error: err.Error(), ExitCode: 1})
		return
	}
	if ec.agentID != "" {
		_ = addPIDToCgroup(ec.agentID, ec.cmd.Process.Pid)
	}

	var stderrBuf bytes.Buffer
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		scanner := bufio.NewScanner(stderrPipe)
		scanner.Buffer(make([]byte, 256*1024), 256*1024)
		for scanner.Scan() {
			stderrBuf.WriteString(scanner.Text() + "\n")
		}
	}()

	scanner := bufio.NewScanner(stdoutPipe)
	scanner.Buffer(make([]byte, 256*1024), 256*1024)
	for scanner.Scan() {
		writeLine(streamEvent{Type: "stdout", Line: scanner.Text()})
	}

	waitErr := ec.cmd.Wait()
	<-stderrDone
	duration := time.Since(start)

	exitCode := 0
	if waitErr != nil {
		if exitErr, ok := waitErr.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else if ctx.Err() != nil {
			exitCode = 124
		}
	}

	doneEvt := streamEvent{
		Type:       "done",
		ExitCode:   exitCode,
		DurationMs: duration.Milliseconds(),
	}
	if stderrBuf.Len() > 0 {
		doneEvt.Line = strings.TrimSpace(stderrBuf.String())
	}
	if ec.artifactDir != "" {
		doneEvt.Artifacts = diffDir(ec.artifactDir, beforeFiles)
	}
	writeLine(doneEvt)
}

// resolveExecLegacy is the original (non-sandboxed) command resolution.
func (s *server) resolveExecLegacy(req execRequest) (dir string, env []string) {
	dir = s.workdir
	if req.Workdir != "" && strings.HasPrefix(req.Workdir, "/mnt/workspace/") {
		_ = os.MkdirAll(req.Workdir, 0o755)
		dir = req.Workdir
	}
	for k, v := range req.Env {
		env = append(env, k+"="+v)
	}
	return dir, env
}

func parseSharedDirs(s string) map[string]string {
	if s == "" {
		return nil
	}
	dirs := make(map[string]string)
	for _, pair := range strings.Split(s, ",") {
		parts := strings.SplitN(strings.TrimSpace(pair), ":", 2)
		if len(parts) == 2 {
			dirs[parts[0]] = parts[1]
		}
	}
	return dirs
}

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

func snapshotDir(dir string) map[string]struct{} {
	files := make(map[string]struct{})
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		files[path] = struct{}{}
		return nil
	})
	return files
}

func diffDir(dir string, before map[string]struct{}) []artifact {
	var arts []artifact
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if _, existed := before[path]; existed {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		arts = append(arts, artifact{
			Path:     path,
			Size:     info.Size(),
			MimeType: mimeFromPath(path),
		})
		return nil
	})
	return arts
}

func mimeFromPath(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	if mt := mime.TypeByExtension(ext); mt != "" {
		return mt
	}
	switch ext {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	default:
		return "application/octet-stream"
	}
}
