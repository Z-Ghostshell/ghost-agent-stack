package control

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
)

// mergeAgentMetadata merges incoming keys into store.Agent.Metadata for agentID.
// Returns true when at least one value changed.
func (p *Plane) mergeAgentMetadata(ctx context.Context, agentID string, incoming map[string]any) (bool, error) {
	if p.cfg.PGStore == nil || len(incoming) == 0 {
		return false, nil
	}
	existing, err := p.cfg.PGStore.Agents.Get(ctx, agentID)
	if err != nil {
		return false, err
	}
	if existing == nil {
		return false, nil
	}

	merged := existing.Metadata
	if merged == nil {
		merged = map[string]any{}
	}

	changed := false
	for k, v := range incoming {
		if !reflect.DeepEqual(merged[k], v) {
			changed = true
		}
		merged[k] = v
	}
	if !changed {
		return false, nil
	}
	for key := range incoming {
		if strings.HasPrefix(key, "vault_") {
			p.RevokePasswordAccess(agentID)
			break
		}
	}

	existing.Metadata = merged
	if err := p.cfg.PGStore.Agents.Update(ctx, existing); err != nil {
		return false, fmt.Errorf("control: merge agent metadata: %w", err)
	}
	return true, nil
}

// applyCreateAgentMetadata merges cfg.Metadata when the agent row already
// exists or when CreateAgent is called while the agent is already in memory.
func (p *Plane) applyCreateAgentMetadata(ctx context.Context, agentID string, incoming map[string]any, rebuild func()) {
	if len(incoming) == 0 {
		return
	}
	changed, err := p.mergeAgentMetadata(ctx, agentID, incoming)
	if err != nil {
		slog.Warn("failed to merge agent metadata", "agent_id", agentID, "error", err)
		return
	}
	if changed && rebuild != nil {
		rebuild()
	}
}

// PatchAgentMetadata merges incoming metadata for a possibly-running agent:
// persists to the store, syncs the in-memory config, and rebuilds the tool
// registry so store-bound tools (e.g. HTTP connections / syscall.mail.*) light
// up without a restart. Returns the merged metadata.
func (p *Plane) PatchAgentMetadata(ctx context.Context, agentID string, incoming map[string]any) (map[string]any, error) {
	if p.cfg.PGStore == nil || p.cfg.PGStore.Agents == nil {
		return nil, fmt.Errorf("control: metadata storage requires a Postgres store")
	}
	if len(incoming) == 0 {
		return nil, fmt.Errorf("control: metadata must not be empty")
	}
	// A "connections" array must never be blanked via this path — that would
	// silently unbind all connection tools. Provisioning always sends a
	// non-empty array.
	if conns, ok := incoming["connections"]; ok {
		if arr, isArr := conns.([]any); isArr && len(arr) == 0 {
			return nil, fmt.Errorf("control: refusing to set an empty connections array")
		}
	}
	// Require a persisted row so the merge is durable (not just in-memory).
	rec, err := p.cfg.PGStore.Agents.Get(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, fmt.Errorf("control: agent %q has no persisted record; cannot patch metadata", agentID)
	}
	if _, err := p.mergeAgentMetadata(ctx, agentID, incoming); err != nil {
		return nil, err
	}
	p.syncInMemoryAgentMetadata(agentID, incoming)
	p.mu.RLock()
	ma := p.agents[agentID]
	p.mu.RUnlock()
	if ma != nil && ma.rebuildTools != nil {
		ma.rebuildTools()
	}
	return p.AgentMetadata(ctx, agentID), nil
}

// DeleteAgentConnection removes a single connection descriptor by name and
// rebuilds the agent's tool registry, so the tools bound to it unbind without a
// restart.
//
// PatchAgentMetadata refuses an empty "connections" array, because blanking it
// there is almost always an accident that silently unbinds every connection
// tool. But an agent whose only connection is mail must still be able to
// disconnect it, and that legitimately leaves the array empty. Naming one
// connection makes the intent explicit and cannot blank the array by mistake,
// so the guard on the merge path stays intact.
//
// Deleting a name that is not bound is not an error: the caller wanted it gone,
// and it is.
func (p *Plane) DeleteAgentConnection(ctx context.Context, agentID, name string) ([]ConnectionView, error) {
	if p.cfg.PGStore == nil || p.cfg.PGStore.Agents == nil {
		return nil, fmt.Errorf("control: connection storage requires a Postgres store")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("control: connection name is required")
	}
	rec, err := p.cfg.PGStore.Agents.Get(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, fmt.Errorf("control: agent %q has no persisted record", agentID)
	}

	raw, _ := rec.Metadata["connections"].([]any)
	remaining, removed := withoutConnectionNamed(raw, name)
	if !removed {
		return p.AgentConnections(agentID), nil
	}

	if rec.Metadata == nil {
		rec.Metadata = map[string]any{}
	}
	rec.Metadata["connections"] = remaining
	if err := p.cfg.PGStore.Agents.Update(ctx, rec); err != nil {
		return nil, fmt.Errorf("control: delete agent connection: %w", err)
	}
	p.syncInMemoryAgentMetadata(agentID, map[string]any{"connections": remaining})
	p.mu.RLock()
	ma := p.agents[agentID]
	p.mu.RUnlock()
	if ma != nil && ma.rebuildTools != nil {
		ma.rebuildTools()
	}
	return p.AgentConnections(agentID), nil
}

// withoutConnectionNamed drops the descriptor called name from a raw stored
// connections array, reporting whether anything was removed.
//
// It works on the RAW descriptors out of metadata, never on ConnectionView:
// the view redacts header values (auth_header_names, not auth_headers), so
// rebuilding the array from it would leave every surviving connection with no
// auth headers at all. Those connections would still bind — resolveConnection
// Headers passes vacuously on an empty map — and then 401 on every call, which
// is a far worse failure than being dropped.
//
// Entries that are not objects, or that carry no name, are preserved as-is
// rather than silently discarded.
func withoutConnectionNamed(raw []any, name string) ([]any, bool) {
	name = strings.TrimSpace(name)
	remaining := make([]any, 0, len(raw))
	removed := false
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			remaining = append(remaining, item)
			continue
		}
		if n, _ := m["name"].(string); strings.EqualFold(strings.TrimSpace(n), name) {
			removed = true
			continue
		}
		remaining = append(remaining, item)
	}
	return remaining, removed
}

// AgentMetadata returns persisted metadata for agentID. In-memory Config.Metadata
// wins when set; otherwise the PG store row is used (e.g. after POST /api/agents
// while the agent is already running).
func (p *Plane) AgentMetadata(ctx context.Context, agentID string) map[string]any {
	if a, ok := p.GetAgent(agentID); ok && len(a.Config.Metadata) > 0 {
		return a.Config.Metadata
	}
	if p.cfg.PGStore == nil {
		return nil
	}
	rec, err := p.cfg.PGStore.Agents.Get(ctx, agentID)
	if err != nil || rec == nil || len(rec.Metadata) == 0 {
		return nil
	}
	return rec.Metadata
}

// syncInMemoryAgentMetadata copies incoming metadata onto a running agent config.
func (p *Plane) syncInMemoryAgentMetadata(agentID string, incoming map[string]any) {
	for key := range incoming {
		if strings.HasPrefix(key, "vault_") {
			p.RevokePasswordAccess(agentID)
			break
		}
	}
	if len(incoming) == 0 {
		return
	}
	a, ok := p.GetAgent(agentID)
	if !ok || a == nil {
		return
	}
	if a.Config.Metadata == nil {
		a.Config.Metadata = map[string]any{}
	}
	for k, v := range incoming {
		a.Config.Metadata[k] = v
	}
}
