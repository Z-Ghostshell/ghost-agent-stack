package control

import (
	"strconv"
	"strings"
)

// GitHubTokenInGhostDevtoolsEnv is true when the merged devtools env Ghost sends includes a
// non-empty GITHUB_TOKEN or GH_TOKEN. Tokens supplied only via the toolbox-server container
// (docker env) are not visible here — see passthroughEnvKeys in cmd/toolbox-server/sandbox.go.
func (p *Plane) GitHubTokenInGhostDevtoolsEnv(agentID string) bool {
	p.mu.RLock()
	ma, ok := p.agents[agentID]
	p.mu.RUnlock()
	if !ok || ma.devtoolsRemote == nil {
		return false
	}
	m := ma.mergedDevtoolsEnv()
	return tokenSet(m, "GITHUB_TOKEN") || tokenSet(m, "GH_TOKEN")
}

func tokenSet(m map[string]string, k string) bool {
	return strings.TrimSpace(m[k]) != ""
}

// RedactedDevtoolsEnvForLog returns the merged devtools /exec environment for an agent with
// sensitive values truncated for safe logging. Returns nil if the agent is missing or has no devtools executor.
func (p *Plane) RedactedDevtoolsEnvForLog(agentID string) map[string]string {
	p.mu.RLock()
	ma, ok := p.agents[agentID]
	p.mu.RUnlock()
	if !ok || ma.devtoolsRemote == nil {
		return nil
	}
	return redactDevtoolsEnvForLog(ma.mergedDevtoolsEnv())
}

func redactDevtoolsEnvForLog(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = redactEnvValueForLog(k, v)
	}
	return out
}

func redactEnvValueForLog(key, val string) string {
	if val == "" {
		return ""
	}
	if sensitiveEnvKey(key) {
		return redactSecretString(val)
	}
	return val
}

func sensitiveEnvKey(key string) bool {
	k := strings.ToUpper(strings.TrimSpace(key))
	switch k {
	case "AGENT_ID", "AGENT_WORKSPACE", "SSH_AUTH_SOCK", "HOME", "USER", "PATH", "TERM":
		return false
	}
	// Git config env pairs (not secrets) use keys like GIT_CONFIG_KEY_0
	if strings.HasPrefix(k, "GIT_CONFIG_") {
		return false
	}
	if strings.Contains(k, "TOKEN") || strings.Contains(k, "SECRET") || strings.Contains(k, "PASSWORD") {
		return true
	}
	if strings.Contains(k, "CREDENTIAL") || strings.Contains(k, "PRIVATE_KEY") {
		return true
	}
	if strings.Contains(k, "API_KEY") {
		return true
	}
	if strings.HasSuffix(k, "_KEY") {
		return true
	}
	return false
}

func redactSecretString(s string) string {
	runes := []rune(s)
	n := len(runes)
	if n <= 4 {
		return "·redacted·"
	}
	prefix := 4
	if n < 12 {
		prefix = min(2, n/2)
	}
	head := string(runes[:prefix])
	tailN := 0
	if n >= 16 {
		tailN = 2
	}
	var tail string
	if tailN > 0 {
		tail = string(runes[n-tailN:])
	}
	return head + "…" + tail + " (len=" + strconv.Itoa(n) + ")"
}
