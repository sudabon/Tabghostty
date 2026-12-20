#!/usr/bin/env bash
# Symbols Nerd Font Mono とライセンスを検証して Vendor/ に置く。--check は検証だけを行う。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VENDOR="$ROOT/Vendor"
FONT=SymbolsNerdFontMono-Regular.ttf
LICENSE=SymbolsNerdFont-LICENSE
STAMP=.tabghostty-nerd-font-verified

die() { echo "fetch-nerd-font: $*" >&2; exit 1; }

# shellcheck source=nerd-font.lock
source "$ROOT/scripts/nerd-font.lock"
stamp_value="$NERD_FONT_VERSION $NERD_FONT_SHA256"

verify_files() (
  cd "$1" || exit 1
  printf '%s  %s\n' "$NERD_FONT_SHA256" "$FONT" "$NERD_FONT_LICENSE_SHA256" "$LICENSE" \
    | shasum -a 256 --check --status
)

if [[ -f "$VENDOR/$STAMP" && "$(cat "$VENDOR/$STAMP")" == "$stamp_value" \
      && -f "$VENDOR/$FONT" && -f "$VENDOR/$LICENSE" ]] && verify_files "$VENDOR"; then
  if [[ "${1:-}" != --check ]]; then
    echo "fetch-nerd-font: Symbols Nerd Font Mono $NERD_FONT_VERSION は検証済みで配置済みです"
  fi
  exit 0
fi
if [[ "${1:-}" == --check ]]; then
  die 'Vendor/ の Symbols Nerd Font Mono が無いか scripts/nerd-font.lock と一致しません。先に `make deps` を実行してください。'
fi

mkdir -p "$VENDOR/tmp"
WORK="$(mktemp -d "$VENDOR/tmp/nerd-font.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT
echo "fetch-nerd-font: $NERD_FONT_URL を取得します"
archive="$WORK/NerdFontsSymbolsOnly.tar.xz"
curl -fsSL --retry 2 -o "$archive" "$NERD_FONT_URL" || die "ダウンロードに失敗しました: $NERD_FONT_URL"
actual="$(shasum -a 256 "$archive" | awk '{ print $1 }')"
[[ "$actual" == "$NERD_FONT_ARCHIVE_SHA256" ]] \
  || die "アーカイブの SHA-256 が一致しません（期待値 $NERD_FONT_ARCHIVE_SHA256、実際 $actual）"
tar -xf "$archive" -C "$WORK" "$FONT" LICENSE
mv "$WORK/LICENSE" "$WORK/$LICENSE"
verify_files "$WORK" || die "フォントまたはライセンスの SHA-256 が一致しません"

# 検証がすべて済んでから入れ替え、最後にスタンプを置く。
echo "$stamp_value" > "$WORK/$STAMP"
mv "$WORK/$LICENSE" "$VENDOR/$LICENSE"
mv "$WORK/$FONT" "$VENDOR/$FONT"
mv "$WORK/$STAMP" "$VENDOR/$STAMP"
echo "fetch-nerd-font: Symbols Nerd Font Mono $NERD_FONT_VERSION を $VENDOR に配置しました"
