<table align="center">
  <tr>
    <td align="right" valign="middle" style="padding-right:1.5em">
      <span style="display:inline-block;border:1px solid;border-radius:999px;padding:0.15em 0.95em 0.3em;line-height:1">
        <span style="font-size:4em;font-weight:700;letter-spacing:-0.02em">Ghost</span>
      </span>
      <br /><br />
      <span style="font-size:0.95em;opacity:0.85">in the shell</span>
      <hr align="right" width="72" style="margin:0.75em 0 0 auto;opacity:0.45" />
    </td>
    <td align="left" valign="middle" style="padding-left:1.5em">
      <img src="https://res.bizs.app/web/ghost/icon/ghost-main.webp" width="128" height="128" alt="Ghost in the Shell" />
    </td>
  </tr>
</table>

<p align="center">
  <strong>Many AI agents on one host</strong> — each with personality, purpose, rules, and tools. Agents think, act, observe, and remember. They coordinate through schedules, channels (including Slack), inter-agent messaging, and optional <strong>Ghost Whisper</strong> evaluation on the heartbeat path.
</p>

<p align="center">
  <a href="https://ghost.bizs.app/">ghost.bizs.app</a> — overview, worlds, roadmap, contribute
</p>

---

## Documentation

- **[`docs/design.md`](docs/design.md)** — architecture and a map to the HTTP/WebSocket API, storage, scheduler, skills, channels, and more.
- **[ghost.bizs.app](https://ghost.bizs.app/)** — the same ideas in a lighter form, with screenshots and navigation for newcomers.

## Prerequisites

- **[Docker](https://docs.docker.com/get-docker/)** — for development, you only need Docker; it is enough to run the local stack below.

Optionally, you can run things directly on the host — both the Go engine and the dashboard.

Working on the Go server or the dashboard from source needs **Go** and **Node.js** (versions in [`go.mod`](go.mod) and [`.tool-versions`](.tool-versions)). See the checklist in [`CONTRIBUTING.md`](CONTRIBUTING.md).

Many deployments use **PostgreSQL** for durable memory, schedules, and knowledge; the Docker stack includes Postgres. File-backed options exist for simpler setups — see [`docs/storage.md`](docs/storage.md).

## Get started

**Docker (simplest):** from the repository root:

```sh
make up
```

This uses [`docker/docker-compose.yml`](docker/docker-compose.yml) and starts Postgres, Ghost, the dashboard, and local devtools.

When the stack is up, open the dashboard at **http://localhost:5173**. Ghost begins **idle** (no world loaded yet). Load a world from the dashboard, or call `POST /api/admin/worlds/load` — see [`docs/world-loader.md`](docs/world-loader.md). If you prefer a world file at process start, set `GHOST_CONFIG` in [`docker/env.ghost`](docker/env.ghost); that step is optional.

**Secrets and config (optional to do by hand):** you do not need to edit files first. With Docker and the usual flow (idle Ghost, load a world from the dashboard), the **setup** path in the UI walks you through provider keys, Slack, and the rest. Anything you save under **Dashboard → Config** wins over matching variables in the Ghost process when both exist.

If you like boot-time defaults in the container instead, copy or adjust [`docker/env.ghost`](docker/env.ghost) (admin key, URLs, optional API keys, etc.).

**Example worlds:** configs such as [`config/world0-standalone-complex.yaml`](config/world0-standalone-complex.yaml) assume OpenAI with **`gpt-5.4-mini`**. Set **`OPENAI_API_KEY`** via the environment or the dashboard before running them.

For more Compose variants and Make targets, see [`Makefile`](Makefile) and [`docker/`](docker/).

## License

[MIT License](LICENSE).

## Security

To report a security vulnerability, follow [`SECURITY.md`](SECURITY.md). Please do not file sensitive issues in public GitHub issues.

## Contributing

Contributions are welcome. Read [`CONTRIBUTING.md`](CONTRIBUTING.md) and [`CODE_OF_CONDUCT.md`](CODE_OF_CONDUCT.md) before opening a pull request. Questions and coordination: [Contribute](https://ghost.bizs.app/contribute.html) on the site and the contact there.
