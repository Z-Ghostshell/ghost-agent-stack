---
params:
  name: broken-bot
---

# Soul

name: {{ .Param.name }}

This template has a deliberate syntax error: {{ .Param.missing_closing_brace }

The engine should fail to parse this file.
