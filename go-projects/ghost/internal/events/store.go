package events

import (
	"context"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// QueryOrder controls the sort direction of Query results.
type QueryOrder string

const (
	OrderAsc  QueryOrder = "asc"
	OrderDesc QueryOrder = "desc"
)

// Filter constrains which events are returned by Query or Subscribe.
type Filter struct {
	AgentIDs      []string
	Kinds         []types.EventKind
	MinImportance types.EventImportance
	Since         time.Time
	Until         time.Time
	ParentID      string
	Limit         int
	Cursor        string     // opaque pagination token (event ID)
	Order         QueryOrder // "asc" (default) or "desc"
}

// Store persists and retrieves agent events.
type Store interface {
	Append(ctx context.Context, event *types.Event) error
	Query(ctx context.Context, filter Filter) (events []types.Event, nextCursor string, err error)
	Subscribe(ctx context.Context, filter Filter) (<-chan *types.Event, func())
}

// Emitter is the narrow interface injected into agents so they can emit events
// without depending on storage details.
type Emitter interface {
	Emit(ctx context.Context, event *types.Event)
}
