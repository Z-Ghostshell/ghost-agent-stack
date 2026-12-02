package store

import (
	"context"
	"time"
)

// Agent represents a persistent agent record in the store.
// Static config (soul, dharma, goal, tools) lives in archetype markdown files on disk.
// The store holds only dynamic/instance-specific data.
type Agent struct {
	ID              string         `json:"id"`
	Archetype       string         `json:"archetype"`
	Name            string         `json:"name"`
	OwnerID         string         `json:"owner_id,omitempty"`
	WorldID         string         `json:"world_id,omitempty"`
	TeamID          string         `json:"team_id,omitempty"`
	Kind            string         `json:"kind"`
	Status          string         `json:"status"`
	ConfigOverrides map[string]any `json:"config_overrides"`
	Metadata        map[string]any `json:"metadata"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	LastActiveAt    *time.Time     `json:"last_active_at,omitempty"`
}

// MemorySource tags how a memory row was produced. The dialog feature
// introduced dual-feed memory: every successful activation appends a "turn"
// row (the existing path), and the agent can additionally archive a
// completed dialog into a single "dialog_archive" row via
// syscall.dialog.consolidate_mark. See go-projects/ghost/docs/dialog.md.
type MemorySource string

const (
	MemorySourceTurn          MemorySource = "turn"
	MemorySourceDialogArchive MemorySource = "dialog_archive"
)

// Memory represents a single memory entry for an agent.
type Memory struct {
	ID            int64        `json:"id"`
	AgentID       string       `json:"agent_id"`
	Content       string       `json:"content"`
	TurnNumber    int          `json:"turn_number"`
	TokenEstimate int          `json:"token_estimate"`
	Source        MemorySource `json:"source"`
	CreatedAt     time.Time    `json:"created_at"`
}

// SkillEntry represents a skill acquisition record for an agent.
type SkillEntry struct {
	AgentID    string    `json:"agent_id"`
	SkillName  string    `json:"skill_name"`
	Active     bool      `json:"active"`
	Origin     string    `json:"origin,omitempty"`
	AcquiredAt time.Time `json:"acquired_at"`
}

// AgentFilter constrains which agents are returned by List.
type AgentFilter struct {
	WorldID   string
	Archetype string
	Status    string
	OwnerID   string
}

// AgentStore persists agent instance records.
type AgentStore interface {
	Create(ctx context.Context, agent *Agent) error
	Get(ctx context.Context, id string) (*Agent, error)
	Update(ctx context.Context, agent *Agent) error
	Delete(ctx context.Context, id string) error
	List(ctx context.Context, filter AgentFilter) ([]*Agent, error)
	UpdateStatus(ctx context.Context, id string, status string) error
	Touch(ctx context.Context, id string) error
	// CleanData wipes all runtime data (memories, skills) for an agent
	// while keeping the agent record itself.
	CleanData(ctx context.Context, id string) error
}

// MemoryStore persists agent memories as a rolling log.
type MemoryStore interface {
	// Save inserts a memory row tagged with source. Pass MemorySourceTurn for
	// per-activation summaries and MemorySourceDialogArchive for agent-driven
	// dialog archives.
	Save(ctx context.Context, agentID string, content string, turnNumber int, tokenEstimate int, source MemorySource) error
	Retrieve(ctx context.Context, agentID string, tokenBudget int) ([]Memory, error)
	Prune(ctx context.Context, agentID string, keepCount int) (int, error)
	TotalTokens(ctx context.Context, agentID string) (int, error)
	// Consolidate replaces all entries except the keepRecent most recent
	// with a single consolidated entry, atomically within a transaction.
	// The consolidated entry inherits MemorySourceTurn so downstream callers
	// that filter by source see it as part of the rolling history.
	Consolidate(ctx context.Context, agentID string, consolidated string, keepRecent int) error
	// DeleteAll removes every memory row for all agents.
	DeleteAll(ctx context.Context) (int64, error)
}

// SkillStore persists per-agent skill acquisition state.
type SkillStore interface {
	Acquire(ctx context.Context, agentID, skillName string) error
	AcquireWithOrigin(ctx context.Context, agentID, skillName, origin string) error
	EnsureCore(ctx context.Context, agentID, skillName string) error
	Drop(ctx context.Context, agentID, skillName string) error
	DropIfOrigin(ctx context.Context, agentID, skillName string, origins ...string) error
	SetUserSkills(ctx context.Context, agentID string, skillNames []string) (added, removed []string, err error)
	SetActive(ctx context.Context, agentID, skillName string, active bool) error
	Active(ctx context.Context, agentID string) ([]string, error)
	All(ctx context.Context, agentID string) ([]SkillEntry, error)
}

// Knowledge represents a knowledge entry accessible to agents via ACL.
type Knowledge struct {
	ID        string    `json:"id"`
	OwnerID   string    `json:"owner_id,omitempty"`
	TeamID    string    `json:"team_id,omitempty"`
	WorldID   string    `json:"world_id"` // Deprecated: kept for backward compat, no longer used for scoping.
	CreatedBy string    `json:"created_by"`
	Title     string    `json:"title"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// Access is populated by list endpoints; omitted when empty (single-row get uses a separate access field).
	Access []KnowledgeAccess `json:"access,omitempty"`
}

// KnowledgeAccess represents a permission grant for an agent or team on a knowledge entry.
// Exactly one of AgentID or TeamID is set per row.
type KnowledgeAccess struct {
	KnowledgeID string    `json:"knowledge_id"`
	AgentID     string    `json:"agent_id"`
	TeamID      string    `json:"team_id,omitempty"`
	Permission  string    `json:"permission"` // "read" or "write"
	GrantedAt   time.Time `json:"granted_at"`
}

// Task represents a work item assigned to an agent.
type Task struct {
	ID          string         `json:"id"`
	WorldID     string         `json:"world_id"` // Deprecated: kept for backward compat, no longer used for scoping.
	OwnerID     string         `json:"owner_id,omitempty"`
	CreatedBy   string         `json:"created_by,omitempty"`
	Template    string         `json:"template,omitempty"` // task template name; immutable after creation
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Status      string         `json:"status"` // intake, todo, wip, cancelled, finished
	Priority    int            `json:"priority"`
	Metadata    map[string]any `json:"metadata"`
	IntakeData  map[string]any `json:"intake_data,omitempty"` // structured intake key-value pairs collected during intake phase
	Attempts    int            `json:"attempts"`              // incremented each todo→wip transition; auto-cancel when exceeded
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

// IsTerminalTaskStatus reports whether a task status is terminal (cancelled or finished).
// Tasks in a terminal state cannot transition to any other state.
func IsTerminalTaskStatus(status string) bool {
	return status == "cancelled" || status == "finished"
}

// TaskListResult is the return type for paginated task listing.
type TaskListResult struct {
	Tasks []*Task `json:"tasks"`
	Total int     `json:"total"`
}

// TaskStore persists agent tasks.
type TaskStore interface {
	Create(ctx context.Context, task *Task) error
	Get(ctx context.Context, id string) (*Task, error)
	List(ctx context.Context, ownerID string, statuses []string) ([]*Task, error)
	ListPaged(ctx context.Context, ownerID string, statuses []string, limit, offset int) (*TaskListResult, error)
	UpdateStatus(ctx context.Context, id string, status string) error
	Update(ctx context.Context, task *Task) error
	// DeleteAll removes every task row (hard delete).
	DeleteAll(ctx context.Context) (int64, error)
}

// Schedule represents a time-based alarm that fires a synthetic message into an agent's inbox.
type Schedule struct {
	ID        string         `json:"id"`
	AgentID   string         `json:"agent_id"`
	Kind      string         `json:"kind"` // "once" or "cron"
	Label     string         `json:"label"`
	Message   string         `json:"message"`
	FireAt    time.Time      `json:"fire_at"`
	CronExpr  string         `json:"cron_expr,omitempty"`
	Status    string         `json:"status"` // "armed", "fired", "cancelled"
	Metadata  map[string]any `json:"metadata"`
	CreatedAt time.Time      `json:"created_at"`
	FiredAt   *time.Time     `json:"fired_at,omitempty"`
}

// ScheduleStore persists agent schedules (timers, cron jobs).
type ScheduleStore interface {
	Create(ctx context.Context, s *Schedule) error
	Get(ctx context.Context, id string) (*Schedule, error)
	ListByAgent(ctx context.Context, agentID string, statuses []string) ([]*Schedule, error)
	ListDue(ctx context.Context, now time.Time) ([]*Schedule, error)
	MarkFired(ctx context.Context, id string, firedAt time.Time) error
	UpdateFireAt(ctx context.Context, id string, nextFireAt time.Time) error
	Cancel(ctx context.Context, id string) error
}

// ReminderReport is what an agent wrote when a reminder schedule fired.
//
// Canvas envelopes are transient — Agent.broadcast drops them when no client is
// subscribed — so a reminder that fires while the desktop app is closed needs a
// durable home. This is it: the row is the record, the envelope is the live
// fast-path for a client that happens to be connected.
type ReminderReport struct {
	ID         string `json:"id"`
	ScheduleID string `json:"schedule_id,omitempty"`
	AgentID    string `json:"agent_id"`
	Label      string `json:"label"`
	Markdown   string `json:"markdown"`
	// DueAt is when the schedule was supposed to fire, which differs from
	// CreatedAt when the machine was asleep or Ghost was down.
	DueAt     time.Time  `json:"due_at"`
	Late      bool       `json:"late"`
	TZ        string     `json:"tz,omitempty"`
	ReadAt    *time.Time `json:"read_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

// ReminderReportStore persists the reports reminders produce when they fire.
type ReminderReportStore interface {
	Create(ctx context.Context, r *ReminderReport) error
	Get(ctx context.Context, id string) (*ReminderReport, error)
	// ListByAgent returns reports newest-first. unreadOnly narrows to reports
	// the user has not seen yet — the catch-up query the app runs on boot.
	ListByAgent(ctx context.Context, agentID string, unreadOnly bool, limit int) ([]*ReminderReport, error)
	MarkRead(ctx context.Context, id string, readAt time.Time) error
}

// TokenUsageBucket represents a pre-aggregated daily usage bucket for one (agent, provider, model) combination.
type TokenUsageBucket struct {
	AgentID      string    `json:"agent_id"`
	Provider     string    `json:"provider"`
	Model        string    `json:"model"`
	Day          time.Time `json:"day"`
	InputTokens  int64     `json:"input_tokens"`
	OutputTokens int64     `json:"output_tokens"`
	ActionPoints int64     `json:"action_points"`
	Calls        int64     `json:"calls"`
	LLMFailures  int64     `json:"llm_failures"`
}

// TokenUsageStore persists pre-aggregated daily token usage buckets.
type TokenUsageStore interface {
	// Upsert adds token counts to an existing daily bucket or creates a new one.
	Upsert(ctx context.Context, buckets []TokenUsageBucket) error
	// QuerySince returns aggregated usage for all rows where day >= cutoff.
	// When cutoff is zero, returns all rows.
	QuerySince(ctx context.Context, cutoff time.Time) ([]TokenUsageBucket, error)
	// Reset truncates all usage data.
	Reset(ctx context.Context) error
}

// ToolUsageBucket represents a pre-aggregated daily usage bucket for one tool.
type ToolUsageBucket struct {
	ToolName    string    `json:"tool_name"`
	Day         time.Time `json:"day"`
	Calls       int64     `json:"calls"`
	OutputBytes int64     `json:"output_bytes"`
}

// ToolUsageStore persists pre-aggregated daily tool usage buckets.
type ToolUsageStore interface {
	Upsert(ctx context.Context, buckets []ToolUsageBucket) error
	QuerySince(ctx context.Context, cutoff time.Time) ([]ToolUsageBucket, error)
	Reset(ctx context.Context) error
}

// KnowledgeStore persists knowledge entries and per-agent access control.
type KnowledgeStore interface {
	Create(ctx context.Context, k *Knowledge) error
	Get(ctx context.Context, id string) (*Knowledge, error)
	Update(ctx context.Context, k *Knowledge) error
	Delete(ctx context.Context, id string) error
	List(ctx context.Context, worldID string) ([]*Knowledge, error)
	ListByTeam(ctx context.Context, teamID string) ([]*Knowledge, error)
	DeleteByTeam(ctx context.Context, teamID string) (int, error)
	// DeleteAll removes all knowledge rows and dependent access grants.
	DeleteAll(ctx context.Context) (int, error)

	GrantAccess(ctx context.Context, knowledgeID, agentID, teamID, permission string) error
	RevokeAccess(ctx context.Context, knowledgeID, agentID, teamID, permission string) error
	SetAccessList(ctx context.Context, knowledgeID string, entries []KnowledgeAccess) error
	ListAccess(ctx context.Context, knowledgeID string) ([]KnowledgeAccess, error)

	// ForAgent returns all knowledge the agent has any permission on (ownership,
	// non-empty team match, or explicit grants — aligned with HasPermission).
	// (by ownership, team membership, or explicit grants).
	ForAgent(ctx context.Context, agentID string) ([]*Knowledge, error)
	HasPermission(ctx context.Context, knowledgeID, agentID, permission string) (bool, error)

	// TransferOwner changes the owner of a knowledge entry.
	TransferOwner(ctx context.Context, knowledgeID, newOwnerID string) error
	// OrphanByOwner sets owner_id='' for all knowledge owned by the given agent.
	OrphanByOwner(ctx context.Context, agentID string) error
	// RevokeAllAgentAccess removes all knowledge_access rows for the given agent.
	RevokeAllAgentAccess(ctx context.Context, agentID string) error
	// GarbageCollect deletes knowledge with no owner, a non-empty team_id, and no remaining access grants.
	GarbageCollect(ctx context.Context) (int, error)
}

// DevtoolsSecret is an encrypted env-style secret merged into the devtools sidecar environment.
type DevtoolsSecret struct {
	ID        string    `json:"id"`
	Scope     string    `json:"scope"` // global | team | agent
	TeamID    string    `json:"team_id,omitempty"`
	AgentID   string    `json:"agent_id,omitempty"`
	SecretKey string    `json:"secret_key"`
	ValueEnc  []byte    `json:"-"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// AgentRuntimeDebug holds per-agent deep action-environment debug settings (Postgres only).
// When DeepDebugEnabled is true, the agent may write an action-env bundle under the
// prompt debug root (agent-environment/<agent_id>/<run_id>/) after an inbox-driven
// think–act run completes; no write if prompt debug is not configured.
type AgentRuntimeDebug struct {
	AgentID          string    `json:"agent_id"`
	DeepDebugEnabled bool      `json:"deep_debug_enabled"`
	TablesAllowlist  []string  `json:"tables_allowlist"`
	MaxBundleBytes   int       `json:"max_bundle_bytes"`
	RedactSecrets    bool      `json:"redact_secrets"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// AgentRuntimeDebugStore persists per-agent deep debug / replay export settings.
type AgentRuntimeDebugStore interface {
	Get(ctx context.Context, agentID string) (*AgentRuntimeDebug, error)
	Upsert(ctx context.Context, row *AgentRuntimeDebug) error
}

// DevtoolsSecretsStore persists scoped secrets for devtools (PostgreSQL only).
type DevtoolsSecretsStore interface {
	ListAll(ctx context.Context) ([]*DevtoolsSecret, error)
	// ListForAgent returns global rows, team rows for teamID (if non-empty), and agent rows for agentID.
	ListForAgent(ctx context.Context, teamID, agentID string) ([]*DevtoolsSecret, error)
	Upsert(ctx context.Context, scope, teamID, agentID, secretKey string, valueEnc []byte) (id string, err error)
	// Delete removes a row by id and returns scope fields and secret_key for cache refresh / process env unset.
	Delete(ctx context.Context, id string) (scopeOut, teamIDOut, agentIDOut, secretKeyOut string, err error)
}
