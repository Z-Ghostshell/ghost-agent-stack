package tools

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// Tool is the interface all tools must implement.
type Tool interface {
	Name() string
	Description() string
	Spec() types.ToolSpec
	Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error)
}

// ActionCoster is optionally implemented by tools whose action-point cost
// differs from the default of 1. The agent loop deducts ActionCost() from
// the per-activation AP budget after each tool execution.
type ActionCoster interface {
	ActionCost() int
}

// CostBreakdowner is optionally implemented by tools whose action-point cost
// varies by parameter (browser_live action, cli command tier). Used to render
// the per-activation <budget> block so the model can plan against real rates.
type CostBreakdowner interface {
	ActionCosts() map[string]int
}

// CostConfigurer provides action-cost overrides from the world config.
// ToolActionCost returns a per-tool override; configured is false when the
// tool has no explicit entry. DefaultActionCost returns the catch-all default.
type CostConfigurer interface {
	ToolActionCost(name string) (cost int, configured bool)
	DefaultActionCost() (cost int, configured bool)
}

// SyscallConfigurer provides action cost for syscall tools by name.
// Deprecated: use CostConfigurer via SetCostConfig instead.
type SyscallConfigurer interface {
	SyscallActionCost(name string) int
}

// Registry manages available tools for an agent.
// It is safe for concurrent use after construction; dynamic
// registration (e.g. from skill acquisition) is synchronized.
type Registry struct {
	mu            sync.RWMutex
	tools         map[string]Tool
	knownBuiltin  map[string]struct{} // optional: names Ghost can register; used to distinguish privilege vs typo
	costConfig    CostConfigurer
	syscallConfig SyscallConfigurer // legacy; used when costConfig is nil
}

func NewRegistry() *Registry {
	return &Registry{tools: make(map[string]Tool)}
}

// SetCostConfig sets the unified cost config for action-cost lookup.
// When set, it takes priority over the legacy SyscallConfigurer for all tools.
func (r *Registry) SetCostConfig(cfg CostConfigurer) {
	r.mu.Lock()
	r.costConfig = cfg
	r.mu.Unlock()
}

// SetSyscallConfig sets the legacy syscall config for action-cost lookup.
// Deprecated: use SetCostConfig instead.
func (r *Registry) SetSyscallConfig(cfg SyscallConfigurer) {
	r.mu.Lock()
	r.syscallConfig = cfg
	r.mu.Unlock()
}

func (r *Registry) Register(t Tool) {
	r.mu.Lock()
	r.tools[t.Name()] = t
	r.mu.Unlock()
}

// Unregister removes a tool by name. No-op if the tool doesn't exist.
func (r *Registry) Unregister(name string) {
	r.mu.Lock()
	delete(r.tools, name)
	r.mu.Unlock()
}

// SetKnownBuiltinTools marks tool names that Ghost may register as built-ins.
// When Get does not find a tool but the name is in this set, the error states
// that the agent is not allowed to use it (privilege / tools list) rather than
// implying the name is invalid.
func (r *Registry) SetKnownBuiltinTools(names map[string]struct{}) {
	r.mu.Lock()
	r.knownBuiltin = names
	r.mu.Unlock()
}

func (r *Registry) Get(name string) (Tool, error) {
	r.mu.RLock()
	t, ok := r.tools[name]
	_, knownBuiltin := r.knownBuiltin[name]
	r.mu.RUnlock()
	if !ok {
		if knownBuiltin {
			return nil, fmt.Errorf("tools: %q is not available to this agent (not included in allowed tools / privilege groups)", name)
		}
		return nil, fmt.Errorf("tools: unknown tool %q", name)
	}
	return t, nil
}

func (r *Registry) Specs() []types.ToolSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	specs := make([]types.ToolSpec, 0, len(r.tools))
	for _, t := range r.tools {
		specs = append(specs, t.Spec())
	}
	return specs
}

// ActionCost returns the action-point cost of the named tool.
//
// Resolution order (first match wins):
//  1. CostConfigurer per-tool override (tool_costs.tools.<name>)
//  2. Tool's own ActionCost() method (hardcoded or manifest-sourced)
//  3. CostConfigurer default (tool_costs.default)
//  4. Legacy SyscallConfigurer (for syscall.* tools only, backward compat)
//  5. Hardcoded fallback: 0 for syscall.* tools, 1 for everything else
func (r *Registry) ActionCost(name string) int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, hasT := r.tools[name]
	return r.actionCostLocked(name, t, hasT)
}

func (r *Registry) actionCostLocked(name string, t Tool, hasT bool) int {
	cc := r.costConfig
	sc := r.syscallConfig

	// 1. Per-tool override from world config
	if cc != nil {
		if cost, ok := cc.ToolActionCost(name); ok {
			return cost
		}
	}

	// 2. Tool's own ActionCost() method
	if hasT {
		if ac, ok := t.(ActionCoster); ok {
			return ac.ActionCost()
		}
	}

	// 3. Catch-all default from world config
	if cc != nil {
		if cost, ok := cc.DefaultActionCost(); ok {
			return cost
		}
	}

	// 4. Legacy syscall config (backward compat when tool_costs absent)
	if strings.HasPrefix(name, "syscall.") {
		if sc != nil {
			return sc.SyscallActionCost(name)
		}
		return 0
	}

	return 1
}

// ActionCostLines returns one briefing line per granted tool, sorted by name.
// syscall.* tools collapse into a single "syscall.* N" (or N-M) line.
// Tools that implement CostBreakdowner expand into "name: k1/k2 N, k3 M".
func (r *Registry) ActionCostLines() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		names = append(names, name)
	}
	sort.Strings(names)

	syscallMin, syscallMax := -1, -1
	var lines []string
	for _, name := range names {
		t, hasT := r.tools[name]
		if strings.HasPrefix(name, "syscall.") {
			c := r.actionCostLocked(name, t, hasT)
			if syscallMin < 0 || c < syscallMin {
				syscallMin = c
			}
			if c > syscallMax {
				syscallMax = c
			}
			continue
		}
		if hasT {
			if bd, ok := t.(CostBreakdowner); ok {
				if costs := bd.ActionCosts(); len(costs) > 0 {
					lines = append(lines, formatCostBreakdown(name, costs))
					continue
				}
			}
		}
		lines = append(lines, fmt.Sprintf("%s %d", name, r.actionCostLocked(name, t, hasT)))
	}
	if syscallMin >= 0 {
		sysLine := fmt.Sprintf("syscall.* %d", syscallMin)
		if syscallMin != syscallMax {
			sysLine = fmt.Sprintf("syscall.* %d-%d", syscallMin, syscallMax)
		}
		lines = append(lines, sysLine)
		sort.Strings(lines)
	}
	return lines
}

func formatCostBreakdown(name string, costs map[string]int) string {
	type group struct {
		cost int
		keys []string
	}
	byCost := map[int]*group{}
	for key, cost := range costs {
		g, ok := byCost[cost]
		if !ok {
			g = &group{cost: cost}
			byCost[cost] = g
		}
		g.keys = append(g.keys, key)
	}
	groups := make([]*group, 0, len(byCost))
	for _, g := range byCost {
		sort.Strings(g.keys)
		groups = append(groups, g)
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].cost > groups[j].cost })
	parts := make([]string, 0, len(groups))
	for _, g := range groups {
		parts = append(parts, fmt.Sprintf("%s %d", strings.Join(g.keys, "/"), g.cost))
	}
	return name + ": " + strings.Join(parts, ", ")
}

// UnavailableTool is a stub registered when a required backend (e.g. devtools
// sidecar) is unreachable. It preserves the tool spec so the LLM still sees
// the tool, but every Execute call returns a clear error.
type UnavailableTool struct {
	name    string
	desc    string
	spec    types.ToolSpec
	message string
}

func NewUnavailableTool(name, description, message string, spec types.ToolSpec) *UnavailableTool {
	spec.Name = name
	spec.Description = description
	return &UnavailableTool{name: name, desc: description, spec: spec, message: message}
}

func (t *UnavailableTool) Name() string         { return t.name }
func (t *UnavailableTool) Description() string  { return t.desc }
func (t *UnavailableTool) Spec() types.ToolSpec { return t.spec }
func (t *UnavailableTool) Execute(_ context.Context, _ map[string]any) (*types.ToolResult, error) {
	return &types.ToolResult{Output: t.message, ExitCode: 1}, nil
}

func (r *Registry) Execute(ctx context.Context, call types.ToolCall) *types.ToolResult {
	t, err := r.Get(call.Name)
	if err != nil {
		return &types.ToolResult{
			CallID:   call.ID,
			Error:    err.Error(),
			ExitCode: 1,
		}
	}

	result, err := t.Execute(ctx, call.Params)
	if err != nil {
		return &types.ToolResult{
			CallID:   call.ID,
			Error:    err.Error(),
			ExitCode: 1,
		}
	}
	result.CallID = call.ID
	return result
}
