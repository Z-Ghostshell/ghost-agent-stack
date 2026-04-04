# Contributing to Ghost in the Shell (GitS)

Thank you for your interest in improving this project. This document describes how we work and what we expect from contributions.

## Ground rules

- **Code is the source of truth.** If documentation or tests disagree with behavior, fix the docs/tests to match the code (or fix a genuine bug in code). See the project’s development notes in `.cursor/rules/development.mdc` when present.
- **Keep changes focused.** Prefer a small, reviewable pull request that solves one problem over a large refactor that mixes concerns.
- **Match existing style.** Follow patterns, naming, and structure already used in the same package or directory.

## How to contribute

1. **Issues and design** — For non-trivial changes, opening an issue (or discussing in an existing thread) helps align on direction before you invest heavy implementation time.
2. **Pull requests** — Fork or branch, implement, and open a PR with a clear description of what changed and why.
3. **Documentation** — When you change user-visible behavior or public APIs, update [`docs/design.md`](docs/design.md) or the relevant doc under `docs/` as appropriate.

## Development setup

- Install Go (version in `go.mod`).
- Clone the repository and work from the repo root.
- Run `make test` before pushing.
- Optional: [pre-commit](https://pre-commit.com/) with [`.pre-commit-config.yaml`](.pre-commit-config.yaml) runs `gofmt`, `goimports`, `golangci-lint`, and `make test` on Go changes.

## Code style (Go)

- Format with `go fmt` / `goimports` (see `make fmt` in the [`Makefile`](Makefile)).
- Run `golangci-lint` (`make lint`) and fix reported issues.
- Prefer clear names and small functions; avoid unnecessary abstraction.

## Testing

- Default: `make test` (same spirit as CI: race detector, `-count=1`).
- Coverage: `make test-cover`.
- Specialized targets (`test-e2e`, `test-tool`, `skill-test`, `loop-test`) exist in the `Makefile` for integration and toolbox scenarios; use them when your change touches those areas.

## Licensing

By contributing, you agree that your contributions will be licensed under the same terms as the project: the [MIT License](LICENSE).
