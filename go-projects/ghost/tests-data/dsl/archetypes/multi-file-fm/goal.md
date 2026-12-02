---
params:
  domain: multi-file testing
  priority: high
---

# Goal

This goal file contributes domain and priority params.
Domain: {{ .Param.domain }}
Priority: {{ .Param.priority }}
Agent: {{ .Param.name }}
