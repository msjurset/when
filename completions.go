package main

import (
	"fmt"
	"io"
)

func printCompletion(shell string, stdout, stderr io.Writer) int {
	switch shell {
	case "zsh":
		fmt.Fprint(stdout, zshCompletion)
		return 0
	case "bash":
		fmt.Fprint(stdout, bashCompletion)
		return 0
	default:
		fmt.Fprintf(stderr, "when: unsupported shell %q (supported: zsh, bash)\n", shell)
		return 2
	}
}

const zshCompletion = `#compdef when

_when() {
  local context state state_descr line
  typeset -A opt_args

  _arguments -C \
    '(- *)-version[Print version and exit]' \
    '(- *)-h[Show help]' \
    '(- *)-help[Show help]' \
    '(- *)-completion[Print shell completion script]:shell:(zsh bash)' \
    '-config[Path to config file]:file:_files' \
    '-init-config[Create default config file at ~/.config/when/config.toml]' \
    '-force[Overwrite existing config file when used with -init-config]' \
    '-since[Show timeline of local activity since window]:window:(today yesterday 1h 2h 24h 7d 2w)' \
    '-only[Comma-separated source filter for -since]:sources:(brew git files downloads history apps system backup desktop wake sleep launchd brew_casks ssh dotfiles crashes mac_updates screenshots trash documents local_bin python_tools cargo_bins node_globals)' \
    '-all[Enable all 24 -since sources regardless of config toggles]' \
    '-explain[Explain which probes and data sources when uses for the target]' \
    '-no-header[Omit table column headers]' \
    '-json[Output structured JSON]' \
    '-v[Show elapsed probe timing]' \
    '*: :->args'

  case "$state" in
    args)
      [[ "$PREFIX" == -* ]] && return 0
      _alternative \
        'keywords:when keyword:((cron:"Next run for all active crontab jobs" jobs:"Next run for all active crontab jobs" boot:"Last system boot time and uptime" wake:"Recent macOS wake events" sleep:"Recent macOS sleep events" backup:"Last Time Machine backup" utc:"Current UTC time" tokyo:"Current time in Tokyo" london:"Current time in London"))' \
        'files:file:_files'
      ;;
  esac
}

_when "$@"
`

const bashCompletion = `_when() {
  local cur prev opts
  COMPREPLY=()
  cur="${COMP_WORDS[COMP_CWORD]}"
  prev="${COMP_WORDS[COMP_CWORD-1]}"
  opts="-config -init-config -force -since -only -all -explain -no-header -json -v -completion -version -help"

  case "$prev" in
    -completion)
      COMPREPLY=( $(compgen -W "zsh bash" -- "$cur") )
      return 0
      ;;
    -config)
      COMPREPLY=( $(compgen -f -- "$cur") )
      return 0
      ;;
    -since)
      COMPREPLY=( $(compgen -W "today yesterday 1h 2h 24h 7d 2w" -- "$cur") )
      return 0
      ;;
    -only)
      COMPREPLY=( $(compgen -W "brew git files downloads history apps system backup desktop wake sleep launchd brew_casks ssh dotfiles crashes mac_updates screenshots trash documents local_bin python_tools cargo_bins node_globals" -- "$cur") )
      return 0
      ;;
  esac

  if [[ "$cur" == -* ]]; then
    COMPREPLY=( $(compgen -W "$opts" -- "$cur") )
    return 0
  fi

  COMPREPLY=( $(compgen -W "boot wake sleep backup utc tokyo london" -- "$cur") $(compgen -f -- "$cur") )
}

complete -F _when when
`
