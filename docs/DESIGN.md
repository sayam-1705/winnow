# Winnow design

## Goals

1. Find everything on an Ubuntu system that can reasonably be cleaned up: packages, kernels, caches, logs, containers, temporary files, old project folders, large and duplicate files, and system leftovers.
2. **Explain** every item before it is touched.
3. Never surprise the user: preview first, risky things opt-in, a record of every action.
4. Be small and dependency-free: one static Go binary, no third-party modules.

## Data flow

```
 CLI / GUI
    │  1. Scan(ids, deep)            ┌────────────────────────────┐
    ├──────────────────────────────► │ Engine                     │
    │                                │  runs scanners concurrently│
    │  ◄── []ScanResult (Items) ──── │  (panics/errors contained) │
    │                                └────────────┬───────────────┘
    │  2. Execute(items, dry-run?)                │
    ├────────────────────────────────────────────►│
    │                                             ├─ ActionDeletePath ──► Guard ──► Trash or delete
    │                                             ├─ ActionCommand ─────► Runner (docker, flatpak)
    │                                             ├─ ActionPrivOp ──────► priv.Client ─► pkexec ─► helper
    │                                             └─ ActionReportOnly ──► skipped
    │  ◄── []Outcome ───────────────────────────  └─ action log (real runs only)
```

### Item

An `Item` is a self-contained description: id, title, path, size, **risk**, **explanation**, the exact **action**, and extra detail lines. IDs are stable (`scanner:` + 10 hex digits derived from what the item *is*), so an id from `winnow scan` can be passed to `winnow explain` and `winnow clean --select`.

### Scanners

A scanner implements `Info()` and `Scan(ctx, env)`. It receives an `Env` containing a configurable root (`/` in production, a temporary folder in tests), the home folder, the running kernel, a clock, a `Runner` for external commands and the thresholds. Because everything goes through `Env`, every scanner is unit-tested against a fake system with canned command output.

| Scanner | Mechanism |
|---|---|
| temp, usercache, trash, devcache | directory walks and sizes |
| apt | `apt-get -s autoremove` (simulation), `/var/cache/apt/archives`, `dpkg-query` for packages in state `rc` |
| kernels | `dpkg-query`, grouped by version; keeps the running version and the newest installed |
| snap | `snap list --all`, entries with note `disabled` |
| flatpak | `flatpak uninstall --unused --assumeno` (prints, then declines) |
| docker | `docker ps/images/volume ls/system df` with `--format` |
| logs | `journalctl --disk-usage`, rotated files in `/var/log`, `/var/crash`, coredumps |
| projects, large, duplicates | bounded walks of the scan roots; duplicates group by size, then a 64 KiB hash, then a full SHA-256, and ignore hard links |
| admin | report only: unpackaged `/opt`, `/var/backups`, big `/var/cache` |

### Inventory scanners

Cleanup scanners find things that are safe to discard. *Inventory* scanners (`core.Info.Inventory`: `pkg-*` and `app-*`) list things the user installed on purpose. The engine never runs them unless they are named, nothing in them is pre-selected, and `winnow clean` only removes their items through `--select` or `--all-in`. `app-deb` decides what is an application by combining three facts: a visible `.desktop` launcher (owner found with `dpkg-query -S`), the package's `Maintainer` (anything not from Ubuntu or Debian is a vendor package), and whether it was installed manually (`apt-mark showmanual`).

## Risk model

| Risk | Meaning | Selected by default |
|---|---|---|
| low | regenerable or clearly disposable | yes |
| medium | probably safe but has a visible side effect (kernels, autoremove, stopped containers, duplicates) | no |
| high | may hold data that cannot be recreated (Docker volumes, large files, system folders) | no |
| report | Winnow will not change it | never |

## Security model

### The Guard (`internal/core/safety.go`)

Every filesystem removal goes through `Guard.Remove`. It refuses:

- paths outside the configured root, and relative paths;
- anything *inside* a protected tree: `/boot /etc /usr /bin /sbin /lib* /snap /dev /proc /sys /var/lib/{dpkg,apt,docker,snapd/snaps}`, and in the home folder `.ssh .gnupg .config .mozilla .thunderbird .password-store .aws .kube` and the keyrings. The one exception is a short list of well-known cache folder names (`Cache`, `Code Cache`, `GPUCache`, `CachedData`, `CachedExtensionVSIXs`, `CacheStorage`, `logs`...) *below an application folder in `~/.config`* (`core.IsConfigCachePath`), so VS Code or Slack caches can be cleaned while `User`, `Local Storage`, `Cookies` and `Login Data` stay protected;
- the *containers themselves*: `/`, `/home`, `/var`, `/tmp`, `~`, `~/.cache`, `~/Documents`, `~/Downloads`...; you can empty them but never remove them;
- paths whose parent resolves through a symlink to somewhere else, so a link cannot redirect a delete;
- mount points and directories that contain another filesystem;
- anything outside an explicit allow-list: `/tmp`, `/var/tmp`, `/var/log`, `/var/cache`, `/var/crash`, coredumps, snapd cache, the home folder, and folders the user passed with `--root`.

Symlinks are removed as links, never followed. Read-only trees (Go's module cache) are made writable before removal. User files go to the freedesktop Trash with a correct `.trashinfo`; if the Trash is on another filesystem the item is refused rather than copied.

### The privileged helper (`internal/priv`)

Winnow never runs as root. For the few root-only operations it calls `pkexec winnow helper <op> <args...>`. The helper:

1. must be root (it refuses otherwise);
2. knows only a fixed list of operations: `apt-autoremove`, `apt-clean`, `dpkg-purge-rc`, `kernel-remove`, `journal-vacuum-size`, `snap-remove-rev`, `delete-system-path`, `apt-remove`, `apt-uninstall`, `snap-remove-app`;
3. validates arguments **independently of the caller** and also re-checks live system state: the package must really be in state `rc`; a kernel package must be versioned and **not the running kernel**; a snap revision must be listed as `disabled`; a path must be a rotated log, crash report, coredump or snapd cache file under the Guard; for `apt-remove` and `apt-uninstall` every package must be installed and not protected (`core.ProtectedReason`), an `apt-get -s` simulation must show that nothing protected and no part of the running kernel would be removed as a side effect, and the other packages that would go are returned as a note for the preview; for `snap-remove-app` the snap must be installed and not a base, runtime, kernel, gadget or snapd;
4. builds the command itself and passes arguments as an argv list, never through a shell.

The same validation also runs unprivileged before pkexec is called, and during dry runs, so problems show up in the preview.

### The GUI server (`internal/gui`)

Loopback only; per-run random token delivered by URL and swapped for a `HttpOnly; SameSite=Strict` cookie; `Host` allow-list; `X-Winnow: 1` required on POST; strict CSP (`default-src 'self'`, no inline script or style); 1 MiB body limit; one scan/clean at a time. Clean requests carry only item ids, which are looked up in the server's own last scan. The page builds its DOM with text nodes only.

### Hardening of the privileged path (0.3)

- `Client.Do` refuses to start `pkexec` unless the running executable and every folder above it are owned by root and not writable by group or others (`TrustedBinary`). A copy in `~/Downloads` or `./dist` can still scan and clean your own files, but can never be elevated. Installing from the `.deb` or `sudo make install` satisfies the check.
- `priv.Execute` resolves tools only from `/usr/sbin:/usr/bin:/sbin:/bin` by bare name and runs them with an environment built from scratch (`PATH`, `LC_ALL=C`, `HOME=/root` and the operation's own variables), so nothing the caller exported can change what root runs.
- Argument validators, the config parser and the parsers of command output have fuzz targets that assert the invariants (a validator never accepts a protected package, the Guard never allows a path below a protected tree, the parsers never panic).

### Leftover app data and the Guard

`~/.config` is a protected tree. Two narrow exceptions exist: known cache folder names below an application folder (`IsConfigCachePath`, used by `appcache`), and the exact folders of `AppDataTable` (`IsAppDataPath`). The second one is **opt-in per action**: only an `Action` with `AppData: true` (set by the `leftovers` scanner after it proved the app is gone) is checked with `Guard.CheckAppData`; every other action, including a cleanup of an application that is still installed, treats those folders as protected.

### Reinstall list

Removals of packages and applications cannot be undone by Winnow, so the log keeps the structured `Action` and what the removal also removed. `core.ReinstallCommand` derives the restoring command from that action (never from free text), validates every token, and `ReinstallPlan` merges them (one `apt install` line, sorted) for `winnow log --reinstall` and the GUI.

### Settings and the ignore list

`~/.config/winnow/config.toml` is a small TOML subset (strings, integers, one-line string arrays, comments) parsed by `core.LoadFileSettings`; unknown keys, duplicates and bad values are errors with a line number so a typo never silently changes behaviour. File values are the defaults of the command-line flags, so flags always win. The ignore list (`~/.config/winnow/ignore`) holds item ids (`scanner:10 hex digits`); hand-edited lines that are not valid ids are dropped, and the GUI can only hide ids from its own last scan.

## Decisions

- **Go, standard library only.** One static binary, easy `.deb`, trivial to audit.
- **Local web UI instead of Wails for v0.1.** Wails needs Node, webkit2gtk development packages and per-distro build care; a loopback server is dependency-free, testable with `httptest`, and works over SSH port-forwarding. The UI is isolated behind `internal/gui`, so a Wails shell can reuse the same API later.
- **`apt-get -s`, `dpkg-query`, `snap list` instead of parsing databases.** Slower but resilient to format changes and honest about what the real tool would do.
- **Scanners return actions, they do not run them.** It keeps scanning side-effect free, makes dry runs exact and lets one engine enforce safety.
- **Everything is explainable data.** Explanations are JSON, not code, so contributors can improve them without touching Go.

## Known limitations

- Privileged operations and the Docker/Flatpak integrations have been verified against faked command output, not a live Ubuntu 26.04 system. The Flatpak table parser is best-effort.
- `snap list --all` and `dpkg-query` output formats are assumed stable (they are, historically).
- Third-party detection uses the `Maintainer` field; a few Ubuntu-built packages with a personal maintainer name can look third-party, but system packages are always protected regardless.
- Uninstalling leaves your settings and data folders (`~/.config/<app>`, `/var/lib/<service>`) in place; Winnow does not purge them.
- Sizes for Docker volumes and leftover package configs are shown as "unknown".
- The duplicate finder reads whole files; on huge trees use `--root` and `--dup-min-size`.
- Linux only (uses `ioctl`/`syscall`), by design.
