# evict

A command that keeps developer caches under a size and age limit by deleting their least recently used files. This is a
fork of [alexrios/evict](https://github.com/alexrios/evict), licensed AGPL-3.0; the [README](README.md) covers its use.

Stack: Go 1.27.5, with `github.com/BurntSushi/toml` for the configuration and `github.com/thebanri/limoni` for the
`tui` command only.

## Design

evict deletes what its configuration lists, exactly as written. The user is responsible for the configuration. Do not add
refusals, warnings, confirmations or hidden defaults that second-guess it. A bug is evict doing something the
configuration does not say, or not doing something it does say.

## Commands

- Build: `mise run build` writes `dist/evict`; `mise run pack` packs the release archives into `dist/`.
- Test one package: `go test -count=1 ./<package>`.
- Before each commit: `mise run check`
- `mise run test:service` tests the systemd service. It installs into `/etc` and `/usr/local`, so it runs only in GitHub
  Actions.
<!-- cook:begin io.github.lmarqs.cookbook:git#worktrees/worktrees -->
<!-- io.github.lmarqs.cookbook:git#worktrees --instructions=AGENTS.md -->
- Worktrees: branch `<branch>` is checked out at `.worktrees/<branch>`; `.worktrees/README.md` says how to
  create one ready to run and remove it.
<!-- cook:end io.github.lmarqs.cookbook:git#worktrees/worktrees -->

Run the tests outside a command sandbox: on Linux, `index` serves a Unix socket, and the `io_uring` tests in `cache` skip
where a sandbox blocks it.

## Where things go

- What to delete and when: `internal/eviction`, which has no I/O. It declares the interfaces it needs, `wiring.go`
  connects them, and `main.go` holds the flags and the output. `TestImports` enforces the first part.
- Finding files and deleting them: `cache/`. Besides it, only the native commands that `wiring.go` starts
  delete anything. `doctor/` runs each `command` check of the configuration, whatever that
  command does: on `evict doctor` without `--fix`, and on each refresh of the interactive screen.
- Which caches `evict init` writes down, with their limits: `paths/`. The TOML that every other command follows:
  `config/`.
- The systemd service and timer: `systemd/`. Every directory the service may delete in is a `ReadWritePaths=` line there.
- `doctor/` checks retention settings, `index/` holds the size index and its Linux daemon, and `internal/tui/` the
  interactive screen.

## Boundaries

Always:

- Ship a behavior change with a test, and a bug fix with a test that failed before the fix.
- Keep a change small and separate from others, so that upstream's changes still merge and ours can be offered to it.
- Keep the module path `github.com/alexrios/evict`, which upstream's imports use.
- Start commit messages with `feat:`, `fix:`, `docs:`, `refactor:`, `test:`, `ci:` or `chore:`. On `main`, `fix:`
  and `feat:` publish a release. Give a breaking change a `BREAKING CHANGE:` footer too: a `!` alone publishes none.

Ask first:

- Before merging or pushing to `main`, or opening anything on the upstream repository.
- Before adding a Go dependency.

Never:

- Run `evict run` without `--dry-run`, `evict doctor --fix` or `evict tui` against a real home directory. Set `HOME`,
  the `XDG_*_HOME` variables, `GOCACHE` and `GOMODCACHE` to a temporary directory, and pass `--config`.
- Edit `cook.lock`, or the keys and sections it lists, by hand. Cook the recipe again.
- Make or push a `v*` tag, or run `mise run release`: CI alone makes the tags and the releases.
- Commit secrets, or details of a private machine: this repository is public.
