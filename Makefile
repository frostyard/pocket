.PHONY: verify verify-static verify-template check ci fmt lint lint-version-check test race cross tidy corrections-base build run app dev install uninstall linux-only refresh-desktop snapshot live nsgo-test nsgo-live nsgo-pictures

GOCMD ?= go

# Pocket builds without CGO everywhere: NSGo loads GTK, the terminal's
# libghostty-vt and the platform's libraries at run time with purego.
CGO_ENABLED = 0

# Pinned golangci-lint release, read from mise.toml, the single source of
# every tool pin: `mise install` provisions it locally and CI installs it with
# jdx/mise-action, verified against mise.lock. Compared with `golangci-lint
# version --short`, which prints the bare "MAJOR.MINOR.PATCH".
GOLANGCI_LINT_VERSION := $(strip $(shell sed -n 's/^golangci-lint = "\(.*\)"/\1/p' mise.toml))
# The Go release from go.mod's go line, the only Go pin. golangci-lint must be
# built with a Go of at least this language version (MAJOR.MINOR).
GO_VERSION := $(strip $(shell sed -n 's/^go \(.*\)/\1/p' go.mod))
GO_LANGUAGE := $(shell echo "$(GO_VERSION)" | cut -d. -f1,2)
# The major version of the Node on PATH (mise.toml pins it): the template gate
# runs on it.
NODE_MAJOR := $(shell node -p "process.versions.node.split('.')[0]" 2>/dev/null)

# The GOOS/GOARCH pairs Pocket builds for. make cross builds and vets each
# pair; make ci runs make cross, so CI's verify job checks every pair.
CROSS_TARGETS ?= linux/amd64 linux/arm64 windows/amd64 windows/arm64 darwin/amd64 darwin/arm64

# The app (docs/adr/0013-make-the-nsgo-client-the-only-client.md): a module
# of its own on NSGo, as frostmail's is; the root module holds the server's
# client, the settings and GitHub, and requires no UI.
NSGO_DIR := cmd/pocket-nsgo
# The pairs the app builds for: NSGo's desktops.
NSGO_TARGETS ?= linux/amd64 linux/arm64 windows/amd64 windows/arm64 darwin/amd64 darwin/arm64
# NSGo's name for this machine's Linux target (linux_x64, linux_arm64).
NSGO_ARCH := $(subst amd64,x64,$(shell $(GOCMD) env GOARCH))

# Where make install puts Pocket, on Linux: the app in PREFIX/lib/pocket, its
# command in PREFIX/bin, its desktop entry and icon in the user's data
# folder. The entry and the icon are named after the app's identifier
# (nsgo.yaml's id), which is the app ID of Pocket's window.
PREFIX ?= $(HOME)/.local
DATA_HOME := $(if $(XDG_DATA_HOME),$(XDG_DATA_HOME),$(HOME)/.local/share)
APP_ID := $(strip $(shell sed -n 's/^id: //p' $(NSGO_DIR)/nsgo.yaml))
APP_VERSION := $(strip $(shell sed -n 's/^version: //p' $(NSGO_DIR)/nsgo.yaml))
INSTALL_APP = $(PREFIX)/lib/pocket
INSTALL_BIN = $(PREFIX)/bin/pocket
INSTALL_ENTRY = $(DATA_HOME)/applications/$(APP_ID).desktop
INSTALL_ICONS = $(DATA_HOME)/icons/hicolor
# What make install packages for this machine: NSGo's package folder, the
# executable Pocket with the terminal's libghostty-vt.so beside it.
APP_OUT = build/nsgo-install/Pocket-$(APP_VERSION)-linux_$(NSGO_ARCH)
# The files of the package make install copies, and make uninstall removes.
APP_FILES = Pocket libghostty-vt.so THIRD_PARTY_NOTICES.txt

# The tests need no display: nsgotest drives the window headless.
# Unsetting DISPLAY and WAYLAND_DISPLAY proves it on a desktop too.
HEADLESS = env -u DISPLAY -u WAYLAND_DISPLAY

# The Go files gofmt checks: all but those NSGo's tools generate in .nsgo
# folders, and the worktrees of agents.
GO_FILES = find . \( -name .nsgo -o -name .git -o -name .claude -o -name build \) -prune -o -name '*.go' -print

fmt:
	$(GO_FILES) | xargs gofmt -s -w

tidy:
	$(GOCMD) mod tidy
	cd $(NSGO_DIR) && $(GOCMD) mod tidy

test:
	$(HEADLESS) CGO_ENABLED=$(CGO_ENABLED) $(GOCMD) test ./...
	$(MAKE) --no-print-directory nsgo-test

# The race detector needs CGO and a C compiler.
race:
	$(HEADLESS) CGO_ENABLED=1 $(GOCMD) test -race -short ./...
	cd $(NSGO_DIR) && $(HEADLESS) CGO_ENABLED=1 $(GOCMD) test -race -short ./...

# Build and vet every package, tests included, for each target.
cross:
	@for target in $(CROSS_TARGETS); do \
		goos=$${target%/*}; goarch=$${target#*/}; \
		echo "==> cross: $$goos/$$goarch"; \
		GOOS=$$goos GOARCH=$$goarch CGO_ENABLED=0 $(GOCMD) build ./... || exit 1; \
		GOOS=$$goos GOARCH=$$goarch CGO_ENABLED=0 $(GOCMD) vet ./... || exit 1; \
	done
	@for target in $(NSGO_TARGETS); do \
		goos=$${target%/*}; goarch=$${target#*/}; \
		echo "==> cross (NSGo client): $$goos/$$goarch"; \
		(cd $(NSGO_DIR) && GOOS=$$goos GOARCH=$$goarch CGO_ENABLED=0 $(GOCMD) build ./... && \
			GOOS=$$goos GOARCH=$$goarch CGO_ENABLED=0 $(GOCMD) vet ./...) || exit 1; \
	done

# Lint (fails when the mise.toml pin is missing or the installed release
# differs), as the host and as macOS and Windows, which Pocket ships to.
lint:
	$(MAKE) --no-print-directory lint-version-check
	CGO_ENABLED=$(CGO_ENABLED) golangci-lint run
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=$(CGO_ENABLED) golangci-lint run
	GOOS=windows GOARCH=amd64 CGO_ENABLED=$(CGO_ENABLED) golangci-lint run
	cd $(NSGO_DIR) && CGO_ENABLED=$(CGO_ENABLED) golangci-lint run --config $(CURDIR)/.golangci.yml
	cd $(NSGO_DIR) && GOOS=darwin GOARCH=arm64 CGO_ENABLED=$(CGO_ENABLED) golangci-lint run --config $(CURDIR)/.golangci.yml
	cd $(NSGO_DIR) && GOOS=windows GOARCH=amd64 CGO_ENABLED=$(CGO_ENABLED) golangci-lint run --config $(CURDIR)/.golangci.yml

# Fail unless the installed golangci-lint is the mise.toml pin and was built
# with a Go no older than go.mod's go line
lint-version-check:
	@test -n "$(GOLANGCI_LINT_VERSION)" || { echo "mise.toml pins no golangci-lint"; exit 1; }
	@installed="$$(golangci-lint version --short 2>/dev/null)" || { \
		echo "golangci-lint $(GOLANGCI_LINT_VERSION) is required (not installed; run: mise install)"; exit 1; }; \
	if [ "$$installed" != "$(GOLANGCI_LINT_VERSION)" ]; then \
		echo "expected golangci-lint $(GOLANGCI_LINT_VERSION), found $$installed (run: mise install)"; \
		exit 1; \
	fi; \
	built="$$(golangci-lint version 2>/dev/null | sed -n 's/.*built with go\([0-9]*\.[0-9]*\).*/\1/p')"; \
	if [ -n "$$built" ] && [ "$$(printf '%s\n%s\n' "$(GO_LANGUAGE)" "$$built" | sort -V | head -1)" != "$(GO_LANGUAGE)" ]; then \
		echo "golangci-lint $(GOLANGCI_LINT_VERSION) was built with go$$built, older than go.mod's go$(GO_LANGUAGE): bump golangci-lint first"; \
		exit 1; \
	fi

# Check the agent surfaces, docs index, risk paths, corrections and vendored
# copies (needs Node.js 22 or later, from mise.toml)
verify-template:
	@if ! command -v node >/dev/null 2>&1; then echo "FAIL: make verify requires Node.js 22 or later and make; run: mise install"; exit 1; fi
	@if [ "$(NODE_MAJOR)" = "" ] || [ "$(NODE_MAJOR)" -lt 22 ]; then echo "FAIL: make verify requires Node.js 22 or later and make (found: $$(node --version 2>/dev/null || echo missing)); run: mise install"; exit 1; fi
	node scripts/check-template.mjs
	node --test test/*.test.mjs

# The non-mutating static checks: tidy diff, vet, gofmt, the pinned lint and
# the template gate
verify-static:
	@echo "==> verify: go.mod is tidy"
	$(GOCMD) mod tidy -diff
	cd $(NSGO_DIR) && $(GOCMD) mod tidy -diff
	@echo "==> verify: go vet"
	CGO_ENABLED=$(CGO_ENABLED) $(GOCMD) vet ./...
	cd $(NSGO_DIR) && CGO_ENABLED=$(CGO_ENABLED) $(GOCMD) vet ./...
	@echo "==> verify: gofmt"
	test -z "$$($(GO_FILES) | xargs gofmt -s -l)"
	@echo "==> verify: lint"
	$(MAKE) --no-print-directory lint
	@echo "==> verify: template, docs index, risk paths, corrections, vendored copies"
	$(MAKE) --no-print-directory verify-template

# The credential-free gate that leaves git status unchanged: verify-static,
# then every test. The live tests skip unless their servers are set.
verify: verify-static
	@echo "==> verify: tests"
	$(MAKE) --no-print-directory test

# Developer gate: format, then verify
check: fmt verify

# What CI's verify job runs, in fail-fast order: verify, the corrections
# check against BASE when it is set (make ci BASE=origin/main), the race
# detector and the cross-build of every target.
ci: verify
	$(MAKE) --no-print-directory corrections-base
	@echo "==> ci: race detector"
	$(MAKE) --no-print-directory race
	@echo "==> ci: cross-build"
	$(MAKE) --no-print-directory cross
	@echo "==> ci passed"

# .memory/corrections/ is checked against BASE (no record removed or renamed,
# only an empty promoted_to filled, no old corrections file). A BASE that does not
# resolve to a commit is an error, never a silent pass.
corrections-base:
	@if [ -z "$(BASE)" ]; then exit 0; fi; \
	if ! git rev-parse --verify --quiet "$(BASE)^{commit}" >/dev/null; then \
		echo "FAIL: BASE $(BASE) does not resolve to a commit (fetch it first)"; \
		exit 1; \
	fi; \
	node scripts/check-corrections.mjs --base "$(BASE)"

# Build the app's executable for this machine into build/pocket, with the
# app's identity from nsgo.yaml (the terminal's library is not beside it:
# make run and make app bring it).
build:
	scripts/build-nsgo-native.sh build/pocket

# Start the app with NSGo's dev tool, which brings the terminal's library and
# the app's identity.
run:
	cd $(NSGO_DIR) && $(GOCMD) tool nsgo dev

# The app as people install it, for this machine, with its installers:
# NSGo's packages in build/nsgo.
app:
	cd $(NSGO_DIR) && $(GOCMD) tool nsgo build -output $(CURDIR)/build/nsgo

# A development build: make run.
dev: run

# Fail unless this is Linux, where make install and make uninstall work.
linux-only:
	@[ "$$(uname -s)" = Linux ] || { echo "make install and make uninstall are for Linux (found $$(uname -s)); on macOS, make app builds Pocket.app"; exit 1; }
	@test -n "$(APP_ID)" || { echo "$(NSGO_DIR)/nsgo.yaml names no id"; exit 1; }
	@test -n "$(PREFIX)" && test -n "$(HOME)" || { echo "PREFIX and HOME must be set"; exit 1; }

# Install the app for this user, on Linux: NSGo's package for this machine
# (the executable Pocket with the terminal's library beside it) in
# INSTALL_APP, a link to it in PREFIX/bin, its icon in the hicolor theme, and
# a desktop entry. StartupWMClass is the identifier, the app ID of Pocket's
# window.
install: linux-only
	cd $(NSGO_DIR) && $(GOCMD) tool nsgo build -installers=false -target linux_$(NSGO_ARCH) -output $(CURDIR)/build/nsgo-install
	@test -x $(APP_OUT)/Pocket || { echo "nsgo build left no $(APP_OUT)/Pocket"; exit 1; }
	@if [ -e "$(INSTALL_BIN)" ] && [ ! -L "$(INSTALL_BIN)" ]; then echo "$(INSTALL_BIN) is not make install's link: move it away first"; exit 1; fi
	@mkdir -p "$(INSTALL_APP)" "$(dir $(INSTALL_BIN))" "$(dir $(INSTALL_ENTRY))"
	@for f in $(APP_FILES); do \
		cp -p "$(APP_OUT)/$$f" "$(INSTALL_APP)/$$f" || exit 1; \
		echo "installed $(INSTALL_APP)/$$f"; \
	done
	@ln -sfn "$(INSTALL_APP)/Pocket" "$(INSTALL_BIN)"
	@echo "installed $(INSTALL_BIN)"
	@install -Dm644 "$(APP_OUT)/$(APP_ID).png" "$(INSTALL_ICONS)/512x512/apps/$(APP_ID).png"
	@echo "installed $(INSTALL_ICONS)/512x512/apps/$(APP_ID).png"
	@printf '%s\n' '[Desktop Entry]' 'Type=Application' 'Name=Pocket' \
		'Comment=One window for a team of agents' \
		'Exec="$(INSTALL_BIN)"' 'Icon=$(APP_ID)' 'Categories=Development;' \
		'Terminal=false' 'StartupWMClass=$(APP_ID)' > "$(INSTALL_ENTRY)"
	@echo "installed $(INSTALL_ENTRY)"
	@$(MAKE) --no-print-directory refresh-desktop
	@echo "Installed Pocket: open it from the applications menu, or run $(INSTALL_BIN)"

# Remove the files make install wrote, one by one, and nothing else: the
# settings and the token in the keyring stay.
uninstall: linux-only
	@for f in $(APP_FILES); do rm -f "$(INSTALL_APP)/$$f"; done
	@if [ -d "$(INSTALL_APP)" ]; then rmdir "$(INSTALL_APP)" || echo "left $(INSTALL_APP): it holds files make install did not write"; fi
	@if [ -L "$(INSTALL_BIN)" ] && [ "$$(readlink "$(INSTALL_BIN)")" = "$(INSTALL_APP)/Pocket" ]; then \
		rm -f "$(INSTALL_BIN)"; \
	elif [ -e "$(INSTALL_BIN)" ] || [ -L "$(INSTALL_BIN)" ]; then \
		echo "left $(INSTALL_BIN): make install did not write it"; \
	fi
	@rm -f "$(INSTALL_ENTRY)" "$(INSTALL_ICONS)"/*/apps/$(APP_ID).png
	@$(MAKE) --no-print-directory refresh-desktop
	@echo "Removed Pocket from $(PREFIX) and $(DATA_HOME)"

# Tell the desktop about a changed entry or icon, with the tools it has.
refresh-desktop:
	@if command -v update-desktop-database >/dev/null 2>&1; then update-desktop-database -q "$(dir $(INSTALL_ENTRY))" || true; fi
	@if command -v gtk-update-icon-cache >/dev/null 2>&1; then gtk-update-icon-cache -q -t -f "$(INSTALL_ICONS)" || true; fi

# Take the window's pictures again (make nsgo-pictures).
snapshot: nsgo-pictures

# The live tests against real Pi Pocket servers, in a real Linux window: set
# POCKET_TEST_SERVER and POCKET_TEST_TOKEN, and POCKET_DEMO_SERVER and
# POCKET_DEMO_TOKEN (README). Their pictures go to build/live.
live:
	@command -v xvfb-run >/dev/null 2>&1 || { echo "make live needs xvfb-run (the xvfb package)"; exit 1; }
	@mkdir -p $(NSGO_DIR)/build/live
	cd $(NSGO_DIR) && $(NSGO_LIVE) -run '^TestLive' -screenshots build/live .

# The app's tests (cmd/pocket-nsgo) run headless on nsgotest, with no
# display.
nsgo-test:
	cd $(NSGO_DIR) && $(HEADLESS) CGO_ENABLED=$(CGO_ENABLED) $(GOCMD) test ./...

# The app's suite in a real Linux window, under Xvfb, and its kept
# pictures taken again (cmd/pocket-nsgo/comparison/linux).
NSGO_LIVE = env -u WAYLAND_DISPLAY GDK_BACKEND=x11 XDG_SESSION_TYPE=x11 \
	xvfb-run -a -s "-screen 0 1600x1200x24" $(GOCMD) tool nsgo test -target linux
nsgo-live:
	@command -v xvfb-run >/dev/null 2>&1 || { echo "make nsgo-live needs xvfb-run (the xvfb package)"; exit 1; }
	cd $(NSGO_DIR) && $(NSGO_LIVE) .
nsgo-pictures:
	@command -v xvfb-run >/dev/null 2>&1 || { echo "make nsgo-pictures needs xvfb-run (the xvfb package)"; exit 1; }
	cd $(NSGO_DIR) && POCKET_SNAPSHOT_DIR=comparison/linux $(NSGO_LIVE) -run '^TestPictures' -screenshots comparison/linux .
