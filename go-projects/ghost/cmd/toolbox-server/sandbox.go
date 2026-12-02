package main

import (
	"fmt"
	"hash/fnv"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

// agentUser represents a Linux user created for a specific agent.
type agentUser struct {
	uid      int
	gid      int
	username string
}

// agentUserManager creates and caches per-agent Linux users with deterministic UIDs.
// It ensures each agent runs commands under its own UID for process-level isolation.
type agentUserManager struct {
	mu       sync.Mutex
	users    map[string]*agentUser // agentID -> user
	uidInUse map[int]string        // uid -> agentID (collision tracking)
	gid      int                   // GID of the 'agents' group
}

func newAgentUserManager() *agentUserManager {
	gid := lookupGroupID("agents")
	if gid < 0 {
		if out, err := exec.Command("groupadd", "--system", "agents").CombinedOutput(); err != nil {
			slog.Warn("failed to create agents group, using GID 1000",
				"error", err, "output", string(out))
			gid = 1000
		} else {
			gid = lookupGroupID("agents")
			if gid < 0 {
				gid = 1000
			}
		}
	}
	slog.Info("agent user manager ready", "agents_gid", gid)
	return &agentUserManager{
		users:    make(map[string]*agentUser),
		uidInUse: make(map[int]string),
		gid:      gid,
	}
}

func lookupGroupID(name string) int {
	data, err := os.ReadFile("/etc/group")
	if err != nil {
		return -1
	}
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.SplitN(line, ":", 4)
		if len(parts) >= 3 && parts[0] == name {
			if gid, err := strconv.Atoi(parts[2]); err == nil {
				return gid
			}
		}
	}
	return -1
}

func (m *agentUserManager) getOrCreate(agentID string) (*agentUser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if u, ok := m.users[agentID]; ok {
		return u, nil
	}

	h := fnv.New32a()
	h.Write([]byte(agentID))
	hash := h.Sum32()

	username := fmt.Sprintf("gis-%08x", hash)
	baseUID := int(hash%60000) + 10000

	uid := baseUID
	for i := 0; i < 1000; i++ {
		if owner, taken := m.uidInUse[uid]; !taken || owner == agentID {
			break
		}
		uid = 10000 + (uid-10000+1)%60000
	}

	if out, err := exec.Command("useradd",
		"--no-create-home",
		"--shell", "/bin/bash",
		"--uid", strconv.Itoa(uid),
		"--gid", strconv.Itoa(m.gid),
		"--no-log-init",
		username,
	).CombinedOutput(); err != nil {
		outStr := string(out)
		if !strings.Contains(outStr, "already exists") {
			return nil, fmt.Errorf("useradd %s (uid %d): %w: %s", username, uid, err, outStr)
		}
	}

	u := &agentUser{uid: uid, gid: m.gid, username: username}
	m.users[agentID] = u
	m.uidInUse[uid] = agentID
	slog.Info("agent user created", "agent", agentID, "username", username, "uid", uid)
	return u, nil
}

// singleQuote wraps s in single quotes with proper escaping for POSIX sh.
func singleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// sandboxArgs builds the unshare command that creates a mount namespace,
// bind-mounts the agent's workspace to /workspace, hides /mnt/workspace
// from the agent, and drops privileges via setpriv before executing the
// actual command.
//
// Shared read-only resources at /mnt/shared-readonly are inherited from
// the parent namespace (e.g. gcsfuse mounts) and remain accessible as-is.
// hostWorkspace is the real filesystem path to bind at /workspace (e.g.
// /mnt/workspace/world0/agent-1 when --workdir is /mnt/workspace).
func sandboxArgs(shell, command string, user *agentUser, hostWorkspace string) []string {
	ws := hostWorkspace

	var sb strings.Builder

	// Required: bind-mount agent workspace; fail fast if this doesn't work.
	fmt.Fprintf(&sb, "mount --bind %s /workspace || exit 1", singleQuote(ws))

	// Best-effort: hide /mnt/workspace so the agent cannot reach other agents.
	sb.WriteString("; umount -l /mnt/workspace 2>/dev/null")

	// Drop privileges and exec the actual command.
	fmt.Fprintf(&sb,
		"; cd /workspace && exec setpriv --reuid=%d --regid=%d --init-groups -- %s -c %s",
		user.uid, user.gid, shell, singleQuote(command))

	return []string{"unshare", "--mount", "--", "sh", "-c", sb.String()}
}

// passthroughEnvKeys lists env vars inherited from the toolbox-server process
// into the sandboxed agent environment. These are infrastructure secrets
// needed by agent tools (Cursor, Claude Code) that are set on the container
// but not sent in the per-request env from Ghost.
var passthroughEnvKeys = []string{
	"CURSOR_API_KEY",
	"ANTHROPIC_API_KEY",
	"OPENAI_API_KEY",
	"OPENAI_BASE_URL",
	"GITHUB_TOKEN",
	"GH_TOKEN",
}

// sandboxEnv builds the environment for a sandboxed agent process.
func sandboxEnv(user *agentUser, reqEnv map[string]string, toolchainPath string) []string {
	pathVar := "/usr/local/bin:/usr/bin:/bin"
	if toolchainPath != "" {
		pathVar = toolchainPath + ":" + pathVar
	}

	env := []string{
		"HOME=/workspace",
		"USER=" + user.username,
		"AGENT_WORKSPACE=/workspace",
		"PATH=" + pathVar,
		"TERM=xterm-256color",
		// Prevent git from trying to write core.fileMode to .git/config
		// on clone (which triggers a lockfile chmod). safe.directory is
		// set in /etc/gitconfig (Dockerfile) because git ignores it from
		// env vars for security reasons.
		"GIT_CONFIG_COUNT=2",
		"GIT_CONFIG_KEY_0=core.fileMode",
		"GIT_CONFIG_VALUE_0=false",
		"GIT_CONFIG_KEY_1=core.sharedRepository",
		"GIT_CONFIG_VALUE_1=umask",
	}

	for _, key := range passthroughEnvKeys {
		if _, overridden := reqEnv[key]; overridden {
			continue
		}
		if val := os.Getenv(key); val != "" {
			env = append(env, key+"="+val)
		}
	}

	for k, v := range reqEnv {
		switch k {
		case "AGENT_WORKSPACE":
			continue // already set to /workspace
		default:
			env = append(env, k+"="+v)
		}
	}

	return env
}
