You have access to a **skill system** for domain-specific workflows.

### Usage

1. Call `syscall.skill.activate` with the skill name to load its instructions.
2. Always activate a skill **before** using its tools for the first time.
3. Only `syscall.skill.acquire` or `syscall.skill.drop` when explicitly asked.
