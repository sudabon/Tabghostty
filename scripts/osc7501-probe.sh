#!/usr/bin/env bash
# Tabghostty: Program Status（OSC 7501）の動作確認用のプローブ（openspec/changes/add-program-status design D10、
# spec: program-status「Program status support query」「Program status records」）。
# webtabinal の osc9-notification-probe.sh と同じ役割。
#
# Tabghostty のタブで実行する。
#   1. 問い合わせ `ESC ] 7501 ; ? ST` と、続けて `CSI c`（DA）を送り、返ってきた応答と、どちらが先に届いたかを出す。
#      7501 の応答が DA より先に届けば対応している（デーモンが答える）。
#   2. 3 秒おきに `working` → `blocked kind=permission` → `working progress=50` → `done`（msg 付き）を報告する。
#      pill は working → 許可待ち → working 50% → done と変わる。
#
#   bash scripts/osc7501-probe.sh            終端に ESC \ を使う
#   bash scripts/osc7501-probe.sh --bel      終端に BEL を使う
#   bash scripts/osc7501-probe.sh --error    最後を error にする（msg 付き）
#   bash scripts/osc7501-probe.sh --clear    最後に state=clear を送って記録を消す
#   bash scripts/osc7501-probe.sh --interval 5
#
# デスクトップ通知（許可待ちと done の 2 つ）が出るのは、次の 3 つを満たすときだけ。満たさなければ、
# 見ていないタブに未読の印が付くだけになる。
#   - 設定の「通知するコマンド」に `bash` がある（一覧を空にしてもよい）。既定の一覧は claude・codex・
#     cursor-agent・agent で、このプローブは `bash` として動くので、既定のままでは通知は出ない。
#   - Tabghostty が前面にないか、このタブを見ていない（実行してすぐ別のアプリに切り替える）。
#   - done が blocked から 4 秒より後に届く。通知は、セッションごとに 4 秒の重複排除（最初の 1 つだけを出す）を
#     通るので、間隔を 2 秒以下にすると done の通知が出ないことがある（pill は変わる）。
set -euo pipefail

ST=$'\e\\'
FINAL=done
CLEAR=0
INTERVAL=3

usage() {
  sed -n '2,/^set -euo/p' "${BASH_SOURCE[0]}" | sed -e '/^set -euo/d' -e 's/^# \{0,1\}//'
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --bel) ST=$'\a' ;;
    --st) ST=$'\e\\' ;;
    --error) FINAL=error ;;
    --clear) CLEAR=1 ;;
    --interval)
      shift
      [[ "${1:-}" =~ ^[0-9]+$ ]] || { echo "osc7501-probe: --interval には秒数を指定してください" >&2; exit 2; }
      INTERVAL="$1"
      ;;
    -h|--help) usage; exit 0 ;;
    *) echo "osc7501-probe: 知らない引数です: $1" >&2; usage >&2; exit 2 ;;
  esac
  shift
done

[[ -t 0 && -t 1 ]] || { echo "osc7501-probe: 端末の中で実行してください" >&2; exit 2; }
TTY=/dev/tty

report() {
  printf '\e]7501;%s%s' "$1" "$ST" > "$TTY"
}

b64() {
  printf '%s' "$1" | base64 | tr -d '\n'
}

# --- 1. 問い合わせ -----------------------------------------------------------
saved_stty="$(stty -g < "$TTY")"
restore_tty() { stty "$saved_stty" < "$TTY" 2>/dev/null || true; }
trap restore_tty EXIT
# 1 文字ずつ、1 秒届かなければ読むのをやめる。
stty raw -echo min 0 time 10 < "$TTY"
printf '\e]7501;?%s\e[c' "$ST" > "$TTY"
reply="$(dd bs=1 count=1024 < "$TTY" 2>/dev/null || true)"
restore_tty
trap - EXIT

printf '問い合わせの応答: %s\n' "$(printf '%s' "$reply" | cat -v)"
case "$reply" in
  *$'\e]7501;?'*)
    before_da="${reply%%$'\e[?'*}"
    if [[ "$before_da" == *$'\e]7501;?'* ]]; then
      echo "→ 対応している（7501 の応答が DA より先に届いた）"
    else
      echo "→ 7501 の応答が DA の後に届いた（プログラムは非対応と判断する）"
    fi
    ;;
  *)
    echo "→ 7501 の応答が無い（非対応。設定の state.program_status と state.enabled を確かめてください）"
    ;;
esac

# --- 2. 報告 -----------------------------------------------------------------
step() {
  echo "→ $1"
  report "$1"
  sleep "$INTERVAL"
}

step "state=working:app=probe"
step "state=blocked:kind=permission:app=probe:msg=$(b64 'Apply the probe change?')"
step "state=working:progress=50:app=probe:msg=$(b64 'Halfway there')"
if [[ "$FINAL" == error ]]; then
  echo "→ state=error:app=probe（msg 付き）"
  report "state=error:app=probe:msg=$(b64 'Probe failed on purpose')"
else
  echo "→ state=done:app=probe（msg 付き）"
  report "state=done:app=probe:msg=$(b64 'Probe finished')"
fi

if [[ "$CLEAR" == 1 ]]; then
  sleep "$INTERVAL"
  echo "→ state=clear"
  report "state=clear"
fi
