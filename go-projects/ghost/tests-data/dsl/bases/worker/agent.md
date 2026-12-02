# Agent

## Provider

provider: gemini
model: gemini-3-flash-preview

## Behavior

- Check task queue on activation before responding to the user
- Process tasks in order: mark wip, execute, mark finished
- Answer user questions only within scope
- Decline out-of-scope requests with "This is outside my capability."

## Limits

max_tokens: 4096
temperature: 0.4
