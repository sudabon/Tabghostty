# build-system Specification

## Purpose
Defines how a developer obtains the libghostty-vt dependency, builds, and tests Tabghostty from a fresh clone in a reproducible and verifiable way.

## Requirements

### Requirement: Verified libghostty-vt acquisition

The repository SHALL provide a single command (`make deps`) that obtains libghostty-vt at the version pinned in the repository and places it at a fixed vendor location. The command SHALL verify the downloaded artifact against a checksum pinned in the repository, and against the upstream signature when upstream publishes one, before placing it. On any verification failure the command SHALL exit non-zero and SHALL leave no partially placed artifact.

#### Scenario: Fresh clone

- **WHEN** a developer runs `make deps` in a fresh clone with network access
- **THEN** the pinned libghostty-vt version is placed at the vendor location and the command exits 0

#### Scenario: Checksum mismatch

- **WHEN** the downloaded artifact does not match the pinned checksum
- **THEN** the command exits non-zero with a message naming the mismatch, and the vendor location does not contain the new artifact

#### Scenario: Already present

- **WHEN** `make deps` is run again and the vendor location already holds the verified pinned version
- **THEN** the command does not download again and exits 0

### Requirement: Vendored binaries stay out of version control

Downloaded or locally built libghostty-vt artifacts and SwiftPM build outputs SHALL be excluded from version control.

#### Scenario: Clean status after setup

- **WHEN** a developer runs `make deps` and `make build` in a clean checkout
- **THEN** `git status` reports no untracked or modified files

### Requirement: Minimum macOS version

Tabghostty SHALL declare macOS 14 as its minimum supported operating system.

#### Scenario: Package platform

- **WHEN** the package manifest is inspected
- **THEN** the declared macOS platform minimum is 14

### Requirement: Developer build and test commands

The repository SHALL provide `make build` to compile all targets and `make test` to run the automated test suite. Both SHALL work with the Xcode Command Line Tools alone (no full Xcode installation). When the libghostty-vt artifact is missing, both commands SHALL fail with a message instructing the developer to run `make deps`.

#### Scenario: Tests run with Command Line Tools only

- **WHEN** a developer with only the Command Line Tools installed runs `make deps` then `make test`
- **THEN** the test suite runs and reports its results

#### Scenario: Missing dependency

- **WHEN** a developer runs `make build` or `make test` before `make deps`
- **THEN** the command exits non-zero and tells the developer to run `make deps`

### Requirement: App bundle with bundled daemon

The repository SHALL provide `make app`, which produces `build/Tabghostty.app` containing the Tabghostty executable and the daemon at `Contents/MacOS/tabghostty-daemon`. The daemon SHALL come from a prebuilt binary given by `TABGHOSTTY_DAEMON` when set, and otherwise be built from the repository's `daemon/` with the `ghostty` build tag. Building the app bundle SHALL NOT require Node.js, npm, or a local webtabinal checkout, and SHALL NOT emit warnings about a missing webtabinal checkout or browser UI. The bundle SHALL declare macOS 14.0 as its minimum system version, use a bundle identifier distinct from WebTabinal.app, and record the source revision of the daemon it bundles.

#### Scenario: Build from sibling checkout

- **WHEN** `../webtabinal` exists beside the repository and a developer runs `make app`
- **THEN** `build/Tabghostty.app/Contents/MacOS/tabghostty-daemon` is built solely from `daemon/` with the ghostty screen model without reading or building `../webtabinal`, no warning is emitted, and the bundle's Info.plist records the Tabghostty revision the daemon came from

#### Scenario: Prebuilt daemon

- **WHEN** `TABGHOSTTY_DAEMON=/path/to/tabghostty-daemon make app` is run
- **THEN** that binary is bundled as `Contents/MacOS/tabghostty-daemon` and `daemon/` is not built

#### Scenario: Daemon source missing

- **WHEN** neither `TABGHOSTTY_DAEMON` nor a webtabinal checkout (nor Node.js) is available
- **THEN** `make app` builds `Contents/MacOS/tabghostty-daemon` from `daemon/` with no warning about webtabinal or a missing browser UI

#### Scenario: Coexists with WebTabinal.app

- **WHEN** both Tabghostty.app and WebTabinal.app are installed and running at the same time
- **THEN** macOS treats them as different applications (distinct bundle identifiers) and each connects to its own independent daemon, port, and configuration directory

### Requirement: Fixture synchronization from webtabinal

The repository SHALL provide `make fixtures`, which copies the bundled daemon's `daemon/tests/fixtures/agents` (originally from webtabinal), including any reference screens, into the repository's test fixtures and records the revision it was copied from. Tests SHALL use the committed copy and SHALL NOT require a webtabinal checkout.

#### Scenario: Tests without webtabinal

- **WHEN** `make test` runs on a machine without a webtabinal checkout
- **THEN** the fixture-based tests run against the committed fixtures

### Requirement: Install command

The repository SHALL provide `make install`, which builds the app bundle, quits a running Tabghostty if there is one, and replaces `/Applications/Tabghostty.app` with the new bundle. It SHALL NOT stop the daemon or any session. After installing, it SHALL print the steps for restarting `tabghostty-daemon serve` so that the newly bundled daemon is used without affecting any running webtabinal daemon.

#### Scenario: Upgrade while running

- **WHEN** Tabghostty is running with open sessions and the developer runs `make install`
- **THEN** Tabghostty quits, `/Applications/Tabghostty.app` is replaced, the sessions keep running in the daemon, and the printed restart instructions target `tabghostty-daemon serve`

#### Scenario: First install

- **WHEN** `/Applications/Tabghostty.app` does not exist
- **THEN** `make install` copies the new bundle there

### Requirement: Verified Nerd Font symbol acquisition

`make deps` SHALL obtain the pinned `SymbolsNerdFontMono-Regular.ttf` from upstream Nerd Fonts, verify its SHA-256 checksum against a lockfile pinned in the repository, and place it under `Vendor/` outside version control. On any download or checksum verification failure, the command SHALL exit non-zero and SHALL leave no partially placed font file. When the verified pinned font is already present, `make deps` SHALL skip re-downloading.

#### Scenario: Fresh clone acquires verified symbol font

- **WHEN** a developer runs `make deps` in a fresh clone with network access
- **THEN** the pinned `SymbolsNerdFontMono-Regular.ttf` is verified against the lockfile SHA-256 and placed under `Vendor/`, and `git status` reports no untracked font file

#### Scenario: Symbol font checksum mismatch

- **WHEN** the downloaded `SymbolsNerdFontMono-Regular.ttf` does not match the pinned SHA-256
- **THEN** the command exits non-zero with a message naming the mismatch and leaves no unverified file in `Vendor/`

#### Scenario: Already present symbol font

- **WHEN** `make deps` is run again and the verified pinned symbol font is already in `Vendor/`
- **THEN** the command skips downloading the font again and exits 0

### Requirement: Bundled Nerd Font in app bundle

`make app` SHALL copy the verified `SymbolsNerdFontMono-Regular.ttf` (along with its MIT license notice) into `build/Tabghostty.app/Contents/Resources/` so the packaged app renders Nerd Font symbols on any macOS machine without installing system fonts. `make build` and `make test` SHALL check that the verified symbol font is present and instruct the developer to run `make deps` when it is missing.

#### Scenario: App bundle includes symbol font

- **WHEN** a developer runs `make app` after `make deps`
- **THEN** `build/Tabghostty.app/Contents/Resources/SymbolsNerdFontMono-Regular.ttf` exists inside the signed bundle

#### Scenario: Missing symbol font before build or test

- **WHEN** a developer runs `make build` or `make test` before the symbol font has been fetched
- **THEN** the command exits non-zero and instructs the developer to run `make deps`
