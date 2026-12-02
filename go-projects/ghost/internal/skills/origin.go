package skills

// Origin records who pinned a skill on an agent.
type Origin string

const (
	OriginCore  Origin = "core"
	OriginUser  Origin = "user"
	OriginAgent Origin = "agent"
)

func (o Origin) Valid() bool {
	switch o {
	case OriginCore, OriginUser, OriginAgent:
		return true
	default:
		return false
	}
}

func (o Origin) String() string {
	return string(o)
}
