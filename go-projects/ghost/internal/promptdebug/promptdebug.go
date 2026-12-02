// Package promptdebug holds shared path segments under paths.prompt_debug (or GHOST_PROMPT_DEBUG_DIR).
package promptdebug

const (
	// LLMSubdir is where LLM request/response JSON dumps are written: <root>/llm/<agent>/<YYYYMMDD>/.
	LLMSubdir = "llm"
	// CursorCLISubdir is where cursor-agent / claude-agent tool run JSON dumps are written:
	// <root>/cursor-cli/<agent>/<YYYYMMDD>/.
	CursorCLISubdir = "cursor-cli"
	// AgentEnvironmentSubdir is where action-env deep-debug bundles are written:
	// <root>/agent-environment/<agent>/<run_id>/ (alongside llm/ and cursor-cli/).
	AgentEnvironmentSubdir = "agent-environment"
)
