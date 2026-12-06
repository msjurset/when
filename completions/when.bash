_when() {
  local cur prev opts
  COMPREPLY=()
  cur="${COMP_WORDS[COMP_CWORD]}"
  prev="${COMP_WORDS[COMP_CWORD-1]}"
  opts="-since -no-header -json -v -completion -version -help"

  case "$prev" in
    -completion)
      COMPREPLY=( $(compgen -W "zsh bash" -- "$cur") )
      return 0
      ;;
    -since)
      COMPREPLY=( $(compgen -W "today yesterday 1h 2h 24h 7d 2w" -- "$cur") )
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
