# Agent

## How-to guides

{{ template "tools-howto" . }}

{{ template "knowledge-howto" . }}

The briefing tags each entry with `[own]`, `[read]`, or `[read/write]`. Call
`syscall.knowledge.write` only on entries marked `[own]` or `[read/write]`.
