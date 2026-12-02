package toolbox

import (
	"bufio"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

const remotePort = 9090

// LoadResult holds the workspace tools and the shared executor
// created from a toolbox manifest. The caller must shut down the executor
// when the owning agent stops.
type LoadResult struct {
	Tools    []tools.Tool
	Executor sandbox.Runner
	Skills   string // auto-generated usage docs for the system prompt
}

// PeekName reads only the manifest name from a toolbox.yaml without
// spinning up an executor. Useful for checking whether a toolbox is
// allowed before committing to the full load.
func PeekName(source string) (string, error) {
	m, err := LoadManifest(source)
	if err != nil {
		return "", err
	}
	return m.Name, nil
}

// Load reads a toolbox manifest from source, builds an executor (remote
// container if available, local sandbox otherwise), and returns
// WorkspaceTool instances for each declared CLI.
// If filter is non-empty, only tools whose names appear in filter are loaded.
// promptDebugDir is the paths.prompt_debug root (optional); when non-empty, coding-agent tools write cursor-cli JSON dumps.
func Load(source string, filter []string, agentID, promptDebugDir string) (*LoadResult, error) {
	manifest, err := LoadManifest(source)
	if err != nil {
		return nil, err
	}

	executor, mode := ResolveExecutor(manifest, source, agentID)

	slog.Debug("toolbox executor resolved",
		"name", manifest.Name, "mode", mode, "source", source)

	return buildResult(manifest, filter, executor, agentID, promptDebugDir)
}

// ResolveExecutor probes for a remote toolbox-server in order:
//  1. localhost:{port}  — sidecar in the same pod (K8s shared network namespace)
//  2. toolbox-{name}:{port} — separate Deployment reachable via DNS/Service
//
// The first healthy endpoint wins. If neither responds, falls back to a
// local sandbox. Returns the runner and a mode string.
func ResolveExecutor(m *Manifest, source, agentID string) (sandbox.Runner, string) {
	candidates := []string{
		fmt.Sprintf("http://localhost:%d", remotePort),
		fmt.Sprintf("http://toolbox-%s:%d", m.Name, remotePort),
	}

	for _, url := range candidates {
		remote := newConfiguredRemote(url, m, agentID)
		if remote.Healthy() {
			slog.Debug("toolbox: remote executor connected", "name", m.Name, "url", url)
			return remote, "remote"
		}
		slog.Debug("toolbox: remote not healthy, trying next", "name", m.Name, "url", url)
	}

	local, err := buildLocalExecutor(m, source, agentID)
	if err != nil {
		slog.Warn("toolbox: local executor failed, using remote stub",
			"name", m.Name, "error", err)
		last := newConfiguredRemote(candidates[len(candidates)-1], m, agentID)
		return last, "remote-unverified"
	}
	return local, "local"
}

func newConfiguredRemote(url string, m *Manifest, agentID string) *RemoteExecutor {
	remote := NewRemoteExecutor(url, m.Defaults.TimeoutSec, m.Defaults.MaxOutputBytes)
	if agentID != "" {
		agentWS := filepath.Join("/mnt/workspace", agentID)
		remote.SetArtifactDir(agentWS)
		remote.SetWorkdir(agentWS)
		remote.SetEnv(map[string]string{
			"AGENT_ID":        agentID,
			"AGENT_WORKSPACE": agentWS,
		})
	}
	return remote
}

func buildLocalExecutor(m *Manifest, source, agentID string) (*sandbox.Executor, error) {
	wsRoot := filepath.Dir(source)
	root := m.Workspace.Root
	if m.Workspace.LocalRoot != "" {
		root = m.Workspace.LocalRoot
	}
	if root == "" {
		root = os.Getenv("WORKSPACE_ROOT")
	}
	if root != "" {
		if filepath.IsAbs(root) {
			wsRoot = root
		} else {
			wsRoot = filepath.Join(wsRoot, root)
		}
	}
	wsRoot, err := filepath.Abs(wsRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace root: %w", err)
	}
	if _, err := os.Stat(wsRoot); err != nil {
		return nil, fmt.Errorf("workspace root %q: %w", wsRoot, err)
	}

	env := buildEnv(m, wsRoot)
	cfg := sandbox.Config{
		WorkDir:        wsRoot,
		Shell:          m.Workspace.Shell,
		TimeoutSec:     m.Workspace.TimeoutSec,
		MaxOutputBytes: m.Workspace.MaxOutputBytes,
		AgentID:        agentID,
		Env:            env,
	}
	return sandbox.NewExecutor(cfg), nil
}

func buildResult(m *Manifest, filter []string, executor sandbox.Runner, agentID, promptDebugDir string) (*LoadResult, error) {
	filterSet := make(map[string]bool, len(filter))
	for _, name := range filter {
		filterSet[name] = true
	}

	var result LoadResult
	result.Executor = executor

	var skillsBuilder strings.Builder
	skillsBuilder.WriteString("## Available Workspace Tools (" + m.Name + ")\n\n")

	for _, entry := range m.Tools {
		if len(filterSet) > 0 && !filterSet[entry.Name] {
			continue
		}

		prefixedName := m.Name + "." + entry.Name
		desc := tools.BuildToolDescription(entry.Description, entry.Usage)
		wt := tools.NewWorkspaceTool(prefixedName, entry.Binary, desc, executor, promptDebugDir, agentID)
		result.Tools = append(result.Tools, wt)

		skillsBuilder.WriteString("### " + prefixedName + "\n")
		if entry.Usage != "" {
			skillsBuilder.WriteString("```\n")
			skillsBuilder.WriteString(strings.TrimSpace(entry.Usage))
			skillsBuilder.WriteString("\n```\n")
		}
		skillsBuilder.WriteByte('\n')
	}

	result.Skills = strings.TrimSpace(skillsBuilder.String())
	return &result, nil
}

func buildEnv(m *Manifest, wsRoot string) []string {
	envMap := make(map[string]string)

	if m.Workspace.EnvFile != "" {
		envFilePath := filepath.Join(wsRoot, m.Workspace.EnvFile)
		parseEnvFile(envFilePath, envMap)
	}

	for k, v := range m.Workspace.Env {
		envMap[k] = v
	}

	pathParts := make([]string, 0, len(m.Workspace.PathAdd)+3)
	for _, p := range m.Workspace.PathAdd {
		if filepath.IsAbs(p) {
			pathParts = append(pathParts, p)
		} else {
			pathParts = append(pathParts, filepath.Join(wsRoot, p))
		}
	}
	pathParts = append(pathParts, "/usr/local/bin", "/usr/bin", "/bin")
	envMap["PATH"] = strings.Join(pathParts, ":")

	if _, ok := envMap["HOME"]; !ok {
		envMap["HOME"] = wsRoot
	}
	if _, ok := envMap["WORKSPACE_ROOT"]; !ok {
		envMap["WORKSPACE_ROOT"] = wsRoot
	}

	env := make([]string, 0, len(envMap))
	for k, v := range envMap {
		env = append(env, k+"="+v)
	}
	return env
}

// parseEnvFile reads a .env-style file, extracting KEY=VALUE pairs.
// Lines beginning with # are skipped, as are shell directives
// (source, export-only, if/fi, function calls, PATH_add, etc.).
func parseEnvFile(path string, dst map[string]string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		line = strings.TrimPrefix(line, "export ")

		if isShellDirective(line) {
			continue
		}

		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}

		key := strings.TrimSpace(line[:idx])
		value := strings.TrimSpace(line[idx+1:])

		if strings.ContainsAny(key, " \t$(){}") {
			continue
		}

		value = strings.Trim(value, `"'`)
		dst[key] = value
	}
}

func isShellDirective(line string) bool {
	prefixes := []string{
		"source ", ".", "if ", "fi", "else", "then",
		"for ", "done", "do", "case ", "esac",
		"function ", "PATH_add ", "eval ",
	}
	for _, p := range prefixes {
		if strings.HasPrefix(line, p) {
			return true
		}
	}
	return !strings.Contains(line, "=")
}
