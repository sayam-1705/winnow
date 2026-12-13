# Winnow

**Know what you're removing.**

Winnow is a safe, explainable cleanup tool for Ubuntu. It finds the things that quietly eat your disk, tells you *what each one is, why it exists and what happens if you remove it*, previews the result, and only then cleans.

It is built for Ubuntu 26.04 LTS ("Resolute Raccoon") and also works on 24.04 LTS.

```
$ winnow scan
== Developer caches (devcache) - 2 items, 5.2 MiB
  devcache:62eaea0291  2.9 MiB  low  npm cache
  devcache:0af5e68354  2.4 MiB  low  pip cache

$ winnow explain devcache:62eaea0291
npm cache  (devcache:62eaea0291, 2.9 MiB)

What it is:    npm cache: the download and build cache of a developer tool.
Why it exists: npm saves every package tarball it downloads so repeated installs work offline and fast.
If removed:    The next build or install is slower because everything is downloaded or compiled again once.
How to undo:   Not needed; the tool rebuilds this cache automatically.
Risk:          low
Winnow will:   delete permanently: /home/you/.npm/_cacache
```

![The Winnow GUI: results grouped by category, Select all / Deselect all on each, an Explain panel and a Hide button on every item](docs/screenshots/gui.png)

> **Status: v0.3.** The privileged steps (`pkexec`, `apt-get remove`, `snap remove`, Docker, Flatpak) were tested by hand on Ubuntu 26.04, and everything else is covered by automated tests that run against a fake system root. Winnow deletes things, though: **use `winnow clean --dry-run` before every real run**, and try new versions in a VM first if you can. If you find an item that should not have been offered, please [open an issue](https://github.com/sayam-1705/winnow/issues/new/choose).

## What it cleans

| Scanner | Finds | Default risk |
|---|---|---|
| `temp` | Old files you own in `/tmp` and `/var/tmp` | low |
| `usercache` | Folders in `~/.cache` (browsers, thumbnails, apps) | low |
| `appcache` | Cache and log folders of VS Code, Slack, Discord, browsers and other Electron apps in `~/.config`, plus Flatpak (`~/.var/app/*/cache`) and Snap app caches. Your settings, logins and extensions are never touched | low |
| `leftovers` | Settings and data of known apps (VS Code, Chrome, Slack, Discord, Docker Desktop...) that you **uninstalled**. Only offered when Winnow can show the app is gone; goes to the Trash | medium |
| `trash` | Files already in your Trash | low |
| `apt` | Unneeded dependencies (autoremove), the `.deb` download cache, leftover configs of removed packages (`rc`) | low / medium |
| `kernels` | Old kernels (always keeps the running one **and** the newest installed one) | medium |
| `snap` | Disabled old snap revisions, the snapd download cache | low |
| `flatpak` | Unused Flatpak runtimes | low |
| `docker` | Stopped containers, dangling images, unused volumes, build cache | low / medium / **high** (volumes) |
| `logs` | systemd journal over a size limit, rotated logs in `/var/log`, crash reports, core dumps | low |
| `devcache` | npm, Yarn, pnpm, pip, Cargo, Go, Gradle, Maven, Playwright, Hugging Face caches | low / medium |
| `projects` *(deep)* | `node_modules` of projects you have not touched in months | low |
| `large` *(deep)* | Large files not modified for months | **high** (you decide) |
| `duplicates` *(deep)* | Byte-identical files; one copy is always kept | medium |
| `admin` | Manually installed software in `/opt`, `/var/backups`, big `/var/cache` folders. **Report only** | high |

*Deep* scanners walk your folders and are slow, so they only run with `--deep` or when named with `--only`.

## Packages and applications

Besides cleaning, Winnow lists what is installed so you can **uninstall things by selecting them**. These *inventory* lists show things you installed on purpose, so they never run unless you ask, **nothing is pre-selected**, and a plain `winnow clean` never touches them.

| List | Shows | Removed with |
|---|---|---|
| `app-deb` | Desktop applications and vendor tools installed as `.deb` (Docker, VS Code, MongoDB, Chrome, LibreOffice...). Packages from Ubuntu's own archive are included when they have a desktop launcher; vendor packages (Docker, Microsoft, MongoDB...) when you installed them yourself | `apt-get remove --auto-remove` |
| `app-snap` | Snap applications | `snap remove` |
| `app-flatpak` | Flatpak applications | `flatpak uninstall` |
| `pkg-apt` | Every APT package you installed manually | `apt-get remove` |
| `pkg-npm` / `pkg-pnpm` | Global npm and pnpm packages | `npm uninstall -g` / `pnpm remove -g` |
| `pkg-pip` | Python packages installed with `pip --user` | `pip uninstall` |

```bash
winnow apps                              # applications (.deb, snap, Flatpak)
winnow apps --filter docker              # narrow the list
winnow packages --only npm,pip           # package lists (short names are fine)
winnow clean --select app-deb:1a2b3c4d5e --dry-run   # preview, then drop --dry-run
winnow clean --all-in app-flatpak --dry-run          # every removable item of one list
```

How removal stays safe:

- **Preview shows everything that goes.** Uninstalling an application also removes the libraries only it needed (and uninstalling `mongodb-org` takes its server and tools with it). A real `apt-get -s` simulation runs first and the full list is printed as a warning before you confirm.
- **System packages are protected.** Essential and required packages, the desktop, kernels, the boot loader, snapd, `sudo`, `apt`, Python and Winnow itself are listed as *report only*. If a removal would *also* remove one of them, the whole request is refused.
- **Settings stay.** `remove` keeps your configuration in `/etc` and your home folder, so a reinstall picks up where you left off. Afterwards the `leftovers` scanner offers the app's data folders (for example `~/.config/Code`) as a separate, explained, medium-risk step.
- **You can get it back.** Every removal is recorded; `winnow log --reinstall` prints the commands that reinstall what you removed, including the packages that went with it.
- **npm and pnpm** are only removable when their global folder is yours (for example `~/.npm-global`). With a root-owned prefix such as `/usr/lib/node_modules` the item is report-only and the explanation shows the `sudo` command. `npm` and `corepack` themselves are never removed.
- **pip** uses `--break-system-packages` (needed by Ubuntu 24.04 and newer, pip 23.0.1+) but only ever for the `--user` packages it listed. Virtual environments and APT's `python3-*` packages are not included.
- **Snap** keeps an automatic snapshot of an app's data for a few days after removal.

## Why you can trust it

- **Explain everything.** Every item carries *what it is / why it exists / what breaks if removed / how to undo*, plus the exact action Winnow will take. The text lives in [`internal/explain/rules.json`](internal/explain/rules.json) and anyone can improve it.
- **Preview first.** `winnow clean` prints the plan, validates every item against the safety rules, and asks before doing anything. `--dry-run` never changes anything.
- **Risk tiers.** Only *low-risk* items are selected by default. Medium and high risk need `--max-risk` or an explicit `--select`. Report-only items can never be cleaned.
- **Trash, not delete.** Files in your home folder go to the freedesktop Trash unless they are regenerable caches or you pass `--permanent`.
- **A hard safety guard.** All deletions pass one gate that refuses `/etc`, `/usr`, `/boot`, `/var/lib/dpkg`, `~/.ssh`, `~/.gnupg`, `~/.config` and friends, top-level folders such as `~` or `/var`, symlink tricks, and mount points.
- **No `sudo winnow`.** Winnow runs as you. The few root-only steps go through `pkexec` to a tiny helper that accepts a fixed list of operations and **re-validates every argument itself**. It refuses to remove the running kernel, an enabled snap revision, an installed package, or a log that is not rotated.
- **A record of everything.** Real actions are appended to `~/.local/state/winnow/actions.jsonl`; see them with `winnow log`.

Details are in [docs/DESIGN.md](docs/DESIGN.md).

## Install

### From a release (recommended)

Download the `.deb` for your machine from the [Releases page](https://github.com/sayam-1705/winnow/releases) (`amd64` for most PCs, `arm64` for ARM), check it, and install it:

```bash
sha256sum -c --ignore-missing SHA256SUMS      # with SHA256SUMS from the same release
sudo apt install ./winnow_*_amd64.deb
winnow version
```

The release also has static tarballs (`winnow_<version>_linux_<arch>.tar.gz`). Installing from the `.deb` matters for one reason: Winnow only asks for administrator rights when it lives in a root-owned folder, so a copy in your Downloads can scan and clean your own files but cannot uninstall packages.

### From source

You need Go 1.27.5 or newer (`sudo apt install golang-go`, or `snap install go --classic` if the packaged version is older).

```bash
git clone https://github.com/sayam-1705/winnow
cd winnow
make check        # format check, vet, tests with the race detector
make deb          # builds dist/winnow_<version>_<arch>.deb
sudo apt install ./dist/winnow_*.deb
```

Or `sudo make install PREFIX=/usr` (binary, polkit policy, desktop entry, icon, man page, completions) and `sudo make uninstall PREFIX=/usr`. To try it without installing: `make build && ./dist/winnow scan`.

### Man page and completions

The `.deb` installs `man winnow` and completions for bash, zsh and fish. Otherwise: `winnow completion bash | sudo tee /etc/bash_completion.d/winnow` (or `zsh`, `fish`; run `winnow completion` for the exact commands).

## Usage

```bash
winnow list                       # what can be scanned
winnow scan                       # quick scanners, read-only
winnow scan --deep                # also large files, duplicates, node_modules
winnow scan --explain             # print the explanation of every item
winnow scan --json                # machine-readable
winnow explain apt:1a2b3c4d5e     # explain one item
winnow clean --dry-run            # show the plan, change nothing
winnow clean                      # plan, then ask [y/N]
winnow clean --max-risk medium    # also select medium-risk items
winnow clean --select id1,id2     # clean exactly these items
winnow clean --yes                # no prompt (scripts)
winnow apps                       # list applications you can uninstall
winnow packages                   # list apt/npm/pnpm/pip packages you can remove
winnow clean --all-in app-flatpak # select every removable item of one list
winnow log                        # what Winnow has done before
winnow log --reinstall            # commands that put removed packages/apps back
winnow ignore usercache:1a2b3c4d5e   # stop showing an item (--list, --remove <id>)
winnow config --init              # create ~/.config/winnow/config.toml
winnow gui                        # graphical interface in your browser
```

### Settings file

`winnow config --init` creates `~/.config/winnow/config.toml` with every option commented out: `max_risk`, `tmp_age`, `large_size`, `large_age`, `dup_min_size`, `node_modules_age`, `journal_keep`, `max_items`, `roots` and `exclude`. Command-line options always override it; a mistake is reported with its line number. `winnow config` shows what is in effect. Items you hide with `winnow ignore` (or the **Hide** button) are stored in `~/.config/winnow/ignore`, one id per line.

Tuning flags (work with `scan`, `clean`, `explain`, `gui`):

| Flag | Default | Meaning |
|---|---|---|
| `--only a,b` | all quick scanners | run only these scanners |
| `--deep` | off | include slow scanners |
| `--root dir[,dir]` | your home | folders for the deep scanners |
| `--exclude dir[,dir]` | none | folders to skip |
| `--tmp-age` | `7d` | age before `/tmp` entries are listed |
| `--large-size` / `--large-age` | `500M` / `90d` | thresholds for large old files |
| `--dup-min-size` | `1M` | smallest file the duplicate finder looks at |
| `--node-modules-age` | `90d` | idle time before `node_modules` is listed |
| `--journal-keep` | `200M` | journal size to keep when vacuuming |

Durations accept `d`, `w`, `y` (`7d`, `12w`, `1y`); sizes accept `K`, `M`, `G` (binary) and `kB`, `MB`, `GB` (decimal).

## The graphical interface

`winnow gui` starts a small server **on 127.0.0.1 only** and opens it in your browser (or find the address it prints). It shows the scanners as toggles, results grouped by category, an **Explain** button on every item, a live "selected size" bar, separate lists for **installed packages** and **installed applications**, per-category **Select all / Deselect all / Select recommended** buttons with a live "N selected" count (and a filter box, so "docker" + Select all picks only the Docker packages), **Hide** on every item (bring them back from **Hidden items**), **Preview** (dry run), **Clean selected**, and **History** with the commands to reinstall what you removed. It works with the keyboard alone (skip link, labelled dialogs, announced status) and respects reduced-motion and high-contrast settings.

It is a single embedded web page with no external requests. Security: a random per-run token, a `Host` check (against DNS rebinding), a custom header on every state-changing request (against cross-site requests), a strict Content-Security-Policy, and the server only ever executes items from *its own* last scan, looked up by id, never an action sent by the browser.

A packaged native window (Wails) is on the [roadmap](docs/ROADMAP.md); the web UI was chosen first because it needs no extra toolchain and is easy to test.

## Development

```
cmd/winnow/            entry point
internal/core/         data model, safety Guard, engine, action log
internal/scanners/     one file per area; scanners only look, never change
internal/explain/      the "explain this item" database (rules.json)
internal/priv/         privileged helper: allow-list + argument validation + pkexec client
internal/cli/          commands, shell completions (embedded), settings and ignore commands
internal/gui/          localhost server and embedded web UI
internal/testutil/     fake system root, fake command runner
packaging/             polkit policy, desktop entry, icon, man page, .deb and release builders
docs/                  design, roadmap, how to write explain rules
```

```bash
make check     # gofmt, go vet, go test -race
make test      # quick test run
make fuzz      # run the fuzz targets briefly (FUZZTIME=30s for longer)
```

Tests never touch your real system: scanners run against a temporary fake root with canned `apt`/`dpkg`/`snap`/`docker` output. Adding a scanner means implementing a two-method interface; see [CONTRIBUTING.md](CONTRIBUTING.md).

## Contributing and security

Contributions are welcome, especially better explanations (no Go needed) and more entries for the leftover-app-data table: see [CONTRIBUTING.md](CONTRIBUTING.md) and the [Code of Conduct](CODE_OF_CONDUCT.md). Report vulnerabilities privately as described in [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE)
