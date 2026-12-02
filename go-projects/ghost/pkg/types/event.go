package types

import (
	"time"

	"github.com/google/uuid"
)

type EventKind string

const (
	EventKindMessage        EventKind = "message"
	EventKindToolCall       EventKind = "tool_call"
	EventKindToolResult     EventKind = "tool_result"
	EventKindSkillAcquire   EventKind = "skill_acquire"
	EventKindSkillDrop      EventKind = "skill_drop"
	EventKindArtifact       EventKind = "artifact"
	EventKindTaskStart      EventKind = "task_start"
	EventKindTaskComplete   EventKind = "task_complete"
	EventKindTaskCreate     EventKind = "task_create"
	EventKindStatusChange   EventKind = "status_change"
	EventKindHeartbeat      EventKind = "heartbeat"
	EventKindError          EventKind = "error"
	EventKindChannelMessage EventKind = "channel_message"
	EventKindScheduleCreate EventKind = "schedule_create"
	EventKindScheduleFire   EventKind = "schedule_fire"
	EventKindScheduleCancel EventKind = "schedule_cancel"
	EventKindVaultProposal  EventKind = "vault_proposal"
	EventKindRunCancelled   EventKind = "run_cancelled"
)

type EventImportance int

const (
	ImportanceLow    EventImportance = 0
	ImportanceNormal EventImportance = 1
	ImportanceHigh   EventImportance = 2
)

type Event struct {
	ID         string            `json:"id"`
	AgentID    string            `json:"agent_id"`
	Archetype  string            `json:"archetype,omitempty"`
	Kind       EventKind         `json:"kind"`
	Importance EventImportance   `json:"importance"`
	Timestamp  time.Time         `json:"timestamp"`
	Data       map[string]any    `json:"data"`
	ParentID   string            `json:"parent_id,omitempty"`
	Metadata   map[string]string `json:"metadata,omitempty"`
}

// NewEventID returns a time-sorted UUID v7 suitable for event ordering.
func NewEventID() string {
	return uuid.Must(uuid.NewV7()).String()
}
