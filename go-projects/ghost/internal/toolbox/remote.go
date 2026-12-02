package toolbox

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
)

// RemoteExecutor sends commands to a toolbox-server container over HTTP.
// It implements sandbox.Runner.
type RemoteExecutor struct {
	baseURL        string
	client         *http.Client
	timeoutSec     int
	maxOutputBytes int64
	artifactDir    string
	agentWorkdir   string
	envMu          sync.Mutex
	envOverrides   map[string]string
}

// NewRemoteExecutor creates an executor targeting a toolbox-server at baseURL.
func NewRemoteExecutor(baseURL string, timeoutSec int, maxOutputBytes int64) *RemoteExecutor {
	return &RemoteExecutor{
		baseURL:        baseURL,
		timeoutSec:     timeoutSec,
		maxOutputBytes: maxOutputBytes,
		client: &http.Client{
			Timeout: time.Duration(timeoutSec+10) * time.Second,
		},
	}
}

// SetArtifactDir configures the directory the toolbox-server should scan
// for newly created files after each command execution.
func (e *RemoteExecutor) SetArtifactDir(dir string) { e.artifactDir = dir }
func (e *RemoteExecutor) SetWorkdir(dir string)     { e.agentWorkdir = dir }

// SetEnv replaces the env map sent with each /exec request. Safe for concurrent use with Run.
func (e *RemoteExecutor) SetEnv(env map[string]string) {
	e.envMu.Lock()
	defer e.envMu.Unlock()
	if env == nil {
		e.envOverrides = nil
		return
	}
	e.envOverrides = maps.Clone(env)
}

func (e *RemoteExecutor) snapshotEnv() map[string]string {
	e.envMu.Lock()
	defer e.envMu.Unlock()
	if len(e.envOverrides) == 0 {
		return nil
	}
	return maps.Clone(e.envOverrides)
}

type remoteExecRequest struct {
	Command        string            `json:"command"`
	TimeoutSec     int               `json:"timeout_sec"`
	MaxOutputBytes int64             `json:"max_output_bytes"`
	ArtifactDir    string            `json:"artifact_dir,omitempty"`
	Workdir        string            `json:"workdir,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
}

type remoteArtifact struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	MimeType string `json:"mime_type"`
}

type remoteExecResponse struct {
	Stdout     string           `json:"stdout"`
	Stderr     string           `json:"stderr"`
	ExitCode   int              `json:"exit_code"`
	DurationMs int64            `json:"duration_ms"`
	Artifacts  []remoteArtifact `json:"artifacts,omitempty"`
}

func (e *RemoteExecutor) Run(ctx context.Context, command string) (*sandbox.Result, error) {
	body, err := json.Marshal(remoteExecRequest{
		Command:        command,
		TimeoutSec:     e.timeoutSec,
		MaxOutputBytes: e.maxOutputBytes,
		ArtifactDir:    e.artifactDir,
		Workdir:        e.agentWorkdir,
		Env:            e.snapshotEnv(),
	})
	if err != nil {
		return nil, fmt.Errorf("remote exec: marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.baseURL+"/exec", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("remote exec: create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("remote exec: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 10*1024*1024))
	if err != nil {
		return nil, fmt.Errorf("remote exec: read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("remote exec: server returned %d: %s", resp.StatusCode, string(respBody))
	}

	var execResp remoteExecResponse
	if err := json.Unmarshal(respBody, &execResp); err != nil {
		return nil, fmt.Errorf("remote exec: decode response: %w", err)
	}

	result := &sandbox.Result{
		Stdout:   execResp.Stdout,
		Stderr:   execResp.Stderr,
		ExitCode: execResp.ExitCode,
		Duration: time.Duration(execResp.DurationMs) * time.Millisecond,
	}

	for _, a := range execResp.Artifacts {
		result.Artifacts = append(result.Artifacts, sandbox.Artifact{
			Path:     a.Path,
			Size:     a.Size,
			MimeType: a.MimeType,
		})
	}

	return result, nil
}

func (e *RemoteExecutor) Shutdown() {}

// remoteStreamEvent mirrors the NDJSON events from /exec-stream.
type remoteStreamEvent struct {
	Type       string           `json:"type"`
	Line       string           `json:"line,omitempty"`
	ExitCode   int              `json:"exit_code,omitempty"`
	DurationMs int64            `json:"duration_ms,omitempty"`
	Artifacts  []remoteArtifact `json:"artifacts,omitempty"`
	Error      string           `json:"error,omitempty"`
}

// RunStream executes a command via /exec-stream and calls onProgress for
// each stdout line as it arrives. Returns the final Result when complete.
func (e *RemoteExecutor) RunStream(ctx context.Context, command string, onProgress func(sandbox.ProgressEvent)) (*sandbox.Result, error) {
	body, err := json.Marshal(remoteExecRequest{
		Command:     command,
		TimeoutSec:  e.timeoutSec,
		ArtifactDir: e.artifactDir,
		Workdir:     e.agentWorkdir,
		Env:         e.snapshotEnv(),
	})
	if err != nil {
		return nil, fmt.Errorf("remote exec-stream: marshal: %w", err)
	}

	streamClient := &http.Client{
		Timeout: time.Duration(e.timeoutSec+10) * time.Second,
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.baseURL+"/exec-stream", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("remote exec-stream: create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := streamClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("remote exec-stream: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("remote exec-stream: server returned %d: %s", resp.StatusCode, string(respBody))
	}

	var stdoutLines []string
	var doneEvt remoteStreamEvent

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 256*1024), 256*1024)
	for scanner.Scan() {
		var evt remoteStreamEvent
		if err := json.Unmarshal(scanner.Bytes(), &evt); err != nil {
			continue
		}
		switch evt.Type {
		case "stdout":
			stdoutLines = append(stdoutLines, evt.Line)
			if onProgress != nil {
				onProgress(sandbox.ProgressEvent{Line: evt.Line})
			}
		case "done":
			doneEvt = evt
		}
	}

	result := &sandbox.Result{
		Stdout:   strings.Join(stdoutLines, "\n"),
		Stderr:   doneEvt.Line,
		ExitCode: doneEvt.ExitCode,
		Duration: time.Duration(doneEvt.DurationMs) * time.Millisecond,
	}

	for _, a := range doneEvt.Artifacts {
		result.Artifacts = append(result.Artifacts, sandbox.Artifact{
			Path:     a.Path,
			Size:     a.Size,
			MimeType: a.MimeType,
		})
	}

	if doneEvt.Error != "" {
		result.Stderr = doneEvt.Error
	}

	return result, nil
}

// Healthy checks if the remote toolbox-server is reachable.
func (e *RemoteExecutor) Healthy() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.baseURL+"/healthz", nil)
	if err != nil {
		return false
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// RemoteWorkspaceClient provides workspace file read/write operations via
// the toolbox-server's /workspace/read and /workspace/write HTTP endpoints.
type RemoteWorkspaceClient struct {
	baseURL string
	client  *http.Client
}

// NewRemoteWorkspaceClient creates a client targeting a toolbox-server.
func NewRemoteWorkspaceClient(baseURL string) *RemoteWorkspaceClient {
	return &RemoteWorkspaceClient{
		baseURL: baseURL,
		client:  &http.Client{Timeout: 30 * time.Second},
	}
}

type wsReadRequest struct {
	AgentID string `json:"agent_id"`
	Path    string `json:"path"`
}

type wsReadResponse struct {
	Content string `json:"content,omitempty"`
	Size    int    `json:"size,omitempty"`
	Error   string `json:"error,omitempty"`
}

type wsWriteRequest struct {
	AgentID string `json:"agent_id"`
	Path    string `json:"path"`
	Content string `json:"content"`
}

type wsWriteResponse struct {
	BytesWritten int    `json:"bytes_written,omitempty"`
	Error        string `json:"error,omitempty"`
}

// ReadFile reads a file from the agent's workspace (or a shared directory)
// via the toolbox-server's /workspace/read endpoint.
func (c *RemoteWorkspaceClient) ReadFile(ctx context.Context, agentID, path string) (string, error) {
	content, _, err := c.ReadFileSized(ctx, agentID, path)
	return content, err
}

// ReadFileSized reads a workspace file and also reports the file's true size on
// disk. The server truncates large reads, so a caller that needs the whole file
// (e.g. building an attachment) compares size against len(content).
func (c *RemoteWorkspaceClient) ReadFileSized(ctx context.Context, agentID, path string) (string, int, error) {
	body, err := json.Marshal(wsReadRequest{AgentID: agentID, Path: path})
	if err != nil {
		return "", 0, fmt.Errorf("workspace read: marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/workspace/read", bytes.NewReader(body))
	if err != nil {
		return "", 0, fmt.Errorf("workspace read: create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("workspace read: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 10*1024*1024))
	if err != nil {
		return "", 0, fmt.Errorf("workspace read: read response: %w", err)
	}

	var wsResp wsReadResponse
	if err := json.Unmarshal(respBody, &wsResp); err != nil {
		return "", 0, fmt.Errorf("workspace read: decode: %w", err)
	}
	if wsResp.Error != "" {
		return "", 0, fmt.Errorf("%s", wsResp.Error)
	}
	return wsResp.Content, wsResp.Size, nil
}

// WriteFile writes content to a file in the agent's workspace via the
// toolbox-server's /workspace/write endpoint.
func (c *RemoteWorkspaceClient) WriteFile(ctx context.Context, agentID, path, content string) (int, error) {
	body, err := json.Marshal(wsWriteRequest{AgentID: agentID, Path: path, Content: content})
	if err != nil {
		return 0, fmt.Errorf("workspace write: marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/workspace/write", bytes.NewReader(body))
	if err != nil {
		return 0, fmt.Errorf("workspace write: create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("workspace write: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return 0, fmt.Errorf("workspace write: read response: %w", err)
	}

	var wsResp wsWriteResponse
	if err := json.Unmarshal(respBody, &wsResp); err != nil {
		return 0, fmt.Errorf("workspace write: decode: %w", err)
	}
	if wsResp.Error != "" {
		return 0, fmt.Errorf("%s", wsResp.Error)
	}
	return wsResp.BytesWritten, nil
}

// Healthy checks if the workspace endpoints are available.
func (c *RemoteWorkspaceClient) Healthy() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/healthz", nil)
	if err != nil {
		return false
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}
