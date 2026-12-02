package sandbox

import (
	"path/filepath"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
)

// CLIPolicyEngine classifies shell commands into cost tiers based on the
// first token (binary name). It enforces allow/deny and reports the
// action-point cost for each invocation.
//
// When no policy is configured (nil engine), all commands are allowed and
// cost resolution falls back to the registry default.
type CLIPolicyEngine struct {
	mode        string // "allowlist" or "denylist"
	defaultCost int
	lookup      map[string]tierEntry
	tierCosts   map[string]int // tier name → cost, excluding "denied"
}

type tierEntry struct {
	denied bool
	cost   int
}

// ClassifyResult holds the outcome of classifying a shell command.
type ClassifyResult struct {
	Allowed bool
	Cost    int
	Binary  string
	Reason  string // non-empty when denied
}

// NewCLIPolicyEngine builds a policy engine from the world config.
// Returns nil if cfg is nil (no policy configured).
func NewCLIPolicyEngine(cfg *config.CLIPolicy) *CLIPolicyEngine {
	if cfg == nil {
		return nil
	}
	e := &CLIPolicyEngine{
		mode:        cfg.Mode,
		defaultCost: cfg.DefaultCost,
		lookup:      make(map[string]tierEntry),
		tierCosts:   make(map[string]int),
	}
	for tierName, tier := range cfg.Tiers {
		isDenied := tierName == "denied"
		if !isDenied {
			e.tierCosts[tierName] = tier.Cost
		}
		for _, cmd := range tier.Commands {
			e.lookup[cmd] = tierEntry{denied: isDenied, cost: tier.Cost}
		}
	}
	return e
}

// ActionCosts returns named cost tiers for the briefing table (plus "default"
// in denylist mode). Denied commands are omitted.
func (e *CLIPolicyEngine) ActionCosts() map[string]int {
	if e == nil {
		return nil
	}
	out := make(map[string]int, len(e.tierCosts)+1)
	for name, cost := range e.tierCosts {
		out[name] = cost
	}
	if e.mode != "allowlist" {
		out["default"] = e.defaultCost
	}
	return out
}

// Classify determines whether a command is allowed and its action-point cost.
// It first checks staticDenyPatterns (hardcoded safety net), then extracts the
// first token and looks it up in the tier map.
func (e *CLIPolicyEngine) Classify(command string) ClassifyResult {
	if err := checkDenyList(command, staticDenyPatterns); err != nil {
		return ClassifyResult{
			Allowed: false,
			Binary:  extractBinary(command),
			Reason:  err.Error(),
		}
	}

	binary := extractBinary(command)

	entry, found := e.lookup[binary]
	if found {
		if entry.denied {
			return ClassifyResult{
				Allowed: false,
				Cost:    0,
				Binary:  binary,
				Reason:  "command blocked by CLI policy (denied tier)",
			}
		}
		return ClassifyResult{Allowed: true, Cost: entry.cost, Binary: binary}
	}

	// Unknown binary: behavior depends on mode.
	if e.mode == "allowlist" {
		return ClassifyResult{
			Allowed: false,
			Binary:  binary,
			Reason:  "command not in CLI policy allowlist",
		}
	}
	return ClassifyResult{Allowed: true, Cost: e.defaultCost, Binary: binary}
}

// extractBinary returns the first whitespace-delimited token from a command
// string, with any leading path stripped (e.g. "/usr/bin/python" → "python").
// Handles leading environment variable assignments (e.g. "FOO=bar python ..."
// → "python").
func extractBinary(command string) string {
	command = strings.TrimSpace(command)
	for {
		token, rest, _ := strings.Cut(command, " ")
		if token == "" {
			return ""
		}
		// Skip env var assignments like KEY=value.
		if strings.Contains(token, "=") && !strings.HasPrefix(token, "=") {
			command = strings.TrimSpace(rest)
			continue
		}
		return filepath.Base(token)
	}
}
