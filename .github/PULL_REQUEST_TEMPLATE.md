## What does this change?

<!-- One or two sentences. Link the issue it fixes, if any. -->

## Checklist

- [ ] `make check` passes (gofmt, vet, tests with the race detector)
- [ ] New behaviour has tests, including what must **not** be listed or removed
- [ ] Every new item has a complete explanation (what / why / if removed / undo)
- [ ] I did not widen the safety Guard or the privileged helper, or I explained why and added tests for what stays forbidden
- [ ] User-visible changes are in `CHANGELOG.md`
- [ ] I tested anything privileged (apt, snap, Docker, pkexec) on a real Ubuntu machine or VM, or said that I could not

## How I tested it

<!-- Ubuntu version, commands run, what you saw. -->
