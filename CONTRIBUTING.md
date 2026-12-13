# Contributing to Winnow

Thanks for helping. Winnow deletes things, so the bar is *correct and explainable*, not *clever*.

## Ground rules

1. **Scanners only look.** A scanner returns `core.Item`s; it never modifies the system. Removal happens in the engine, through the safety Guard or the privileged helper.
2. **Every item must be explained.** An item without a complete explanation (what / why / if removed / undo) is a bug. The tests enforce this for every scanner.
3. **Never widen the safety rules to make a feature work.** If a feature needs `rm` on a new kind of path, add a narrow rule to `internal/core/safety.go` (and `internal/priv` for root), with a test that shows what stays forbidden.
4. **Prefer the official tool** (`apt`, `snap`, `docker`, `journalctl`) over deleting files by hand for system state.
5. **Report-only is a valid answer.** If it is not clearly safe to remove automatically, report it and let the user decide.

## Setup

```bash
git clone https://github.com/sayam-1705/winnow && cd winnow
make check
```

Go 1.27.5+ is required. There are no third-party dependencies.

## Adding a scanner

1. Create `internal/scanners/<name>.go` with a type implementing:

   ```go
   type Scanner interface {
       Info() core.Info
       Scan(ctx context.Context, env *core.Env) ([]core.Item, error)
   }
   ```

2. Use `env.Path("/var/log")` (not a hard-coded `/var/log`) and `env.Run.Run(...)` (not `os/exec`) so tests can fake them.
3. Build explanations with `explain.Must("your.rule", "name", value, ...)`, and add the rule to `internal/explain/rules.json` (see [docs/EXPLAIN_RULES.md](docs/EXPLAIN_RULES.md)).
4. Choose the action:
   - `ActionDeletePath` for files under your home folder or `/tmp` (goes through the Guard)
   - `ActionCommand` for unprivileged tools such as `docker`
   - `ActionPrivOp` for root work: add a named operation in `internal/core/types.go` and a **validator** for it in `internal/priv/priv.go`
   - `ActionReportOnly` when Winnow must not change it
5. Pick the risk honestly. If removing it can lose data that cannot be regenerated, it is **high**.
6. Register it in `scanners.All()` and add tests next to the others in `internal/scanners/scanners_test.go`: a happy path, what must *not* be listed, and an empty system.

## Tests

- Use `testutil.NewEnv(t)`: a temporary fake root with a home folder and a fake command runner (`fr.On("snap list --all", output)`).
- Test the **negative cases** that protect users (running kernel, active snap revision, current log files, recent files).
- `make race` must pass. CI runs `gofmt`, `go vet` and `go test -race`.

## Improving explanations

You do not need to write Go for this. Edit `internal/explain/rules.json`, keep the four fields (`what`, `why`, `if_removed`, `undo`) honest and specific, and run `go test ./internal/explain/`.

## Good first contributions

- **Explanations** (no Go needed): see above. Issues labelled `explain-rules` and `good first issue` are a good place to start.
- **More leftover app data**: add an entry to `AppDataTable` in `internal/core/appdata.go`. Rules: list every way the app can be installed (`Debs`, `Snaps`, `Flatpaks`, `Bins`, `Opt`) so Winnow never calls an installed app "gone"; list only folders that can be recreated by starting the app again or are clearly the user's to discard; never list anything with irreplaceable data (password stores, mail, game saves, chat history). Folders under `~/.config` need no extra code: `IsAppDataPath` reads the same table.
- **Package lists** for other tools, following `internal/scanners/packages.go`.
- **Docs and translations** of the rules database.

## Fuzz tests

Parsers and validators that handle untrusted text have fuzz targets. `go test` runs their seed cases; to fuzz for a while:

```bash
make fuzz FUZZTIME=30s
go test ./internal/core -run '^$' -fuzz=FuzzParseDpkgFull -fuzztime=30s   # one target
```

If fuzzing finds a failing input, Go saves it under `testdata/fuzz/`; commit it with your fix.

## Releasing (maintainer)

1. Add a `## X.Y.Z` section to `CHANGELOG.md` (the release notes come from it) and update the default `VERSION` in `Makefile` and `packaging/build-deb.sh` and the version in `packaging/winnow.1`.
2. `make check`, then merge to `main` and wait for CI.
3. `git tag -a vX.Y.Z -m "Winnow X.Y.Z" && git push origin vX.Y.Z`. The Release workflow builds and publishes everything.

## Reporting security problems

See [SECURITY.md](SECURITY.md).
