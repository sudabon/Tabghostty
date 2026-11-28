# Tabghostty zsh integration v2
# Guard: only active inside Tabghostty sessions
[[ -z "$TABGHOSTTY_SESSION_ID" ]] && return
[[ -n "$TABGHOSTTY_INTEGRATION_LOADED" ]] && return
TABGHOSTTY_INTEGRATION_LOADED=1

__tabghostty_osc() {
  printf '\033]%s\033\\' "$1"
}

__tabghostty_cwd() {
  emulate -L zsh -o extendedglob
  local LC_ALL=C
  local encoded="${PWD//(#m)[^a-zA-Z0-9._~\/-]/%${(l:2::0:)$(([##16]#MATCH))}}"
  __tabghostty_osc "7;file://${encoded}"
}

__tabghostty_precmd() {
  local code=$?
  __tabghostty_osc "133;D;${code}"
  __tabghostty_cwd
  __tabghostty_osc "133;A"
}

__tabghostty_preexec() {
  local b64
  b64=$(printf '%s' "$1" | base64 | tr -d '\n')
  __tabghostty_osc "9973;cmd;${b64}"
  __tabghostty_osc "133;C"
}

# Announce that the shell is terminating on its own. `exit` and Ctrl+D return
# the last command's status, so the daemon cannot tell a user-requested exit
# from a crash by status alone; this signal is what distinguishes them.
__tabghostty_zshexit() {
  local code=$?
  [[ -n "$__tabghostty_exit_sent" ]] && return
  __tabghostty_exit_sent=1
  __tabghostty_osc "9973;exit;${code}"
}

autoload -Uz add-zsh-hook
add-zsh-hook precmd __tabghostty_precmd
add-zsh-hook preexec __tabghostty_preexec
add-zsh-hook chpwd __tabghostty_cwd
# add-zsh-hook folds any zshexit function the user's rc already defined into
# zshexit_functions, so both run.
add-zsh-hook zshexit __tabghostty_zshexit

# Initial CWD
__tabghostty_cwd
