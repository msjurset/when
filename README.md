# when

A zero-dependency Go CLI companion to [`swhatis`](https://github.com/msjurset/swhatis), [`swhere`](https://github.com/msjurset/swhere), [`how`](https://github.com/msjurset/how), [`why`](https://github.com/msjurset/why), and [`explain`](https://github.com/msjurset/explain) that answers *"When did X happen, or when will X happen next?"* in milliseconds using 100% local probes.

## Install

### Homebrew (macOS & Linux)

```sh
brew install msjurset/tap/when
```

### Go Install

```sh
go install github.com/msjurset/when@latest
```

### Build from Source

```sh
git clone https://github.com/msjurset/when.git
cd when
make install
```

---

## What It Covers

- **Shell History**: `when docker`, `when 'git rebase'` — first run, last run, and total count from `~/.zsh_history` (`EXTENDED_HISTORY`).
- **Homebrew Formulae**: `when node`, `when uv` — reads `INSTALL_RECEIPT.json` directly from the Cellar with zero `brew` subprocess overhead.
- **Timeline Window**: `when -since today`, `when -since 2h`, `when -since 7d` — unified chronological view of Homebrew packages upgraded, git commits in CWD, and files modified in CWD.
- **Files, Directories & Git Refs**: `when README.md`, `when v0.2.0`, `when main` — filesystem created/modified dates plus git commit timestamps.
- **Processes & Listening Ports**: `when :8080`, `when pid:1234`, `when postgres` — exact start time and uptime.
- **Crontab Jobs, Cron Expressions & LaunchAgents**: `when cron` / `when jobs` lists all active `crontab -l` jobs sorted by next run with their actual commands; `when jrnl` matches specific crontab jobs; `when '0 9 * * 1-5'` / `when @monthly` calculates the next 5 fire times of any cron expression.
- **Domains, HTTP & TLS Certificates**: `when github.com`, `when http://apple.com`, `when https://example.com`, `when cert.pem` — RDAP domain registration/update/expiration dates, TLS certificate issuance and expiry, and HTTP `Last-Modified`/`Expires` headers.
- **Epochs, Date Math & World Clock**: `when 1795099839`, `when +90d`, `when -14d`, `when tokyo`, `when utc`, `when America/New_York`.
- **System Events & macOS Apps**: `when boot`, `when wake`, `when sleep`, `when backup`, `when Ghostty`.
- **Pipe-Aware**: Pipe targets on stdin (`printf "node\nuv\n" | when`).

## Configuration (`~/.config/when/config.toml`)

`when` works out of the box with zero configuration. To customize which sources run during `when -since <window>`, generate the default config:

```sh
when -init-config
```

- **Enabled by default (high-signal)**: `brew`, `git` (CWD or 1-level child repos), `files` (CWD), `downloads` (`~/Downloads`), `history` (Zsh summary), `apps` (`/Applications`), `system` (boot), `backup` (Time Machine).
- **Disabled by default (opt-in)**: `desktop`, `wake`, `sleep`, `launchd`, `brew_casks`, `ssh`, `dotfiles`, `crashes`, `mac_updates`, `screenshots`, `trash`, `documents`, `local_bin`, `python_tools`, `cargo_bins`, `node_globals`.
- Query any source on demand without editing config using `-only`:
  ```sh
  when -since today -only brew,git
  when -since 7d -only dotfiles,wake
  ```

## Flags

| Flag | Description |
|------|-------------|
| `-config <path>` | Path to config file (default `~/.config/when/config.toml`) |
| `-init-config` | Create default config file at `~/.config/when/config.toml` |
| `-force` | Overwrite existing config file when used with `-init-config` |
| `-since <window>` | Timeline since `today`, `yesterday`, `2h`, `7d`, `2w`, or `YYYY-MM-DD` |
| `-only <sources>` | Comma-separated source override for `-since` |
| `-all` | Enable all 24 `-since` sources regardless of config toggles |
| `-explain` | Show which probes and data sources `when` uses for the target without running them |
| `-no-header` | Omit table column headers |
| `-json` | Output structured JSON |
| `-v` | Show elapsed probe timing |
| `-completion <shell>` | Print shell completion script (`zsh` or `bash`) |
| `-version` | Print version and exit |

## License

[MIT](LICENSE)
