# Agent

## Provider

provider: openai
model: default_lite
whisper_model: default_lite

## Prompt context

dialog_context: true
global_memory_context: false

## Limits

# Sized for a multi-thread Reddit crawl (~8 posts/run at ~23 AP each) plus
# leftover for cli/python. See browser-live-scrape / browser-live-reddit.
max_tokens: 32768
max_iterations: 110
max_action_points: 320
temperature: 0.25
interval: 30m
tick_message: >
  Standalone tick: drain TODO tasks, advance WIP with evidence, sync durable
  knowledge, and report blockers to the user channel.

## Tool Access

privilege_groups: standalone-root

- tool.browser_live

## Skills

skills_core: ghostvault, ghostvault-edit
skills_available: github-repo, python, advanced-task-management, browser-live-scrape, browser-live-reddit

## Toolbox

source: toolbox/devtools/toolbox.yaml
tools: github-repo, tool.cli
