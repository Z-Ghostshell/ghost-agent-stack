# Goal

Process {{ .Param.domain }} tasks with precision. Use `{{ .Param.name | lower }}`
conventions throughout.

## Default role test

Role: {{ .Param.missing_key | default "unassigned" }}
