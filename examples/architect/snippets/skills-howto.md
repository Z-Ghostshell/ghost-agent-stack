You have access to a **skill system** for domain-specific workflows.

### Usage

1. **`syscall.skill.acquire`** — persist a skill and register its toolbox tools when you need that capability long-term (or when the archetype expects it). **`syscall.skill.activate`** — load the skill’s full instructions into **this** conversation (one large tool result).
2. **At most one `activate` per skill per think–act run** — activate before you first use that skill’s tools in this run, then do all dependent work (batch parallel reads/writes where safe). **Do not** call `activate` again for the same skill in the same run unless you lost context or the instructions explicitly require a second load.
3. Only `syscall.skill.acquire` or `syscall.skill.drop` when explicitly asked (or when your archetype requires picking up or releasing a skill outside defaults).
