# Security policy

Winnow deletes files and runs a small privileged helper, so security reports are welcome and taken seriously.

## Supported versions

Only the latest release receives security fixes.

## Reporting

Please **do not open a public issue** for a vulnerability. Use either:

1. GitHub's private vulnerability reporting: the repository's **Security** tab, then **Report a vulnerability**; or
2. email **sayam2022mondal@gmail.com** with the subject `Winnow security`.

Include what you did, what you expected, what happened, your Winnow version (`winnow version`) and your Ubuntu version. A proof of concept that only uses a throwaway folder or VM is ideal.

What to expect: an acknowledgement within 7 days, a fix or a clear plan within 30 days for confirmed problems, and credit in the release notes if you want it. Please give us that time before disclosing publicly.

## What counts

- Any way to make Winnow delete something the safety Guard should refuse (protected paths, symlink or mount tricks).
- Any way to make `winnow helper` run an operation or arguments outside its allow-list.
- Any way to make `pkexec` run a Winnow binary that an unprivileged user can modify.
- Any way for a web page or another local user to drive the GUI server (token, `Host` or header checks bypassed).
- Any way to make a scanner propose removing the running kernel, an active snap revision or an installed system package.
- Any way to put text into the explanation, log or GUI that the interface would execute rather than display.

## Design summary

See [docs/DESIGN.md](docs/DESIGN.md), section "Security model". In short:

- Winnow runs unprivileged. Root work is a fixed list of operations in `internal/priv`, started through `pkexec`, and each operation validates its arguments independently of the caller.
- Before asking for administrator rights, Winnow checks that its own executable and every folder above it are owned by root and not writable by others, so a user-writable copy can never be elevated. Install from the `.deb` (or `sudo make install`) for this to hold.
- The helper runs tools by absolute name from fixed folders with a minimal, fixed environment.
- Package removals are simulated first; anything that would also remove a protected system package is refused.
- The GUI listens on loopback only and requires a per-run token, an allowed `Host` header and a custom header on every change.
- The argument validators and the parsers of command output are fuzz-tested (`make fuzz`).
