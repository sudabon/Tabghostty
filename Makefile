VENDOR_XCFRAMEWORK := Vendor/GhosttyVt.xcframework

# Swift Testing のマクロプラグインの場所（使っている toolchain から求める）。
# Command Line Tools の Swift 6.4（swiftbuild）では、`swift build` と `swift test` を交互に実行すると
# TestingMacros プラグインが見つからずにテストのコンパイルが失敗することがあるため、明示的に渡す。
SWIFT_TESTING_PLUGIN_DIR := $(shell d="$$(dirname "$$(xcrun --find swift 2>/dev/null)")/../lib/swift/host/plugins/testing"; [ -d "$$d" ] && cd "$$d" && pwd)
SWIFT_TEST_FLAGS := $(if $(SWIFT_TESTING_PLUGIN_DIR),-Xswiftc -plugin-path -Xswiftc $(SWIFT_TESTING_PLUGIN_DIR))

.PHONY: deps build test test-tsan check-deps check-libghostty fixtures app install daemon daemon-test screens

## libghostty-vt と Symbols Nerd Font Mono を取得・検証して Vendor/ に置く
deps:
	bash scripts/fetch-libghostty.sh
	bash scripts/fetch-nerd-font.sh

check-deps: check-libghostty
	@bash scripts/fetch-nerd-font.sh --check

check-libghostty:
	@test -d $(VENDOR_XCFRAMEWORK) || { \
		echo "libghostty-vt が見つかりません（$(VENDOR_XCFRAMEWORK)）。先に \`make deps\` を実行してください。" >&2; \
		exit 1; }
	@. scripts/libghostty.lock; \
		[ "$$(cat $(VENDOR_XCFRAMEWORK)/.tabghostty-verified 2>/dev/null)" = "$$LIBGHOSTTY_VERSION $$LIBGHOSTTY_SHA256" ] || { \
		echo "Vendor/ の libghostty-vt が scripts/libghostty.lock（$${LIBGHOSTTY_VERSION}）と一致しません。先に \`make deps\` を実行してください。" >&2; \
		exit 1; }

## daemon/tests/fixtures/agents（screen.txt を含む）を Tests/Fixtures/ に取り込む（FIXTURES_SOURCE_DIR、既定は daemon）
fixtures:
	bash scripts/sync-fixtures.sh

## 全ターゲットをビルドする
build: check-deps
	swift build

## テストを実行する
test: check-deps
	swift test $(SWIFT_TEST_FLAGS)

## Thread Sanitizer 付きでテストを実行する（並行アクセスの検査）
test-tsan: check-deps
	swift test --sanitize=thread $(SWIFT_TEST_FLAGS)

## build/Tabghostty.app を作る（daemon/ を ghostty タグでビルドして同梱する。TABGHOSTTY_DAEMON でビルド済みを指定）
app: check-deps
	bash scripts/build-app.sh

## build/Tabghostty.app を作り、起動中の Tabghostty を終了して /Applications/Tabghostty.app に置き換える（デーモンとセッションは止めない。TABGHOSTTY_INSTALL_DIR で置き換える先を変えられる）
install: app
	bash scripts/install-app.sh

# 同梱するデーモン（daemon/。phase6 design D7）は、Vendor/ の libghostty-vt に cgo でリンクする。
# pkg-config の代わりに daemon/scripts/pkg-config を使う（pkg-config も Zig も要らない）。
# Go のビルドキャッシュは、cgo のヘッダーやライブラリ（Vendor/ の libghostty-vt）の変化に気づかない（pkg-config の出力はキャッシュのキーに入らない）。
# 検証済みの libghostty-vt の SHA-256 と Vendor/ の場所を CGO_CFLAGS に入れて、キャッシュのキーに含める
# （版を上げたときと、別の場所のチェックアウトでビルドしたときに cgo の部分を作り直す。場所を入れないと、消したチェックアウトの -L を使い回してリンクに失敗する）。
LIBGHOSTTY_VERIFIED := $(shell cat $(VENDOR_XCFRAMEWORK)/.tabghostty-verified 2>/dev/null | awk '{print $$2}')
DAEMON_GO_ENV := PKG_CONFIG=$(CURDIR)/daemon/scripts/pkg-config CGO_ENABLED=1 \
	CGO_CFLAGS="-g -O2 -DTABGHOSTTY_LIBGHOSTTY_SHA256=$(LIBGHOSTTY_VERIFIED) -DTABGHOSTTY_LIBGHOSTTY_DIR=$(CURDIR)/$(VENDOR_XCFRAMEWORK)"

## 同梱するデーモンを daemon/ から ghostty タグでビルドする（daemon/bin/tabghostty-daemon）
daemon: check-libghostty
	find daemon/internal/static/dist -mindepth 1 ! -name .gitkeep -exec rm -rf {} +
	cd daemon && $(DAEMON_GO_ENV) go build -tags ghostty -o bin/tabghostty-daemon ./cmd/webtabinal

## デーモンのテスト（既定のビルドと、ghostty タグに -race を付けたビルド）
daemon-test: check-libghostty
	cd daemon && go test ./...
	cd daemon && $(DAEMON_GO_ENV) go test -race -tags ghostty ./...

## daemon/ のフィクスチャの最終画面（screen.txt と screen.meta.json）を作り直し、Tests/Fixtures/ に取り込む
screens: check-libghostty
	cd daemon && $(DAEMON_GO_ENV) go test -count=1 -tags ghostty ./internal/agentdetect -run TestFixtureReferenceScreens -update-screens
	bash scripts/sync-fixtures.sh
