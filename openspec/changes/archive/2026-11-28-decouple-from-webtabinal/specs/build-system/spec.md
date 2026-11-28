# Spec Delta

## MODIFIED Requirements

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

### Requirement: Install command

The repository SHALL provide `make install`, which builds the app bundle, quits a running Tabghostty if there is one, and replaces `/Applications/Tabghostty.app` with the new bundle. It SHALL NOT stop the daemon or any session. After installing, it SHALL print the steps for restarting `tabghostty-daemon serve` so that the newly bundled daemon is used without affecting any running webtabinal daemon.

#### Scenario: Upgrade while running

- **WHEN** Tabghostty is running with open sessions and the developer runs `make install`
- **THEN** Tabghostty quits, `/Applications/Tabghostty.app` is replaced, the sessions keep running in the daemon, and the printed restart instructions target `tabghostty-daemon serve`

#### Scenario: First install

- **WHEN** `/Applications/Tabghostty.app` does not exist
- **THEN** `make install` copies the new bundle there
