## admingui — build automation. Run `make help` for targets.

BINARY   := admingui
PKG      := ./cmd/admingui
BUILDDIR := build
PREFIX   ?= $(HOME)/.local
GO       ?= go

VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS  := -s -w -X main.version=$(VERSION)
# Recursive (=), so that it is evaluated only where used: CI reads variables before Go
# is installed.
GOARCH    = $(shell $(GO) env GOARCH)

# RPM version from VERSION: v1.2.3 -> 1.2.3, v1.2.3-rc1 -> 1.2.3~rc1 (sorts before 1.2.3),
# v1.2.3-4-gabc123 -> 1.2.3^4.gabc123 (after 1.2.3), an untagged abc123 -> 0^gabc123.
RPM_VERSION := $(shell echo '$(VERSION)' | sed -E 's/^v//; s/-([0-9]+)-g([0-9a-f]+)/^\1.g\2/; \
                 s/-dirty$$/.dirty/; s/-/~/g; /^[0-9]+\.[0-9]/!s/^/0^g/')

# Pinned tool versions, also used by the CI workflows.
GOLANGCI_LINT_VERSION := v2.12.2
GOVULNCHECK_VERSION   := v1.1.4
NFPM_VERSION          := v2.49.2

# The python-admingui release bundled with the Python example task.
PYTHON_ADMINGUI_VERSION := v0.1.0
PYTHON_ADMINGUI_DIR     := assets/examples/hello/tasks/python-command/admingui

# RPM packages needed to build Fyne (cgo, GLFW) on RHEL/Fedora.
BUILD_DEPS := gcc libX11-devel libXcursor-devel libXrandr-devel libXinerama-devel \
              libXi-devel libXxf86vm-devel mesa-libGL-devel wayland-devel libxkbcommon-devel

.DEFAULT_GOAL := build
.PHONY: help build build-aglog build-wayland run test test-race cover lint lint-full vuln tidy-check ci fmt vet \
        install uninstall dist rpm clean deps-check python-admingui

help: ## Show this help
	@awk 'BEGIN{FS=":.*## "} /^[a-zA-Z_-]+:.*## /{printf "  %-14s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: build-aglog ## Build for X11 (also runs on Wayland through XWayland), and aglog
	$(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(BUILDDIR)/$(BINARY) $(PKG)

build-aglog: ## Build aglog, the logging and status command for tasks (no cgo)
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(BUILDDIR)/aglog ./cmd/aglog

build-wayland: ## Build a native Wayland binary
	$(GO) build -trimpath -tags wayland -ldflags '$(LDFLAGS)' -o $(BUILDDIR)/$(BINARY)-wayland $(PKG)

run: build ## Build and start the GUI
	$(BUILDDIR)/$(BINARY)

test: ## Run unit tests
	$(GO) test ./...

test-race: ## Run unit tests with the race detector
	$(GO) test -race ./...

cover: ## Run unit tests with coverage; writes build/coverage.out (TESTFLAGS=-race to add)
	@mkdir -p $(BUILDDIR)
	$(GO) test $(TESTFLAGS) -covermode=atomic -coverprofile=$(BUILDDIR)/coverage.out ./...
	@$(GO) tool cover -func=$(BUILDDIR)/coverage.out | tail -1

fmt: ## Format the code
	gofmt -s -w .

vet: ## Run go vet
	$(GO) vet ./...

lint: vet ## Check formatting and run go vet
	@out=$$(gofmt -s -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

lint-full: ## Run golangci-lint (.golangci.yml); CI pins the version in GOLANGCI_LINT_VERSION
	golangci-lint run ./...

vuln: ## Check for known vulnerabilities with govulncheck
	$(GO) run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

tidy-check: ## Check that go.mod and go.sum are tidy
	$(GO) mod tidy -diff

ci: tidy-check lint lint-full test-race vuln ## Run the checks CI runs

python-admingui: ## Refresh the Python example's copy of python-admingui (PYTHON_ADMINGUI_VERSION)
	rm -rf $(BUILDDIR)/python-admingui
	git -c advice.detachedHead=false clone -q --depth 1 --branch $(PYTHON_ADMINGUI_VERSION) \
	  https://github.com/jvzantvoort/python-admingui.git $(BUILDDIR)/python-admingui
	rm -rf $(PYTHON_ADMINGUI_DIR)
	cp -r $(BUILDDIR)/python-admingui/src/admingui $(PYTHON_ADMINGUI_DIR)
	rm -rf $(BUILDDIR)/python-admingui

install: build ## Install the binaries, task author files and desktop file under PREFIX (default ~/.local)
	install -Dm755 $(BUILDDIR)/$(BINARY) $(DESTDIR)$(PREFIX)/bin/$(BINARY)
	install -Dm755 $(BUILDDIR)/aglog $(DESTDIR)$(PREFIX)/bin/aglog
	install -d $(DESTDIR)$(PREFIX)/share/admingui/schemas $(DESTDIR)$(PREFIX)/share/admingui/lib
	install -m644 assets/schemas/*.schema.json $(DESTDIR)$(PREFIX)/share/admingui/schemas/
	install -m644 assets/lib/admingui.sh $(DESTDIR)$(PREFIX)/share/admingui/lib/
	install -m644 assets/TASK_CONTRACT.md $(DESTDIR)$(PREFIX)/share/admingui/
	cp -r --no-preserve=ownership assets/examples $(DESTDIR)$(PREFIX)/share/admingui/
	install -Dm644 packaging/admingui.desktop $(DESTDIR)$(PREFIX)/share/applications/admingui.desktop

uninstall: ## Remove what `make install` installed
	rm -f  $(DESTDIR)$(PREFIX)/bin/$(BINARY) $(DESTDIR)$(PREFIX)/bin/aglog $(DESTDIR)$(PREFIX)/share/applications/admingui.desktop
	rm -rf $(DESTDIR)$(PREFIX)/share/admingui

dist: build build-wayland ## Create a tarball (both builds, under usr/local) in build/
	rm -rf $(BUILDDIR)/stage
	$(MAKE) install DESTDIR=$(CURDIR)/$(BUILDDIR)/stage PREFIX=/usr/local
	install -m755 $(BUILDDIR)/$(BINARY)-wayland $(BUILDDIR)/stage/usr/local/bin/
	tar -C $(BUILDDIR)/stage -czf $(BUILDDIR)/$(BINARY)-$(VERSION)-linux-$(GOARCH).tar.gz .

rpm: build build-wayland ## Create an RPM (both builds, under /usr) in build/ with nfpm
	rm -rf $(BUILDDIR)/rpmroot
	$(MAKE) install DESTDIR=$(CURDIR)/$(BUILDDIR)/rpmroot PREFIX=/usr
	install -m755 $(BUILDDIR)/$(BINARY)-wayland $(BUILDDIR)/rpmroot/usr/bin/
	@# nfpm itself needs a newer Go than admingui; GOTOOLCHAIN=auto fetches it for this run.
	RPM_VERSION='$(RPM_VERSION)' GOARCH=$(GOARCH) GOTOOLCHAIN=auto \
	  $(GO) run github.com/goreleaser/nfpm/v2/cmd/nfpm@$(NFPM_VERSION) package \
	  --config packaging/nfpm.yaml --packager rpm --target $(BUILDDIR)/

deps-check: ## Check that the RPM build dependencies are installed
	@missing=$$(rpm -q $(BUILD_DEPS) | awk '/not installed/{print $$2}'); \
	if [ -n "$$missing" ]; then echo "missing: $$missing"; echo "install: sudo dnf install $$missing"; exit 1; \
	else echo "all build dependencies installed"; fi

print-%: # Print a variable, for CI: make -s print-GOLANGCI_LINT_VERSION
	@echo '$($*)'

clean: ## Remove build output
	rm -rf $(BUILDDIR)
