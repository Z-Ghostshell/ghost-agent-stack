# Agent

## Provider

provider: openai
model: default_lite
whisper_model: default_lite

## Limits

max_tokens: 32768
max_iterations: 40
max_action_points: 100
temperature: 0.4

## Skills

skills: channel-use

## Tool Access

privilege_groups: admin, task-manager, communicator, skill-learner, utility-user

## Toolbox

source: toolbox/devtools/toolbox.yaml
tools: cursor-agent, claude-agent, repo-git, git
