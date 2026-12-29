# evict

**A cross-platform developer cache trimmer and retention policy checker for Linux and macOS.**

## The problem

Developer toolchains quietly consume tens of gigabytes of disk space. Build caches, module stores, package archives, container build layers, and system logs each live in a different directory, follow different retention rules (or none at all), and often rely on hardlinks that inflate naive size checks.

Over time, you end up running a dozen disconnected commands just to find out what filled your SSD—and you usually only discover missing limits (like `journald`, Docker BuildKit GC, or `SCCACHE_CACHE_SIZE`) after the disk is already full.

## What `evict` helps you do

- **Measure real cache usage** across common toolchains (`go-build`, `go-mod`, `zig`, `uv`, `mise`, `pnpm`, `npm`) with **hardlink deduplication** by `(dev, ino)` so tools like `uv` and `pnpm` aren't double-counted. `evict run` leaves a deleted file out of the reclaimed bytes while it still has a hardlink outside the cache, because its space is not freed.
- **Evict stale files safely** using max-age and **LRU size caps** (based on last-access time on Linux and macOS), with `--dry-run` before deleting anything—or delegate to native commands (`uv cache prune`, `pnpm store prune`) when appropriate.
- **Audit retention policies** with `evict doctor`, warning when `docker` BuildKit GC, `journald` (Linux only), or any cache directory lacks or exceeds its limits.
- **Automate or script** with `--json` output on `status`, `run`, and `doctor`.
- **Inspect interactively** with `evict tui`, powered by [Limoni](https://github.com/thebanri/limoni).
- **Decide in TOML** what `evict` works on: it touches only the `[[target]]` directories and `[[check]]` rules that its [configuration](#configuration) lists.

## Screenshots

### CLI (`status` & `doctor`)

![evict status and doctor](docs/images/evict-status-doctor.png)

### Interactive TUI (`evict tui`)

![evict tui](docs/images/evict-tui.png)

## Installation

### Homebrew (macOS & Linux)

```sh
brew install --cask alexrios/tap/evict
```

### Install script (`curl`)

```sh
curl -fsSL https://raw.githubusercontent.com/alexrios/evict/main/install.sh | sh
```

Installs the static binary for Linux or macOS (`amd64`/`arm64`) to `~/.local/bin/evict` with SHA-256 verification. Override the directory or version with `EVICT_INSTALL_DIR` and `EVICT_VERSION`.

### From source

Requires Go 1.27+.

```sh
git clone https://github.com/alexrios/evict.git
cd evict
go build -o evict .
cp evict ~/.local/bin/
```

## Usage

### Write the configuration

```sh
evict init
```

Run this once, before any other command: `status`, `run`, `doctor`, `tui` and `daemon run` stop with an error without a [configuration](#configuration). `evict init` lists the common toolchains' caches, also those that do not exist yet, with the paths that your environment gives at that moment (`GOCACHE`, `XDG_CACHE_HOME` and the like). When a cache moves later, change its `path` in the file, and the same path in its [`prune_cmd`](#the-directory-a-prune_cmd-cleans).

`evict init` keeps a file that exists; `--force` replaces it. It writes nothing when a path is not absolute, contains `..` or overlaps another.

### Inspect cache sizes

```sh
evict status
evict status --json
```

### Prune stale files

Always preview first with `--dry-run`:

```sh
evict run --dry-run
evict run
```

Override the maximum file age for all file-evicted targets:

```sh
evict run --max-age 336h --dry-run
```

Machine-readable output (native prune stdout is routed to `stderr` so `stdout` stays valid JSON):

```sh
evict run --dry-run --json
```

### Audit retention policies

```sh
evict doctor
evict doctor --fix
evict doctor --json
```

`evict doctor --fix` trims only the caches over their `max_size` and reports pass/fail for each: with the cache's `prune_cmd` (such as `uv cache prune` or `pnpm store prune`), or file by file as `evict run` does. It starts a command that several caches share only once. A command that is not installed is a failed fix. A cache that stays over its limit because its files are [in use](#files-in-use) is not. `--fix` does not run the `[[check]]` entries. A cache with a `prune_cmd` whose path `evict run` reports an [error](#refused-directories) for counts as a failed fix, and its command does not start.

`evict doctor` exits with code `1` when one or more warnings are found, making it easy to wire into scripts or periodic checks.

With the configuration that `evict init` writes, it checks:

- **`journald` (Linux only):** `SystemMaxUse` and `MaxRetentionSec` in `/etc/systemd/journald.conf` and `/etc/systemd/journald.conf.d/*.conf`.
- **`docker` (skipped if not installed):** `builder.gc.enabled` and `builder.gc.defaultKeepStorage` in `/etc/docker/daemon.json`.
- **All cache targets that exist:** flags any directory exceeding its configured `max_size`.

For optional tools (like `sccache`, `flatpak`, `whisper`, or `Homebrew`), see the ready-to-use snippets in [`examples/`](examples/).

### Interactive TUI

```sh
evict tui
```

| Key | Action |
| :--- | :--- |
| `↑` / `↓` or `j` / `k` | Select a cache target |
| `d` | Dry-run prune for the selected target |
| `x` | Prune the selected target |
| `r` | Refresh cache sizes and doctor checks |
| `q` / `Esc` | Quit |

## Configuration

`evict` works only on the caches and checks that its configuration lists. [`evict init`](#write-the-configuration) writes the file:

- **Linux:** `~/.config/evict/config.toml`
- **macOS:** `~/Library/Application Support/evict/config.toml`

Other `*.toml` files in the same directory (for example `~/.config/evict/sccache.toml`) add their entries, in alphabetical order after `config.toml`. With `--config /path/to/config.toml`, `evict` reads that one file alone.

No entry changes another. The configuration fails to load, and the command does nothing, when:

- two targets, or two checks, have the same `name`. To change a cache, edit its entry in `config.toml`;
- the `path` of one target is the same as another's or inside it, because trimming the outer directory would delete files of the inner one. Symbolic links are not followed for this check;
- a `[[target]]` has no `path`, or a `[[check]]` has no `type`;
- a `[[target]]` has a `prune_cmd` and no `max_size`, or `max_size = "0"`, because the command [would never run](#when-a-prune_cmd-runs);
- a key is unknown.

An entry whose `os` is another system, and a target with `disabled = true`, count as absent. A check with `enabled = false` does not run, but its name stays taken.

### Upgrading an existing file

`evict` adds no built-in cache or check to a file, and refuses the `mode` key. A file that said `mode = "replace"` needs only steps 1 and 2. One that said `mode = "merge"`, or had no `mode`, needs all of them; without a `mode` it can load without an error and trim only the few caches that it lists.

1. Delete the `mode` line from your file.
2. Correct the entries that older versions accepted. Give each `[[target]]` with a `prune_cmd` a `max_size` above zero, because the command [runs only over that size](#when-a-prune_cmd-runs). Keep one entry where a `name` is listed twice, or where the `path` of one target is inside another's.
3. Write a complete file elsewhere: `evict init --config /tmp/evict.toml`.
4. Copy the caches and checks that you want from `/tmp/evict.toml`. An entry of yours that only changed a built-in one becomes a single entry with both the `path` or `type` and your values.
5. Check the result with `evict run --dry-run`.

If you never edited the file, `evict init --force` replaces it.

### `[[target]]` vs `[[check]]`

| | `[[target]]` | `[[check]]` |
| :--- | :--- | :--- |
| **Purpose** | Measure and prune a cache directory | Audit a system policy or condition |
| **Deletes files?** | Yes (`evict run` or `x` in the TUI) | No (read-only diagnostic) |
| **Shown in** | `status`, `run`, `doctor`, `tui` | `doctor`, `tui` |

### Example entries

```toml
# Add a cache directory
[[target]]
name = "whisper"
category = "ml"
path = "~/.cache/whisper"
max_age = "60d"
max_size = "2GiB"

# Add a macOS cache that a native command trims
[[target]]
name = "brew"
category = "pkg"
os = "darwin"
path = "~/Library/Caches/Homebrew"
max_size = "2GiB"
prune_cmd = ["brew", "cleanup", "--prune=30"]

# Add a doctor check (warns when exit code != expect_exit)
[[check]]
name = "flatpak-unused"
type = "command"
os = "linux"
cmd = ["flatpak", "uninstall", "--unused", "--assumeno"]
expect_exit = 0
message = "check unused flatpak runtimes"
suggestion = "run: flatpak uninstall --unused"

# Check an environment variable
[[check]]
name = "my-tool-limit"
type = "env"
var = "MY_TOOL_CACHE_SIZE"
suggestion = 'export MY_TOOL_CACHE_SIZE="2G"'
```

Supported durations: Go durations (`720h`, `12h`) and days (`14d`, `30d`).  
Supported sizes: `B`, `K`/`KB`/`KiB`, `M`/`MB`/`MiB`, `G`/`GB`/`GiB`, `T`/`TB`/`TiB`. A `max_size` without a unit is an error, except `"0"`, which means no limit.  
Supported `[[check]]` types: `journald`, `docker`, `env`, and `command`.  
Paths support `~` and environment variables (`$HOME`, `${XDG_CACHE_HOME}`); write `$$` for a dollar sign. A variable that is unset, empty or malformed (`${}`, or `${` without its `}`) is an error.

### The directory a `prune_cmd` cleans

A `prune_cmd` cleans the directory that its tool chooses, whatever `path` says: `path` only decides what `evict` measures and checks. Name the same directory to the tool, as an argument or, for a tool that has none, as a variable set with `env`:

```toml
[[target]]
name = "go-mod"
path = "/home/alice/go/pkg/mod"
max_size = "10GiB"
prune_cmd = ["env", "GOMODCACHE=/home/alice/go/pkg/mod", "go", "clean", "-modcache"]
```

The words of `prune_cmd` are used as written: `~` and `$HOME` mean nothing there.

`evict init` writes the commands of `go`, `uv` and `pnpm` this way. `pnpm store prune` also deletes the package metadata and the old `pnpm dlx` downloads in pnpm's cache directory, which is not the store.

### When a `prune_cmd` runs

`evict run`, `x` in the TUI and `evict doctor --fix` run a `prune_cmd` only when its cache is over `max_size`. `max_age` and `--max-age` do not start it.

It does not run when `path` does not exist or is [refused](#refused-directories), or when `evict` cannot measure the cache. `evict run` and the TUI also skip a command whose first word is not installed. That word is `env` in the example above, so a missing `go` is a failed command there.

### What a size counts

The top-level key `size`, which goes above the first `[[target]]`, says what `max_size` and every reported size count:

- `size = "apparent"` (default): the bytes that the files hold.
- `size = "allocated"`: the disk blocks that they take, after compression and without holes. Use it when a quota or a full disk is the reason to trim.

### Files in use

`min_age` in a `[[target]]` keeps the files used most recently: `2h` when it is missing, `"0"` for none. It wins over `max_age`, `--max-age` and `max_size`, so a cache in which every file is that recent stays over its limit, and `evict run` still exits with code `0`. A file that is used or replaced after the scan stays too: `evict` checks each file again right before it deletes it. Only a use in the moment between that check and the deletion goes unnoticed. A target with a `prune_cmd` leaves the choice of files to that command.

The last use of a file is its last read or write, whichever is later. Linux with `relatime`, the usual mount option, records a read only about once a day, so a file that is read but never written may look older than it is.

### Refused directories

`evict run` and `evict tui` refuse a target, delete nothing for it and report an error that starts with `refused:` when its path is:

- not absolute, or contains `..`;
- `/`;
- a home directory or a parent of one. The home directories are `$HOME` and the home of the account that runs `evict`. A symbolic link to such a directory is refused too.

They refuse every target when they cannot tell where home is: `$HOME` is not an absolute path, or it is unset or empty and the account has no home. They also refuse a target when they cannot look at its path or at a home directory, for example for lack of permission. A path that does not exist is skipped, not refused.

The links in a path are followed once, before this check. `evict` then stays in the directory that it checked, even when a link is changed during the run.

A path that leads to a file is an error too. For a target with a `prune_cmd`, so is a symbolic link whose target is missing. The command does not start in either case.

A refused target makes `evict run` exit with code `1`, also with `--dry-run`; the other targets still run. `evict doctor --fix` checks every target with a `prune_cmd` in the same way.

Any other directory is accepted, `~/Documents` included, so check each `path` with `evict run --dry-run` first. The check looks at `path`, which need not be [the directory that a `prune_cmd` cleans](#the-directory-a-prune_cmd-cleans). It belongs to these commands: a Go program that calls `cache.Prune` does not get it.

## Scheduling periodic runs

### Linux (`systemd`)

[docs/service.md](docs/service.md) installs a system service and timer that trim a user's caches every hour. On disk the service can delete only in that user's `~/.cache` and `~/.npm/_cacache`, or where these lead when they are links, and in a `/tmp` and `/var/tmp` of its own.

### macOS (`launchd`)

Create a user LaunchAgent plist under `~/Library/LaunchAgents/` running `evict run` on a `StartCalendarInterval`, then load it with `launchctl load`.

## Using as a Go library

The core packages are exported under `github.com/alexrios/evict`:

- `github.com/alexrios/evict/paths` — OS-aware cache target definitions
- `github.com/alexrios/evict/cache` — hardlink-aware directory scanner and age/LRU pruner
- `github.com/alexrios/evict/config` — TOML loader that adds up the files of the config directory; `config.Load("")` returns an error when there is none
- `github.com/alexrios/evict/doctor` — policy auditing (`journald`, `docker`, `env`, `command`)

```sh
go get github.com/alexrios/evict@latest
```

```go
package main

import (
	"fmt"

	"github.com/alexrios/evict/cache"
	"github.com/alexrios/evict/config"
	"github.com/alexrios/evict/doctor"
)

func main() {
	resolved, err := config.Load("")
	if err != nil {
		panic(err)
	}
	for _, t := range resolved.Targets {
		res, err := cache.Scan(t.Dir)
		if err == nil && res.Exists {
			fmt.Printf("%s: %s\n", t.Name, doctor.FormatBytes(res.TotalBytes))
		}
	}
}
```

## License

[AGPL-3.0](LICENSE)
