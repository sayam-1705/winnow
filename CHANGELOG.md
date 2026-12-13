# Changelog

## 0.3.0

First release meant for public use. Privileged steps (`pkexec`, `apt-get remove`, `snap remove`, Docker, Flatpak) were tested by hand on a real Ubuntu 26.04 machine before this release.

- **Leftover app data**: new `leftovers` scanner finds settings and data folders of known apps (VS Code, Chrome, Chromium, Brave, Edge, Slack, Discord, Spotify, Zoom, Postman, Obsidian, VLC, GIMP, LibreOffice, Telegram, MongoDB Compass, DBeaver, Docker Desktop) after they were uninstalled. It only offers an app when it can show it is gone (no APT package, snap, Flatpak, program file or `/opt` folder), refuses to guess if a package list cannot be read, goes to the Trash, and is never pre-selected. Docker Desktop only ever offers `~/.docker/desktop`, never your Docker credentials.
- **Reinstall list**: every removal of a package or application is recorded with what it also removed. `winnow log --reinstall [--since 30d]` prints the commands that put it back; the same list appears after a clean and in the GUI History.
- **Ignore list**: `winnow ignore <id>`, `--list`, `--remove`; a **Hide** button on every item in the GUI and a **Hidden items** dialog. Hidden items never show up in scans or cleanups.
- **Settings file**: `~/.config/winnow/config.toml` (`winnow config`, `winnow config --init`) for thresholds, excluded and root folders and the default `--max-risk`. Mistakes are reported with the line number; command-line options always win.
- **Shell completions** for bash, zsh and fish (`winnow completion <shell>`, installed by the `.deb`) and a **man page**.
- **GUI accessibility**: skip link, labelled dialogs, announced status and selection count, `aria-expanded` on Explain, focus restored after hiding or cleaning, visible focus, reduced-motion and forced-colors support.
- **Friendlier errors** when another package manager holds the apt/dpkg lock ("another package manager is running... nothing was changed") or dpkg was interrupted.
- **Security hardening**: `pkexec` is only started for a Winnow executable that is root-owned in a root-owned folder tree; the helper runs tools by absolute path with a fixed environment; fuzz tests for the helper's validators, the config parser and the parsers of `dpkg`, `snap` and `pip`/`npm`/`pnpm` output (`make fuzz`). Fixed number overflows in size and duration parsing found while fuzzing.
- **Releases**: tagging `vX.Y.Z` builds amd64 and arm64 `.deb` packages and tarballs with `SHA256SUMS` and build provenance; CI adds fuzzing, `shellcheck`, `govulncheck` and CodeQL.
- The `.deb` now lists a real maintainer contact and ships the man page, completions and changelog.

## 0.2.0

- **Installed packages**: list and remove APT, npm, pnpm and pip packages (`winnow packages`, GUI "Installed packages").
- **Installed applications**: list and uninstall `.deb`, snap and Flatpak applications, including vendor packages such as Docker, VS Code and MongoDB (`winnow apps`, GUI "Installed applications"). Uninstalling also removes dependencies only the app needed; the full list is shown before anything is confirmed.
- **App data caches**: new `appcache` scanner for VS Code, Slack, Discord, browsers and other Electron apps in `~/.config`, plus Flatpak and Snap app caches. `~/.config` stays protected except for known cache folder names.
- **Select all / Deselect all / Select recommended** in every GUI category, with a live selected count and a filter box.
- CLI: `winnow packages`, `winnow apps`, `clean --all-in <list>`; package and app lists are never cleaned in bulk.
- Safety: new privileged operations `apt-remove`, `apt-uninstall`, `snap-remove-app`, each validated independently with a simulated removal; protected system packages are report-only and refused even as a side effect.
- Fixed: actions that list folders only in `Paths` failed on an empty `Path`; the action description showed a stray comma.

## 0.1.0

First release.

- 14 scanners: temp files, user caches, Trash, APT (autoremove, cache, leftover configs), old kernels, snap, Flatpak, Docker, logs and crash reports, developer caches, old `node_modules`, large old files, duplicates, and report-only system files.
- "Explain this item" for every item, from an editable rules database.
- Safety Guard for all deletions; Trash by default for user files; action log.
- Privileged helper started through `pkexec` with a fixed allow-list and independent argument validation.
- CLI: `scan`, `clean` (preview, confirm), `explain`, `list`, `log`, `gui`.
- Localhost web GUI embedded in the binary.
- `.deb` packaging, polkit policy, desktop entry.
