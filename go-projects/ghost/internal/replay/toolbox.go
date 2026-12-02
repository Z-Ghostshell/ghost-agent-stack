package replay

import (
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/toolbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

// LoadToolbox loads tools from a toolbox manifest for replay.
func LoadToolbox(source string, filter []string, remoteURL string) (*toolbox.LoadResult, error) {
	m, err := toolbox.LoadManifest(source)
	if err != nil {
		return nil, err
	}

	var executor sandbox.Runner
	if remoteURL != "" {
		executor = toolbox.NewRemoteExecutor(remoteURL, m.Defaults.TimeoutSec, m.Defaults.MaxOutputBytes)
	} else {
		executor, _ = toolbox.ResolveExecutor(m, source, "")
	}

	filterSet := make(map[string]bool, len(filter))
	for _, name := range filter {
		filterSet[name] = true
	}

	var result toolbox.LoadResult
	result.Executor = executor

	for _, entry := range m.Tools {
		if len(filterSet) > 0 && !filterSet[entry.Name] {
			continue
		}
		prefixedName := m.Name + "." + entry.Name
		desc := tools.BuildToolDescription(entry.Description, entry.Usage)
		wt := tools.NewWorkspaceTool(prefixedName, entry.Binary, desc, executor, "", "")
		result.Tools = append(result.Tools, wt)
	}

	return &result, nil
}
