<p align="center">
  <img src="https://res.bizs.app/web/ghost/icon/ghost-main.webp" width="128" height="128" alt="Ghost in the Shell" />
</p>

<h1 align="center">Ghost in the Shell</h1>[![test](https://github.com/Z-Ghostshell/ghost/actions/workflows/test.yml/badge.svg)](https://github.com/Z-Ghostshell/ghost/actions/workflows/test.yml)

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

## Contributing

Contributions are welcome. Read [`CONTRIBUTING.md`](CONTRIBUTING.md) before opening a pull request. Questions and coordination: [Contribute](https://ghost.bizs.app/contribute.html) on the site and the contact there.
