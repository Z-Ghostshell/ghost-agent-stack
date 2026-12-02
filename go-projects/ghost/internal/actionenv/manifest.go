// Package actionenv defines the action-env bundle format and writes capture artifacts
// for deep agent environment debugging and offline replay.
package actionenv

// ManifestV1 is schema version 1 of manifest.json inside an action-env bundle.
// RunID equals the prompt-debug run prefix (e.g. 20060102-150405.000) for correlation
// with files under {prompt_debug_dir}/llm/...
type ManifestV1 struct {
	Schema   int    `json:"schema"`
	Bundle   string `json:"bundle_kind"` // "action-env"
	Build    string `json:"ghost_version,omitempty"`
	RunID    string `json:"run_id"`
	AgentID  string `json:"agent_id"`
	WorldID  string `json:"world_id,omitempty"`
	OwnerID  string `json:"owner_id,omitempty"`
	TaskID   string `json:"task_id,omitempty"`
	Trigger  string `json:"trigger"`
	Terminal string `json:"terminal"` // e.g. SUC, FAILED

	CapturedAtRFC3339 string `json:"captured_at_rfc3339"`
	PromptDebugDir    string `json:"prompt_debug_dir,omitempty"`
	DreadShot         string `json:"dread_shot_env,omitempty"` // "ghost_pg" for Ghost Postgres; app DB may be separate

	Export    ManifestExportV1 `json:"export"`
	UserInput *UserInputV1     `json:"user_input,omitempty"`
}

// ManifestExportV1 reports what was included in the bundle.
type ManifestExportV1 struct {
	WorkspaceOK    bool     `json:"workspace_ok"`
	WorkspaceBytes int64    `json:"workspace_bytes,omitempty"`
	WorkspaceError string   `json:"workspace_error,omitempty"`
	DatabaseOK     bool     `json:"database_ok"`
	DatabaseError  string   `json:"database_error,omitempty"`
	Tables         []string `json:"tables_exported"`
	DBFormat       string   `json:"db_format"` // "postgres_json_per_table"
}

// UserInputV1 holds the user message that started the run (inbox only).
type UserInputV1 struct {
	Message string `json:"message"`
}

// LinksV1 is links.json: correlation to LLM/cursor debug files.
type LinksV1 struct {
	RunID          string `json:"run_id"`
	AgentID        string `json:"agent_id"`
	DayKey         string `json:"day_key"`
	LLMFilename    string `json:"llm_filename"`
	LLMRelative    string `json:"llm_relative_path"`
	PromptDebugDir string `json:"prompt_debug_dir,omitempty"`
}
