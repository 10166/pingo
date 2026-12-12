SHELL := /bin/zsh
GO ?= go
GOOS_TARGET := darwin
GOARCH_TARGET := arm64
VERSION ?= 1.1.0
BINARY := dist/pingo
PROD_LDFLAGS := -s -w -X github.com/egoist/mygo.production=1 -X main.appVersion=$(VERSION)

.PHONY: all build build-prod vet mygo-vet test bench check-constraints otool-check dmg verify clean

all: verify

build:
	@mkdir -p dist
	CGO_ENABLED=0 GOOS=$(GOOS_TARGET) GOARCH=$(GOARCH_TARGET) $(GO) build -trimpath -ldflags="-s -w -X main.appVersion=$(VERSION)" -o $(BINARY) ./cmd/pingo

build-prod:
	@mkdir -p dist
	CGO_ENABLED=0 GOOS=$(GOOS_TARGET) GOARCH=$(GOARCH_TARGET) $(GO) build -trimpath -tags mygo_noinspector -ldflags="$(PROD_LDFLAGS)" -o $(BINARY) ./cmd/pingo

vet:
	CGO_ENABLED=0 $(GO) vet ./...

mygo-vet:
	@if command -v mygo >/dev/null 2>&1; then \
		mygo vet .; \
	else \
		echo "mygo CLI not in PATH (optional; run 'go install github.com/egoist/mygo/cmd/mygo@v0.11.1' to enable)"; \
	fi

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

otool-check: build-prod
	@echo "==> Checking linked dynamic libraries (must be system-only, zero third-party dylibs)..."
	@otool -L $(BINARY)
	@if otool -L $(BINARY) | grep -vE '^\s*/usr/lib/|^\s*/System/Library/|^$(BINARY):' | grep -q '.'; then \
		echo "ERROR: Unexpected non-system dynamic library dependency detected!"; \
		exit 1; \
	fi

dmg:
	./scripts/build-dmg.sh

verify: check-constraints vet test build otool-check
	@echo "==> PinGo verify succeeded."

clean:
	rm -rf dist build
