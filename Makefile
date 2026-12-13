.PHONY: build test race vet fmt fmt-check check fuzz run gui deb install uninstall clean

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.3.0)
PREFIX  ?= /usr/local
BINDIR  ?= $(PREFIX)/bin
DESTDIR ?=
GO      ?= go
LDFLAGS := -s -w -X main.version=$(VERSION)

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o dist/winnow ./cmd/winnow

test:
	$(GO) test ./...

race:
	$(GO) test -race -count=1 ./...

vet:
	$(GO) vet ./...

fmt:
	gofmt -w cmd internal

fmt-check:
	@out=$$(gofmt -l cmd internal); if [ -n "$$out" ]; then echo "gofmt needed for:"; echo "$$out"; exit 1; fi

# Everything CI runs.
check: fmt-check vet race

run: build
	./dist/winnow scan

gui: build
	./dist/winnow gui

deb:
	VERSION=$(VERSION) ./packaging/build-deb.sh

# Install under $(PREFIX) (default /usr/local). Use PREFIX=/usr for a system-wide install.
install: build
	install -Dm755 dist/winnow $(DESTDIR)$(BINDIR)/winnow
	sed 's|@BINPATH@|$(BINDIR)/winnow|' packaging/io.github.sayam-1705.winnow.policy.in > dist/io.github.sayam-1705.winnow.policy
	install -Dm644 dist/io.github.sayam-1705.winnow.policy $(DESTDIR)$(PREFIX)/share/polkit-1/actions/io.github.sayam-1705.winnow.policy
	sed 's|@BINPATH@|$(BINDIR)/winnow|' packaging/winnow.desktop.in > dist/winnow.desktop
	install -Dm644 dist/winnow.desktop $(DESTDIR)$(PREFIX)/share/applications/winnow.desktop
	install -Dm644 packaging/winnow.svg $(DESTDIR)$(PREFIX)/share/icons/hicolor/scalable/apps/winnow.svg
	install -Dm644 packaging/winnow.1 $(DESTDIR)$(PREFIX)/share/man/man1/winnow.1
	install -Dm644 internal/cli/completions/winnow.bash $(DESTDIR)$(PREFIX)/share/bash-completion/completions/winnow
	install -Dm644 internal/cli/completions/winnow.zsh $(DESTDIR)$(PREFIX)/share/zsh/site-functions/_winnow
	install -Dm644 internal/cli/completions/winnow.fish $(DESTDIR)$(PREFIX)/share/fish/vendor_completions.d/winnow.fish

uninstall:
	rm -f $(DESTDIR)$(BINDIR)/winnow
	rm -f $(DESTDIR)$(PREFIX)/share/polkit-1/actions/io.github.sayam-1705.winnow.policy
	rm -f $(DESTDIR)$(PREFIX)/share/applications/winnow.desktop
	rm -f $(DESTDIR)$(PREFIX)/share/icons/hicolor/scalable/apps/winnow.svg
	rm -f $(DESTDIR)$(PREFIX)/share/man/man1/winnow.1
	rm -f $(DESTDIR)$(PREFIX)/share/bash-completion/completions/winnow
	rm -f $(DESTDIR)$(PREFIX)/share/zsh/site-functions/_winnow
	rm -f $(DESTDIR)$(PREFIX)/share/fish/vendor_completions.d/winnow.fish

# Run the fuzz targets briefly (FUZZTIME=30s each). Needs Go 1.27.5+.
FUZZTIME ?= 15s
fuzz:
	@for t in core:FuzzParseDpkgFull core:FuzzParseSnapApps core:FuzzKernelParsing core:FuzzParseSizeAndDuration core:FuzzGuardCheck core:FuzzParseConfig priv:FuzzValidate scanners:FuzzNpmScanner scanners:FuzzPnpmScanner scanners:FuzzPipScanner scanners:FuzzFlatpakAppsScanner scanners:FuzzSnapAppsScanner scanners:FuzzLeftoversPaths; do \
	  pkg=$${t%%:*}; name=$${t##*:}; echo "== $$pkg $$name"; \
	  $(GO) test ./internal/$$pkg -run '^$$' -fuzz="^$$name$$" -fuzztime=$(FUZZTIME) || exit 1; \
	done

clean:
	rm -rf dist
