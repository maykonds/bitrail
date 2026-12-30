# BitRail Bash / Zsh @project Tab-Completion
_br_complete() {
  local cur="${COMP_WORDS[COMP_CWORD]}"
  local IFS=$'\n'
  COMPREPLY=( $(br complete "$cur" 2>/dev/null) )
}
complete -F _br_complete br
complete -F _br_complete bitrail
