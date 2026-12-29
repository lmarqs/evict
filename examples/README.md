# Examples

Copy any snippet into your config directory (`~/.config/evict/` on Linux, `~/Library/Application Support/evict/` on macOS), beside the `config.toml` that `evict init` writes. `evict` adds the entries of every `*.toml` file there to those of `config.toml`; a name that is already taken is an error. To try a file on its own, pass it with `--config`:

```sh
evict doctor --config examples/sccache.toml
```

| File | Description |
| :--- | :--- |
| [sccache.toml](sccache.toml) | Track `~/.cache/sccache` and check `SCCACHE_CACHE_SIZE` |
| [docker.toml](docker.toml) | Check that the Docker daemon is reachable; `evict init` already writes the check of the BuildKit GC policy |
| [linux-extras.toml](linux-extras.toml) | Example Linux targets and checks (`whisper`, `flatpak`) |
| [macos-extras.toml](macos-extras.toml) | Example macOS target (`Homebrew`) |
