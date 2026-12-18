## admingui — build automation. Run `make help` for targets.

BINARY   := admingui
PKG      := ./cmd/admingui
BUILDDIR := build
PREFIX   ?= $(HOME)/.local
GO       ?= go

VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS  := -s -w -X main.version=$(VERSION)

# RPM packages needed to build Fyne (cgo, GLFW) on RHEL/Fedora.
BUILD_DEPS := gcc libX11-devel libXcursor-devel libXrandr-devel libXinerama-devel \
              libXi-devel libXxf86vm-devel mesa-libGL-devel wayland-devel libxkbcommon-devel

.DEFAULT_GOAL := build
.PHONY: help build build-wayland run test test-race lint fmt vet install uninstall dist clean deps-check

help: ## Show this help
	@awk 'BEGIN{FS=":.*## "} /^[a-zA-Z_-]+:.*## /{printf "  %-14s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## Build for X11 (also runs on Wayland through XWayland)
	$(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(BUILDDIR)/$(BINARY) $(PKG)

build-wayland: ## Build a native Wayland binary
	$(GO) build -trimpath -tags wayland -ldflags '$(LDFLAGS)' -o $(BUILDDIR)/$(BINARY)-wayland $(PKG)

run: build ## Build and start the GUI
	$(BUILDDIR)/$(BINARY)

test: ## Run unit tests
	$(GO) test ./...

test-race: ## Run unit tests with the race detector
	$(GO) test -race ./...

fmt: ## Format the code
	gofmt -s -w .

vet: ## Run go vet
	$(GO) vet ./...

lint: vet ## Check formatting and run go vet
	@out=$$(gofmt -s -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

install: build ## Install binary, task author files and desktop file under PREFIX (default ~/.local)
	install -Dm755 $(BUILDDIR)/$(BINARY) $(DESTDIR)$(PREFIX)/bin/$(BINARY)
	install -d $(DESTDIR)$(PREFIX)/share/admingui/schemas $(DESTDIR)$(PREFIX)/share/admingui/lib
	install -m644 assets/schemas/*.schema.json $(DESTDIR)$(PREFIX)/share/admingui/schemas/
	install -m644 assets/lib/admingui.sh $(DESTDIR)$(PREFIX)/share/admingui/lib/
	install -m644 assets/TASK_CONTRACT.md $(DESTDIR)$(PREFIX)/share/admingui/
	cp -r --no-preserve=ownership assets/examples $(DESTDIR)$(PREFIX)/share/admingui/
	install -Dm644 packaging/admingui.desktop $(DESTDIR)$(PREFIX)/share/applications/admingui.desktop

uninstall: ## Remove what `make install` installed
	rm -f  $(DESTDIR)$(PREFIX)/bin/$(BINARY) $(DESTDIR)$(PREFIX)/share/applications/admingui.desktop
	rm -rf $(DESTDIR)$(PREFIX)/share/admingui

dist: build ## Create a tarball in build/
	rm -rf $(BUILDDIR)/stage
	$(MAKE) install DESTDIR=$(CURDIR)/$(BUILDDIR)/stage PREFIX=/usr/local
	tar -C $(BUILDDIR)/stage -czf $(BUILDDIR)/$(BINARY)-$(VERSION)-linux-$(shell $(GO) env GOARCH).tar.gz .

deps-check: ## Check that the RPM build dependencies are installed
	@missing=$$(rpm -q $(BUILD_DEPS) | awk '/not installed/{print $$2}'); \
	if [ -n "$$missing" ]; then echo "missing: $$missing"; echo "install: sudo dnf install $$missing"; exit 1; \
	else echo "all build dependencies installed"; fi

clean: ## Remove build output
	rm -rf $(BUILDDIR)
