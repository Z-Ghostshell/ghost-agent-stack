## In the shell

The goals: why the system moves.

Because contradiction cannot remain unresolved.

An agent has a goal. Reality doesn't match the goal. That gap is a contradiction. The agent thinks, acts, observes — trying to close the gap. But acting changes the world, which opens new gaps, which force new motion.

Not a scheduler. Not a timer. Contradiction.

The system advances because something is always inconsistent. Goals conflict with reality. Information is incomplete. Models are imperfect. Resources are finite. Perfect equilibrium means no motion. Imbalance means execution.

The names come from Type-Moon's cosmology:

- **Akasha** — the possibility space. Every state the system could ever take.
- **Dharma** — the rules that keep the world coherent.
- **Spiral** — contradiction forces resolution forces new contradiction.
- **The Fifth** — the power to rewrite the rules themselves.

---

## The Five Aspects

Not layers stacked on top of each other — aspects of the same system, each doing a different job.

```
Foundation     what exists         Go runtime, sandbox, tools, LLM
Akasha         what's running      agents, state, memory, knowledge, channels
Dharma         what's allowed      constraints, permissions, boundaries
Spiral         what moves          contradiction detection, tick, drive
The Fifth      what rewrites       fork worlds, reshape agents, alter rules
```

| Aspect | What it does | Who touches it |
|--------|-------------|---------------|
| **Foundation** | Raw capabilities. Run a process, call an LLM, read a file, open a socket. Has no opinion about agents or rules. | Infrastructure code |
| **Akasha** | The living world. Running agents, their memories, knowledge, conversations, channels. One finite slice of all possible states. | Agents, control plane |
| **Dharma** | What agents must and must not do. Hard limits enforced in code. Soft rules enforced in prompts. The constitution. | Config files, control plane |
| **Spiral** | Why agents move. The tick that checks whether something needs attention. Conditions that detect contradiction. | Agent loop, condition registry |
| **The Fifth** | Authorship. Edit rules while agents run. Fork a world. Inject a new agent. Hot-reload config. Operates *on* the system, not *in* it. | Human operators, meta-agents, `fsnotify` |

Foundation is inert. Akasha is alive. Dharma keeps it coherent. The Spiral keeps it moving. The Fifth gives you authorship.
