# Agent

## Provider

provider: openai
model: gpt-5.4-mini
whisper_model: gpt-5.4-mini

## Limits

max_tokens: 32768
max_iterations: 80
max_action_points: 240
temperature: 0.25
interval: 60s
tick_message: >
  Standalone tick: drain TODO tasks, advance WIP with evidence, sync durable
  knowledge, and report blockers to the user channel.

## Tool Access

privilege_groups: standalone-root

## Toolbox

source: toolbox/devtools/toolbox.yaml
tools: repo-git, github-repo, cursor-agent, claude-agent, tool.cli
