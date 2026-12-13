# Writing explanation rules

Every item in Winnow carries an explanation. They live in [`internal/explain/rules.json`](../internal/explain/rules.json), one object per rule key:

```json
"kernel.old": {
  "what": "Linux kernel {version}, an older kernel you are not running.",
  "why": "Ubuntu keeps previous kernels after upgrades as a fallback in case the new one fails to boot. ...",
  "if_removed": "Frees space in /boot and /usr/lib/modules. You still have two working kernels to boot from.",
  "undo": "Reinstall with: sudo apt install linux-image-{version}-generic (if still available in the archive)."
}
```

| Field | Answers |
|---|---|
| `what` | What is this thing? |
| `why` | Why is it on my system? Who created it? |
| `if_removed` | What changes, what could break, what is lost? |
| `undo` | Can I get it back, and how? Say "Not recoverable" when that is the truth. |

## Rules of thumb

- **Be specific.** "A cache" is useless; "the web cache of Firefox: saved copies of pages and images" is useful.
- **Be honest about loss.** If the data cannot be recreated (Docker volumes, large files, Trash), say so plainly in `if_removed` and `undo`.
- **Say what is *not* touched** when people usually worry about it ("Your bookmarks and passwords are stored elsewhere").
- Write for someone who is capable but not an expert. Avoid jargon without a clause explaining it.
- Keep each field to one to three sentences.

## Placeholders

`{name}` style placeholders are replaced by the scanner (`explain.Must("rule", "name", value, ...)`). Every placeholder used in a rule must be passed by the scanner that uses the rule; tests fail if any `{...}` is left in the output of a scanner.

## Adding a rule

1. Add the key to `rules.json` with all four fields.
2. Use it from a scanner with `explain.Must(key, ...)`.
3. Run `go test ./internal/explain/ ./internal/scanners/`. The explain tests check that every rule is complete; the scanner tests check that every produced item has a full, placeholder-free explanation.
