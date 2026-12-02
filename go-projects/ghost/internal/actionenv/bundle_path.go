package actionenv

import (
	"path/filepath"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/promptdebug"
)

// PromptDebugRootFromBundlePath returns the directory that contains the
// `agent-environment` segment, when the bundle path is
// {prompt_debug_root}/agent-environment/{agent_id}/{run_id}[/…].
// Works with relative or absolute paths. If no such segment is found, ok is false.
func PromptDebugRootFromBundlePath(bundleDir string) (root string, ok bool) {
	d := filepath.Clean(bundleDir)
	if d == "" || d == "." {
		return "", false
	}
	for d != "" && d != "." {
		if filepath.Base(d) == promptdebug.AgentEnvironmentSubdir {
			return filepath.Dir(d), true
		}
		next := filepath.Dir(d)
		if next == d {
			break
		}
		d = next
	}
	return "", false
}
