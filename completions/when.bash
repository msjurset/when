_when() {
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
