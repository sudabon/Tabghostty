# Tabghostty bash integration v2
# Guard: only active inside Tabghostty sessions. bash 3.2 compatible.
[[ -z "$TABGHOSTTY_SESSION_ID" ]] && return
[[ -n "$TABGHOSTTY_INTEGRATION_LOADED" ]] && return
TABGHOSTTY_INTEGRATION_LOADED=1

__tabghostty_osc() {
  printf '\033]%s\033\\' "$1"
}

__tabghostty_cwd() {
  local LC_ALL=C
  local pwd="$PWD"
  local encoded="" i=0 c hex
  local len=${#pwd}
  while [ "$i" -lt "$len" ]; do
    c=${pwd:i:1}
    case "$c" in
      [A-Za-z0-9._~/-]) encoded=$encoded$c ;;
      *)
        printf -v hex '%02X' "'$c"
        encoded=$encoded%$hex
        ;;
    esac
    i=$((i+1))
  done
  __tabghostty_osc "7;file://${encoded}"
}

__tabghostty_prompt() {
  local code=$?
  __tabghostty_in_prompt=1
  if [[ -n "$__tabghostty_cmd_running" ]]; then
    __tabghostty_osc "133;D;${code}"
    __tabghostty_cmd_running=
  fi
  __tabghostty_cwd
  __tabghostty_osc "133;A"
  if [[ -n "$__tabghostty_rest_prompt" ]]; then
    eval "$__tabghostty_rest_prompt"
  fi
  __tabghostty_preexec_ready=1
  __tabghostty_in_prompt=
}

__tabghostty_debug() {
  local ret=$?
  if [[ -n "$__tabghostty_in_prompt" || -n "$COMP_LINE" || -z "$__tabghostty_preexec_ready" ]]; then
    return $ret
  fi
  case "$BASH_COMMAND" in
    __tabghostty_prompt*|__tabghostty_debug*|__tabghostty_cwd*|__tabghostty_osc*)
      return $ret
      ;;
  esac
  if [[ -z "$__tabghostty_cmd_running" ]]; then
    __tabghostty_cmd_running=1
    __tabghostty_preexec_ready=
    local b64
    b64=$(printf '%s' "$BASH_COMMAND" | base64 | tr -d '\n')
    __tabghostty_osc "9973;cmd;${b64}"
    __tabghostty_osc "133;C"
  fi
  if [[ -n "$__tabghostty_prior_debug_cmd" ]]; then
    eval "$__tabghostty_prior_debug_cmd"
  fi
  return $ret
}

__tabghostty_install_prompt() {
  local decl
  decl=$(declare -p PROMPT_COMMAND 2>/dev/null) || decl=
  case "$decl" in
    'declare -a '*|'declare -ax '*)
      local _i _rest=
      for _i in "${PROMPT_COMMAND[@]}"; do
        if [[ "$_i" == __tabghostty_prompt ]]; then
          continue
        fi
        _rest="${_rest}${_i}; "
      done
      __tabghostty_rest_prompt=$_rest
      PROMPT_COMMAND=('__tabghostty_prompt')
      ;;
    *)
      case "${PROMPT_COMMAND-}" in
        __tabghostty_prompt) return ;;
      esac
      __tabghostty_rest_prompt=${PROMPT_COMMAND-}
      PROMPT_COMMAND='__tabghostty_prompt'
      ;;
  esac
}

# Announce that the shell is terminating on its own. `exit` and Ctrl+D return
# the last command's status, so the daemon cannot tell a user-requested exit
# from a crash by status alone; this signal is what distinguishes them.
__tabghostty_setstatus() {
  return $1
}

__tabghostty_atexit() {
  local code=$?
  if [[ -z "$__tabghostty_exit_sent" ]]; then
    __tabghostty_exit_sent=1
    __tabghostty_osc "9973;exit;${code}"
  fi
  if [[ -n "$__tabghostty_prior_exit_cmd" ]]; then
    # Hand the user's trap the status the shell is exiting with.
    eval "__tabghostty_setstatus $code; $__tabghostty_prior_exit_cmd"
  fi
  return $code
}

__tabghostty_prior_exit_cmd=
__tg_exit_trap=$(trap -p EXIT 2>/dev/null) || __tg_exit_trap=
if [[ -n "$__tg_exit_trap" ]]; then
  __tg_exit_trap=${__tg_exit_trap#trap -- \'}
  __tg_exit_trap=${__tg_exit_trap%\' EXIT}
  case "$__tg_exit_trap" in
    *__tabghostty_atexit*) ;;
    *) __tabghostty_prior_exit_cmd=$__tg_exit_trap ;;
  esac
fi
trap '__tabghostty_atexit' EXIT

__tabghostty_prior_debug_cmd=
__tg_trap=$(trap -p DEBUG 2>/dev/null) || __tg_trap=
if [[ -n "$__tg_trap" ]]; then
  __tg_trap=${__tg_trap#trap -- \'}
  __tg_trap=${__tg_trap%\' DEBUG}
  case "$__tg_trap" in
    *__tabghostty_debug*) ;;
    *) __tabghostty_prior_debug_cmd=$__tg_trap ;;
  esac
fi
trap '__tabghostty_debug' DEBUG
__tabghostty_install_prompt

# Initial CWD
__tabghostty_cwd
__tabghostty_preexec_ready=1
