# Spec Delta

## ADDED Requirements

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
