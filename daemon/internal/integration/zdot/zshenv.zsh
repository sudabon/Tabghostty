# Tabghostty ZDOTDIR proxy: user's .zshenv, then restore our ZDOTDIR.
if [[ -n "${USER_ZDOTDIR:-}" && -f "$USER_ZDOTDIR/.zshenv" ]]; then
  TABGHOSTTY_ZDOTDIR=$ZDOTDIR
  ZDOTDIR=$USER_ZDOTDIR
  if [[ $USER_ZDOTDIR != $TABGHOSTTY_ZDOTDIR ]]; then
    . "$USER_ZDOTDIR/.zshenv"
  fi
  USER_ZDOTDIR=$ZDOTDIR
  ZDOTDIR=$TABGHOSTTY_ZDOTDIR
fi
