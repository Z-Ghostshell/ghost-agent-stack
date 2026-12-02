---
params:
  name: should-be-ignored
  extra: bonus-value
---

# Agent

The name param from soul.md should win (first-occurrence), not this one.
Name used: {{ .Param.name }}
Extra param: {{ .Param.extra }}
