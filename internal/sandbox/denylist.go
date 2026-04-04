package sandbox

import (
	"fmt"
	"regexp"
)

// DefaultDenyCommands lists commands blocked before spawning.
// This is a soft safety layer — bypassable via encoding tricks.
// Hard enforcement comes from Phase 2 namespaces.
var DefaultDenyCommands = []string{
	"kill", "pkill", "killall",
	"sudo", "su",
	"mount", "umount",
	"mkfs",
	"reboot", "shutdown", "poweroff", "halt",
}

// staticDenyPatterns are always enforced regardless of DenyCommands config.
var staticDenyPatterns = []*regexp.Regexp{
	// rm with recursive+force targeting root
	regexp.MustCompile(`\brm\s+(-\w*r\w*f|-\w*f\w*r)\s+/(\s|$)`),
	// chmod/chown on system paths
	regexp.MustCompile(`\b(chmod|chown)\b.*\s/(etc|usr|bin|sbin|lib|boot|sys|proc|dev)\b`),
}

// compileDenyPatterns builds regex patterns that match denied commands
// at command position (start of line or after a shell operator).
func compileDenyPatterns(commands []string) []*regexp.Regexp {
	patterns := make([]*regexp.Regexp, 0, len(commands)+len(staticDenyPatterns))
	for _, cmd := range commands {
		p := regexp.MustCompile(`(?:^|[|;&` + "`" + `(])\s*` + regexp.QuoteMeta(cmd) + `\b`)
		patterns = append(patterns, p)
	}
	patterns = append(patterns, staticDenyPatterns...)
	return patterns
}

func checkDenyList(command string, patterns []*regexp.Regexp) error {
	for _, p := range patterns {
		if loc := p.FindStringIndex(command); loc != nil {
			return fmt.Errorf("command blocked by sandbox safety policy (matched near %q)",
				truncate(command[loc[0]:], 40))
		}
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
