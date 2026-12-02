package skills

import "fmt"

// SkillDeps summarizes a skill's tool and cross-skill dependencies.
type SkillDeps struct {
	Tools          []string
	ToolboxTools   []string
	RequiresSkills []string
}

// Deps returns dependency metadata for a catalog skill.
func (c *Catalog) Deps(name string) (SkillDeps, bool) {
	sk, ok := c.Get(name)
	if !ok {
		return SkillDeps{}, false
	}
	deps := SkillDeps{
		Tools:          append([]string(nil), sk.Tools...),
		RequiresSkills: append([]string(nil), sk.RequiresSkills...),
	}
	if sk.Toolbox != nil {
		deps.ToolboxTools = append([]string(nil), sk.Toolbox.Tools...)
	}
	return deps, true
}

// ResolveTransitiveDeps expands requires_skills transitively with cycle detection.
func (c *Catalog) ResolveTransitiveDeps(skillNames []string) ([]string, error) {
	seen := make(map[string]struct{})
	var order []string
	var visit func(name string, stack map[string]struct{}) error
	visit = func(name string, stack map[string]struct{}) error {
		if _, ok := stack[name]; ok {
			return fmt.Errorf("skills: cycle detected at %q", name)
		}
		if _, ok := seen[name]; ok {
			return nil
		}
		sk, ok := c.Get(name)
		if !ok {
			return fmt.Errorf("skills: %q not found in catalog", name)
		}
		stack[name] = struct{}{}
		for _, req := range sk.RequiresSkills {
			if err := visit(req, stack); err != nil {
				return err
			}
		}
		delete(stack, name)
		seen[name] = struct{}{}
		order = append(order, name)
		return nil
	}

	for _, name := range skillNames {
		if err := visit(name, map[string]struct{}{}); err != nil {
			return nil, err
		}
	}
	return order, nil
}

// AllDepsMap returns a name -> SkillDeps map for every catalog skill.
func (c *Catalog) AllDepsMap() map[string]SkillDeps {
	out := make(map[string]SkillDeps, len(c.skills))
	for name := range c.skills {
		if deps, ok := c.Deps(name); ok {
			out[name] = deps
		}
	}
	return out
}
