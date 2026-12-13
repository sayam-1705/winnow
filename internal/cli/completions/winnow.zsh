#compdef winnow
# zsh completion for winnow
_winnow() {
  local -a commands scanners common
  commands=(
    'scan:Find things that can be cleaned up'
    'clean:Preview, confirm and remove items'
    'explain:Explain one item'
    'packages:List installed packages'
    'apps:List installed applications'
    'ignore:Hide items you want to keep'
    'config:Show or create the settings file'
    'list:List the available scanners'
    'log:Show what Winnow removed'
    'gui:Open the graphical interface'
    'completion:Print a shell completion script'
    'version:Print the version'
    'help:Show help'
  )
  scanners=(temp usercache trash apt kernels snap flatpak docker logs devcache projects large duplicates admin pkg-apt pkg-npm pkg-pnpm pkg-pip app-deb app-snap app-flatpak appcache leftovers)
  common=(
    '--only=[run only these scanners]:scanners:->scanners'
    '--deep[also run the slow scanners]'
    '--root=[folders for the deep scanners]:dir:_files -/'
    '--exclude=[folders to skip]:dir:_files -/'
    '--tmp-age=[age of /tmp entries]:age:'
    '--large-size=[minimum size of large files]:size:'
    '--large-age=[minimum age of large files]:age:'
    '--dup-min-size=[minimum size for duplicates]:size:'
    '--node-modules-age=[idle time for node_modules]:age:'
    '--journal-keep=[journal size to keep]:size:'
  )
  if (( CURRENT == 2 )); then
    _describe 'command' commands
    return
  fi
  case $words[2] in
    scan)     _arguments $common '--explain[print explanations]' '--json[JSON output]' ;;
    clean)    _arguments $common '--max-risk=[highest risk selected]:risk:(low medium high)' '--select=[item ids]:ids:' '--all-in=[select all of these scanners]:scanners:->scanners' '--dry-run[change nothing]' '--yes[do not ask]' '--permanent[skip the Trash]' ;;
    explain)  _arguments $common ;;
    packages|apps) _arguments $common '--filter=[name contains]:text:' '--json[JSON output]' ;;
    ignore)   _arguments '--list[show hidden items]' '--remove=[show again]:id:' ;;
    config)   _arguments '--init[create the settings file]' ;;
    log)      _arguments '-n=[entries]:count:' '--reinstall[print reinstall commands]' '--since=[only newer removals]:age:' ;;
    gui)      _arguments $common '--addr=[listen address]:addr:' '--no-open[do not open the browser]' ;;
    completion) _values 'shell' bash zsh fish ;;
  esac
  if [[ $state == scanners ]]; then
    _values -s , 'scanner' $scanners
  fi
}
_winnow "$@"
