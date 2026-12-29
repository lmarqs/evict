---
description: How to install, try, extend and remove the systemd service that trims a user's caches every hour.
audience: Administrators of a Linux machine. Know systemd units and drop-ins; have not read evict's code.
---

# Trimming caches every hour with systemd

`evict@USER.timer` starts `evict@USER.service` once an hour, at a random moment in about the first six minutes, and once
after downtime in which it missed a start; it does not start a second run while one is going. The service runs
`evict run` as that user with the settings in `/etc/evict/config.toml`.

On disk the service can write only in the user's `~/.cache` and `~/.npm/_cacache`, and in a private `/tmp` and
`/var/tmp`, so a mistake in the settings cannot delete any other file. When `~/.cache` or `~/.npm/_cacache` is a link,
the service can write in the directory it leads to. A link further down is not followed that way: what it leads to stays
read-only.

This page covers installing the service, trying it, letting it trim another directory and removing it. The
[README](../README.md#configuration) describes the settings themselves.

## Install the files as root

Run these commands in a clone of this repository, after building with `go build -o evict .`, or in an unpacked release
archive that holds `systemd/`:

```sh
sudo install -m 0755 evict /usr/local/bin/evict
sudo install -d -m 0755 /etc/evict
sudo install -m 0644 config.example /etc/evict/config.toml
sudo install -m 0644 systemd/evict@.service systemd/evict@.timer /etc/systemd/system/
sudo systemctl daemon-reload
```

To upgrade, repeat all of them except the one that copies `config.example`, which would replace your settings. If
`/etc/evict/config.toml` has a line `mode = "replace"`, every run fails until you follow steps 1 and 2 of
[Upgrading an existing file](../README.md#upgrading-an-existing-file): delete that line, and correct entries such as a
`prune_cmd` without a `max_size`. A file without that line needs all the steps, because it has to list every cache
itself; until then a run can succeed and trim only the caches that it lists.

| What | Where | Owner |
|---|---|---|
| Program | `/usr/local/bin/evict` | root |
| Settings | `/etc/evict/config.toml` | root |
| Units | `/etc/systemd/system/evict@.service`, `/etc/systemd/system/evict@.timer` | root |
| Size index | `~/.cache/evict/index.json` | the user |

Keep the settings writable only by root: they can name programs, which the service runs as each user it is enabled for.

The size index holds the cache sizes that `evict status` and `evict doctor` last measured, for their `--cached` option.
With `size = "allocated"`, as in `config.example`, a run of the service removes the entries of the caches it trims, and
the next `evict status` measures them again. Nothing is lost when the file is deleted.

Run by hand without `--config`, `evict` reads the user's own `~/.config/evict/`, which `evict init` writes.

## Try it before enabling the timer

The examples use the user `alice`. First, logged in as that user, see how much a run would delete from
each cache:

```sh
/usr/local/bin/evict run --dry-run --config /etc/evict/config.toml
```

Then start the service once and read what it did:

```sh
sudo systemctl start evict@alice
sudo journalctl -u evict@alice
```

The journal has a line for each cache that the service handled:

- `[OK]` with the amount reclaimed, which can be `0 B`, for a cache whose files evict deletes itself.
- `[RUN]` with the command, for a cache with a `prune_cmd` that is over its `max_size`.
- `[WARN]` with the reason, for a cache that could not be trimmed. The others are still trimmed, but the service fails.

A cache without a line was skipped, and the service succeeds all the same. evict skips a cache whose directory does not
exist, one with a `prune_cmd` that is not over its `max_size`, and one whose `prune_cmd` starts with a program that it
does not find. After `env`, as in `["env", "GOMODCACHE=…", "go", "clean", "-modcache"]`, a program that is not found is a
failed command instead, with a `[WARN]` line. The service looks for a bare name such as `go` only in `/usr/local/sbin`,
`/usr/local/bin`, `/usr/sbin` and `/usr/bin`. A login shell often looks in more places, so the dry run can list a cache
that the service skips or fails on. Compare the two lists. A program named by its full path, such as
`/home/alice/bin/tidy`, runs from wherever it is.

These messages point to the setup:

- `evict: parse /etc/evict/config.toml: …`: the settings have a mistake, such as a `max_size` without a unit, and no
  cache was trimmed.
- `refused: …`: evict does not delete in that directory, for example because its path contains `..`, or because evict
  cannot look at it or at the user's home. The [README](../README.md#refused-directories) lists the reasons.
- `read-only file system`: the settings name a directory that the service cannot write in. The next section allows one.
- `evict not started: … is not mounted read-only`: the check before each run did not find the user's home mounted
  read-only, so evict could have run unconfined; nothing was trimmed. In some containers systemd cannot mount it so: run
  the service on the host or in a virtual machine. Elsewhere, check that the home exists and that `findmnt` is
  installed, and look with `systemctl cat evict@alice` for a drop-in that changes `ProtectHome=` or `ProtectSystem=`,
  or that lists the whole home in `ReadWritePaths=`.

When the result is right, enable the timer:

```sh
sudo systemctl enable --now evict@alice.timer
```

## Let it trim another directory

Another cache needs two changes: a `[[target]]` in `/etc/evict/config.toml`, and a `ReadWritePaths=` line that lets the
service write there. Add the line in a drop-in with `sudo systemctl edit evict@alice`:

```ini
[Service]
ReadWritePaths=-/home/alice/.ccache
```

The `-` lets the service start while the directory does not exist. `sudo systemctl edit evict@.service` makes the change
for every user instead; write `%i` there for the user name.

Write the target's `path` in full or with `~`. A variable that a login shell sets, such as `$XDG_CACHE_HOME`, is unset
in the service and makes the whole run fail, although the same settings work when you try them by hand.

Choose only caches that survive losing single files, because evict deletes file by file. `config.example` names some
that do not.

## Let it trim a home outside `/home`

The unit names the caches under `/home/USER`. For a user whose home is elsewhere, name them in a drop-in with
`sudo systemctl edit evict@alice`. The empty `ReadWritePaths=` clears the unit's own list, which the drop-in would
otherwise add to:

```ini
[Service]
ReadWritePaths=
ReadWritePaths=-/srv/home/alice/.cache
ReadWritePaths=-/srv/home/alice/.npm/_cacache
```

The settings need no change, because `~` in them is the home of the user the service runs as.

## Keep `ProtectHome=read-only`

The stricter values `yes` and `tmpfs` hide the homes in `/home`, `/root` and `/run/user`, so nothing in them is trimmed.
For a home in `/home` the service then fails with `evict not started`; for `/root` it can succeed all the same. A home
elsewhere is not affected by `ProtectHome=`: `ProtectSystem=strict` makes it read-only.

## Remove the service

Disable the timer of each user it is enabled for, and delete the time of its last run, which systemd keeps:

```sh
ls /etc/systemd/system/timers.target.wants/ | grep '^evict@'
sudo systemctl disable --now evict@alice.timer
sudo systemctl clean --what=state evict@alice.timer
```

Then remove the units with their drop-ins, and the program:

```sh
sudo rm -r /etc/systemd/system/evict@*
sudo systemctl daemon-reload
sudo rm /usr/local/bin/evict
```

Remove the settings with `sudo rm -r /etc/evict` if nobody uses them for runs of their own. Each user can delete the
size index in `~/.cache/evict`.
