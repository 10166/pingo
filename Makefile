# The recipes are written for a POSIX shell. On Windows make runs them with
# the sh on its PATH, and otherwise with cmd.exe, which cannot: then they use
# the sh Git for Windows installs, where its installer puts it.
ifeq ($(OS),Windows_NT)
ifeq ($(SHELL),sh.exe)
GIT_USR_BIN := C:/Program\ Files/Git/usr/bin
ifeq ($(wildcard $(GIT_USR_BIN)/sh.exe),)
$(error The recipes need a POSIX shell: run make from Git Bash, or put a sh on the PATH.)
endif
SHELL := C:/Program Files/Git/usr/bin/sh.exe
export PATH := C:/Program Files/Git/usr/bin;$(PATH)
endif
endif

GO ?= go
# What build and build-prod build for: this machine, unless GOOS or GOARCH is
# given, as in GOOS=darwin GOARCH=arm64 make build.
GOOS_TARGET ?= $(shell $(GO) env GOOS)
GOARCH_TARGET ?= $(shell $(GO) env GOARCH)
VERSION ?= 1.2.1
BINARY := dist/pingo
LDFLAGS := -s -w -X main.appVersion=$(VERSION)
ifeq ($(GOOS_TARGET),windows)
BINARY := dist/pingo.exe
LDFLAGS += -H=windowsgui
endif
PROD_LDFLAGS := $(LDFLAGS) -X github.com/egoist/mygo.production=1

.PHONY: all build build-prod vet mygo-vet test bench check-constraints otool-check dmg verify clean

all: verify

build:
	@mkdir -p dist
	CGO_ENABLED=0 GOOS=$(GOOS_TARGET) GOARCH=$(GOARCH_TARGET) $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(BINARY) ./cmd/pingo

build-prod:
	@mkdir -p dist
	CGO_ENABLED=0 GOOS=$(GOOS_TARGET) GOARCH=$(GOARCH_TARGET) $(GO) build -trimpath -tags mygo_noinspector -ldflags="$(PROD_LDFLAGS)" -o $(BINARY) ./cmd/pingo

vet:
	CGO_ENABLED=0 $(GO) vet ./...

# mygo vet checks the native UI for what MyGo 1.0 changed. Its command is a
# tool dependency of go.mod, so it needs no separate install.
mygo-vet:
	CGO_ENABLED=0 $(GO) tool mygo vet .

test:
	CGO_ENABLED=0 $(GO) test -count=1 ./...

bench:
	CGO_ENABLED=0 $(GO) test -run='^$$' -bench=. -benchmem ./internal/...

check-constraints:
	@echo "==> Checking zero-CGO constraint (forbidding import \"C\")..."
	@if grep -rnE '^\s*(import\s+"C"|"C"\s*(//.*)?$$)' cmd/ internal/ 2>/dev/null; then \
		echo "ERROR: import \"C\" is strictly forbidden (CGO_ENABLED=0 required)!"; \
		exit 1; \
	fi
	@echo "==> Checking zero-WebView constraint (forbidding NewWebView / WKWebView)..."
	@if grep -rnE 'WKWebView|NewWebView' cmd/ internal/ 2>/dev/null | grep -vE '^[^:]+:[0-9]+:\s*//'; then \
		echo "ERROR: WebView usage is forbidden; use MyGo Native UI (package ui)!"; \
		exit 1; \
	fi
	@echo "==> All architectural constraints passed."

ifeq ($(GOOS_TARGET),darwin)

otool-check: build-prod
	@echo "==> Checking linked dynamic libraries (must be system-only, zero third-party dylibs)..."
	@otool -L $(BINARY)
	@if otool -L $(BINARY) | grep -vE '^\s*/usr/lib/|^\s*/System/Library/|^$(BINARY):' | grep -q '.'; then \
		echo "ERROR: Unexpected non-system dynamic library dependency detected!"; \
		exit 1; \
	fi

dmg:
	zsh ./scripts/build-dmg.sh

verify: check-constraints vet test build otool-check
	@echo "==> PinGo verify succeeded."

else

# otool and the DMG are macOS's own: a macOS build is checked and packaged on a Mac.
otool-check dmg:
	@echo "==> 'make $@' needs a macOS build: run it on a Mac."
	@exit 1

verify: check-constraints vet test build
	@echo "==> PinGo verify succeeded."

endif

clean:
	rm -rf dist build
