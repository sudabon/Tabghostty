# Tabghostty ZDOTDIR proxy: user's .zshrc, then load OSC integration.
if [[ -n "${TABGHOSTTY_ZSHRC_LOADED:-}" ]]; then
  ZDOTDIR=${USER_ZDOTDIR:-$ZDOTDIR}
  return
fi
TABGHOSTTY_ZSHRC_LOADED=1

if [[ "${TABGHOSTTY_INJECTION:-}" == "1" ]]; then
  HISTFILE=${USER_ZDOTDIR:-$HOME}/.zsh_history
fi

if [[ "${TABGHOSTTY_INJECTION:-}" == "1" && -o rcs && -n "${USER_ZDOTDIR:-}" && -f "$USER_ZDOTDIR/.zshrc" ]]; then
  TABGHOSTTY_ZDOTDIR=$ZDOTDIR
  ZDOTDIR=$USER_ZDOTDIR
  . "$USER_ZDOTDIR/.zshrc"
  ZDOTDIR=$TABGHOSTTY_ZDOTDIR
fi

if [[ -n "${TABGHOSTTY_SESSION_ID:-}" && -n "${TABGHOSTTY_INTEGRATION_PATH:-}" && -f "$TABGHOSTTY_INTEGRATION_PATH" ]]; then
  . "$TABGHOSTTY_INTEGRATION_PATH"
fi

# Login shells still need our .zlogin; restore ZDOTDIR afterwards there.
if [[ ! -o login && -n "${USER_ZDOTDIR:-}" ]]; then
  ZDOTDIR=$USER_ZDOTDIR
fi
