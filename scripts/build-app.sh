#!/usr/bin/env bash
# build/Tabghostty.app を作る（design D8、phase6 design D7、decouple-from-webtabinal）。
#
#   make app                                              daemon/ を ghostty タグでビルドして同梱する
#   TABGHOSTTY_DAEMON=/path/to/tabghostty-daemon make app ビルド済みのデーモンを同梱する（daemon/ はビルドしない）
#
# アプリアイコンは Resources/icon.svg から scripts/generate-icon.swift で作り、Contents/Resources/AppIcon.icns に置く（phase7 design D2）。
# デーモンは Contents/MacOS/tabghostty-daemon として置く。Info.plist の TabghosttyDaemonRevision に、
# 同梱したデーモンの出どころ（tabghostty-<コミット>。ビルド済みのバイナリを使ったときは prebuilt）を記録する。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
APP_NAME="Tabghostty"
BUNDLE_ID="com.tabghostty.app"
OUTPUT_DIR="$ROOT/build"
APP="$OUTPUT_DIR/$APP_NAME.app"
STATIC_DIST="$ROOT/daemon/internal/static/dist"
ICON_SOURCE="$ROOT/Resources/icon.svg"

die() { echo "build-app: $*" >&2; exit 1; }

# 1. デーモンを用意する（Swift のビルドより先に、失敗を知らせる）。
if [[ -n "${TABGHOSTTY_DAEMON:-}" ]]; then
  [[ -f "$TABGHOSTTY_DAEMON" && -x "$TABGHOSTTY_DAEMON" ]] \
    || die "TABGHOSTTY_DAEMON に指定したファイルが無いか、実行できません: $TABGHOSTTY_DAEMON"
  DAEMON="$TABGHOSTTY_DAEMON"
  DAEMON_REVISION="prebuilt"
else
  find "$STATIC_DIST" -mindepth 1 ! -name .gitkeep -exec rm -rf {} +
  echo "build-app: デーモンを daemon/ から ghostty タグでビルドします"
  make -C "$ROOT" daemon
  DAEMON="$ROOT/daemon/bin/tabghostty-daemon"
  [[ -x "$DAEMON" ]] || die "デーモンのビルド結果が見つかりません: $DAEMON"
  DAEMON_REVISION="tabghostty-$(git -C "$ROOT" rev-parse HEAD 2>/dev/null || echo unknown)"
  if [[ -n "$(git -C "$ROOT" status --porcelain -- daemon 2>/dev/null)" ]]; then
    DAEMON_REVISION="$DAEMON_REVISION-dirty"
  fi
fi

# 2. Tabghostty をビルドする。
[[ -d "$ROOT/Vendor/GhosttyVt.xcframework" ]] || die "libghostty-vt が見つかりません。先に \`make deps\` を実行してください。"
swift build -c release --package-path "$ROOT" --product "$APP_NAME"
BIN_DIR="$(swift build -c release --package-path "$ROOT" --show-bin-path)"
[[ -x "$BIN_DIR/$APP_NAME" ]] || die "ビルド結果が見つかりません: $BIN_DIR/$APP_NAME"

VERSION="$(git -C "$ROOT" describe --tags --abbrev=0 2>/dev/null | sed 's/^v//' || true)"
VERSION="${VERSION:-0.1.0}"
BUILD_NUMBER="$(git -C "$ROOT" rev-list --count HEAD 2>/dev/null || echo 1)"

# 3. 一時ディレクトリでバンドルを組み立て、できあがってから置き換える。
mkdir -p "$OUTPUT_DIR"
STAGING="$(mktemp -d "$OUTPUT_DIR/.$APP_NAME.XXXXXX")"
trap 'rm -rf "$STAGING"' EXIT
STAGED_APP="$STAGING/$APP_NAME.app"
mkdir -p "$STAGED_APP/Contents/MacOS" "$STAGED_APP/Contents/Resources"
cp "$BIN_DIR/$APP_NAME" "$STAGED_APP/Contents/MacOS/$APP_NAME"
cp "$DAEMON" "$STAGED_APP/Contents/MacOS/tabghostty-daemon"
cp "$ROOT/Vendor/SymbolsNerdFontMono-Regular.ttf" "$ROOT/Vendor/SymbolsNerdFont-LICENSE" "$STAGED_APP/Contents/Resources/"
chmod 755 "$STAGED_APP/Contents/MacOS/$APP_NAME" "$STAGED_APP/Contents/MacOS/tabghostty-daemon"
[[ -f "$ICON_SOURCE" ]] || die "アイコンの元画像が見つかりません: $ICON_SOURCE"
swift "$ROOT/scripts/generate-icon.swift" "$ICON_SOURCE" "$STAGED_APP/Contents/Resources/AppIcon.icns" >/dev/null \
  || die "アイコンを作れません: $ICON_SOURCE"

# 4. Info.plist
cat >"$STAGED_APP/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleDevelopmentRegion</key>
	<string>en</string>
	<key>CFBundleExecutable</key>
	<string>$APP_NAME</string>
	<key>CFBundleIconFile</key>
	<string>AppIcon</string>
	<key>CFBundleIdentifier</key>
	<string>$BUNDLE_ID</string>
	<key>CFBundleInfoDictionaryVersion</key>
	<string>6.0</string>
	<key>CFBundleName</key>
	<string>$APP_NAME</string>
	<key>CFBundleDisplayName</key>
	<string>$APP_NAME</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>$VERSION</string>
	<key>CFBundleVersion</key>
	<string>$BUILD_NUMBER</string>
	<key>LSMinimumSystemVersion</key>
	<string>14.0</string>
	<key>NSHighResolutionCapable</key>
	<true/>
	<key>NSPrincipalClass</key>
	<string>NSApplication</string>
	<key>TabghosttyDaemonRevision</key>
	<string>$DAEMON_REVISION</string>
</dict>
</plist>
EOF
plutil -lint "$STAGED_APP/Contents/Info.plist" >/dev/null

# 5. ad-hoc で署名する（内側の実行ファイルから）。
codesign --force --sign - "$STAGED_APP/Contents/MacOS/tabghostty-daemon"
codesign --force --sign - "$STAGED_APP"

rm -rf "$APP"
mv "$STAGED_APP" "$APP"
echo "build-app: ${APP}（デーモン: ${DAEMON_REVISION}）"
