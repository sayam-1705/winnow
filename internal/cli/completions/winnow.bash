# bash completion for winnow
_winnow() {
  local cur prev cmd
  COMPREPLY=()
  cur="${COMP_WORDS[COMP_CWORD]}"
  prev="${COMP_WORDS[COMP_CWORD-1]}"
  cmd="${COMP_WORDS[1]}"
  local commands="scan clean explain packages apps ignore config list log gui completion version help"
  local common="--only --deep --root --exclude --tmp-age --large-size --large-age --dup-min-size --node-modules-age --journal-keep"
  local scanners="temp usercache trash apt kernels snap flatpak docker logs devcache projects large duplicates admin pkg-apt pkg-npm pkg-pnpm pkg-pip app-deb app-snap app-flatpak appcache leftovers"

  if [ "$COMP_CWORD" -eq 1 ]; then
    COMPREPLY=( $(compgen -W "$commands" -- "$cur") )
    return
  fi
  case "$prev" in
    --only|--all-in) COMPREPLY=( $(compgen -W "$scanners" -- "$cur") ); return ;;
    --max-risk) COMPREPLY=( $(compgen -W "low medium high" -- "$cur") ); return ;;
    --root|--exclude) COMPREPLY=( $(compgen -d -- "$cur") ); return ;;
  esac
  case "$cmd" in
    scan)       COMPREPLY=( $(compgen -W "$common --explain --json" -- "$cur") ) ;;
    clean)      COMPREPLY=( $(compgen -W "$common --max-risk --select --all-in --dry-run --yes --permanent" -- "$cur") ) ;;
    explain)    COMPREPLY=( $(compgen -W "$common" -- "$cur") ) ;;
    packages|apps) COMPREPLY=( $(compgen -W "$common --filter --json" -- "$cur") ) ;;
    ignore)     COMPREPLY=( $(compgen -W "--list --remove" -- "$cur") ) ;;
    config)     COMPREPLY=( $(compgen -W "--init" -- "$cur") ) ;;
    log)        COMPREPLY=( $(compgen -W "-n --reinstall --since" -- "$cur") ) ;;
    gui)        COMPREPLY=( $(compgen -W "$common --addr --no-open" -- "$cur") ) ;;
    completion) COMPREPLY=( $(compgen -W "bash zsh fish" -- "$cur") ) ;;
  esac
}
complete -F _winnow winnow
