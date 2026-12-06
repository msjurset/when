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

## Flags

| Flag | Description |
|------|-------------|
| `-since <window>` | Timeline since `today`, `yesterday`, `2h`, `7d`, `2w`, or `YYYY-MM-DD` |
| `-no-header` | Omit table column headers |
| `-json` | Output structured JSON |
| `-v` | Show elapsed probe timing |
| `-completion <shell>` | Print shell completion script (`zsh` or `bash`) |
| `-version` | Print version and exit |

## License

[MIT](LICENSE)
