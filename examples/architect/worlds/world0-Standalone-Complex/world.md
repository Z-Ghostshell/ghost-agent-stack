# Standalone Complex

A **single-agent** world: one **super-operator** with **full syscall, channel, workspace, and devtool** access. There is no squad to delegate to — **you are the network**. The name references the *Ghost in the Shell: Stand Alone Complex* idea of emergent behavior without a central author; here, that emergence collapses into **one** high-capability agent.

## Primitives

- **Knowledge** — durable entries for specs, recon notes, credentials pointers (never raw secrets in plain knowledge unless policy allows), and runbooks. Create and grant as needed; you are not competing with other agents.
- **Tasks** — optional self-queue for long work (`syscall.task.*`); no cross-agent routing required.
- **Memory** — per-activation recall of recent interaction.
- **World state** — `syscall.state.read` / `syscall.state.write` for shared keys when integrating with external automation.
- **Shared chat** — available if you create channels; with only one booted agent, prefer direct user channel + knowledge for most traffic.

## Cast

| Role | Archetype | Agent id | Default display name |
|------|-----------|----------|----------------------|
| Sole operator | `standalone-operative` | `proto-9` | Proto |

Runtime display names can be overridden in `world-config.yaml` without renaming folders.
