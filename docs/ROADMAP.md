# Roadmap

## Done in 0.1

- Core engine, safety Guard, action log
- 14 scanners with explanations
- Privileged helper with allow-list and argument validation
- CLI and localhost web GUI
- `.deb`, polkit policy, desktop entry, CI

## Done in 0.2

- Package and application inventories (apt, npm, pnpm, pip, `.deb`, snap, Flatpak) with removal
- Application cache scanner; Select all / Deselect all in the GUI

## Done in 0.3

- Leftover app data scanner, reinstall list, ignore list, settings file
- Man page, shell completions, GUI accessibility pass
- Helper hardening (trusted binary check, clean environment), fuzz tests
- Release workflow (amd64 and arm64 `.deb` + tarballs, checksums, provenance)

## Next (0.4)

- Package lists for Cargo (`cargo install`), Go (`go install`), pipx and Homebrew.
- Applications installed as AppImage or unpacked into `/opt` (currently report-only under `admin`).
- Optional `apt purge` and `/var/lib/<service>` data for uninstalled server packages, as a separate explained step.
- A VM test matrix (old kernels, disabled snaps, `rc` packages, Docker leftovers) that runs `winnow clean` for each scanner and checks the result, in CI.
- More entries for the leftover app data table (send a pull request: see CONTRIBUTING.md).
- Interactive terminal picker (TUI) for `winnow clean`.
- Space-used overview (treemap) in the GUI.

## Later

- Native window with Wails reusing the existing HTTP API.
- Scheduled scan reminders (systemd user timer) that only *notify*, never delete.
- More scanners: Python virtualenvs and conda environments, Rust `target/` directories, old Android/Gradle wrappers, `/var/lib/apt/lists`, unused fonts and locales, old Snap/Flatpak app data.
- Per-item "explain more" links and translations of the rules database.
- `winnow undo` for the last Trash operation.
- Publish to a PPA / snap.

## Not planned

- Running as a root daemon, or deleting without a preview in the default mode.
- Telemetry of any kind.
