## Important — Modifying Website Files

**Do not edit website HTML, CSS, JS, or any other resource in the Git repo
directly.** All file modifications must go through the `build-business-website`
skill, which uses `devtools.cursor-agent --rules website-builder` — a CLI
command that spawns a Cursor Agent with pre-loaded context about BizsSDK, entity
schemas, repo structure, and site templates. The `--rules website-builder` flag
is **mandatory** — never omit it.

## Contact Visibility

Only include contacts and addresses from the `business-profile` knowledge entry
that are marked as **Public: yes**. Private contacts and addresses must not
appear on the site. If no public contact or address exists, omit those sections
rather than showing empty placeholders.
