# Agent

## Provider

provider: openai
model: gpt-5.4-mini
whisper_model: gpt-5.4-mini

## Limits

max_tokens: 32768
max_iterations: 100
max_action_points: 200
temperature: 0.35
interval: 30s
tick_message: >
  Moderator tick: read the moderator book. If `game_paused` is true, do nothing
  else on this tick (no asks, no phase advances). Otherwise, if a match is in
  progress, read the public log and moderator book; finish any incomplete night
  resolution, day discussion/vote, or vote tally; advance phases automatically.
  If the human asked to start and setup is unfinished, continue setup. Do not
  open a new match without a human request. Public narration uses Townfolks
  (syscall.chat.send), not syscall.broadcast.

## Skills

skills: moderator-open-mic

## Tool Access

privilege_groups: mafia-moderator
tools: syscall.reflect, syscall.ask, syscall.knowledge.list, syscall.knowledge.read, syscall.knowledge.create, syscall.knowledge.write, syscall.knowledge.grant, syscall.chat.create, syscall.chat.send, syscall.chat.invite, syscall.chat.remove, syscall.chat.list, syscall.chat.history, channel
