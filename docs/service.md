---
description: How to install, try and extend the systemd service that trims a user's caches every hour.
audience: Administrators of a Linux machine. Know systemd units and drop-ins; have not read evict's code.
---

# Trimming caches every hour with systemd

`evict@USER.timer` starts `evict@USER.service` within 5 minutes after each hour, and once after downtime in which it
missed a start; it does not start a second run while one is going. The service runs `evict run` as that user with the
settings in `/etc/evict/config.toml`. On disk it can write only in the user's `~/.cache` and `~/.npm/_cacache`, and in a
private `/tmp` and `/var/tmp`, so a mistake in the settings cannot delete anything else.

This page covers installing the service, trying it and letting it trim another directory. The
[README](../README.md#extending-with-toml) describes the settings themselves.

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

To upgrade, repeat all of them except the one that copies `config.example`, which would replace your settings.

| What | Where | Owner |
|---|---|---|
| Program | `/usr/local/bin/evict` | root |
| Settings | `/etc/evict/config.toml` | root |
| Units | `/etc/systemd/system/evict@.service`, `/etc/systemd/system/evict@.timer` | root |
| Size index | `~/.cache/evict/index.json` | the user |

Keep the settings writable only by root: they can name programs, which the service runs as each user it is enabled for.
The size index holds the last known size of each cache, and evict rebuilds it when it is missing.

Run by hand without `--config`, `evict` still reads the user's own `~/.config/evict/`.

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

The service fails when any cache could not be trimmed; the journal names that cache, and the others are still trimmed.
Two messages in the journal point to the setup:

- `read-only file system`: the settings name a directory that the service cannot write in. The next section allows one.
- `evict not started: … is writable`: systemd did not make the user's home read-only, so evict would have run
  unconfined; nothing was trimmed. In some containers systemd cannot do it: run the service on the host or in a virtual
  machine. Elsewhere, look with `systemctl cat evict@alice` for a drop-in that changes `ProtectHome=` or
  `ProtectSystem=`, or that lists the whole home in `ReadWritePaths=`.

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
