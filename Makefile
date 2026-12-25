GO ?= go
BIN := mcmon

# Release version: the nearest tag when building from a git checkout, so
# `mcmon --version` identifies the build. Override with VERSION=... .
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo v1.2.0)
LDFLAGS := -X main.version=$(VERSION)
PREFIX ?= /usr/local
BINDIR ?= $(PREFIX)/bin
MANDIR ?= $(PREFIX)/share/man/man1

# NVIDIA support stays opt-in at the source level (-tags nvml; the stub is the
# fallback so builds without the NVIDIA stack still run), but `make build`
# auto-enables it when libnvidia-ml is present on the build host. The tagged
# build links -lnvidia-ml explicitly (internal/collectors/gpu/nvidia/link.go),
# so it starts without LD_PRELOAD; in exchange it requires the library at
# runtime. Force either way with NVML=1 / NVML=0. See docs/DECISIONS.md P2-1.
NVML ?= $(shell ldconfig -p 2>/dev/null | grep -q 'libnvidia-ml\.so\.1' && echo 1 || echo 0)
ifeq ($(NVML),1)
BUILD_TAGS := -tags nvml
# go-nvml's bindings reference NVML entry points that newer drivers mark
# deprecated; the headers emit dozens of warnings per build. Suppress that class
# for this build only, so `make build` stays readable.
BUILD_ENV := CGO_CFLAGS=-Wno-deprecated-declarations
endif

GOLANGCI_LINT ?= golangci-lint

.PHONY: build install uninstall test vet lint fmt check gate clean budget cap

build:
	$(BUILD_ENV) $(GO) build $(BUILD_TAGS) -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/mcmon

install: build
	install -Dm755 $(BIN) $(DESTDIR)$(BINDIR)/$(notdir $(BIN))
	install -Dm644 docs/mcmon.1 $(DESTDIR)$(MANDIR)/mcmon.1

uninstall:
	rm -f $(DESTDIR)$(BINDIR)/$(notdir $(BIN)) $(DESTDIR)$(MANDIR)/mcmon.1

# Grant CAP_PERFMON so the xe PMU device-utilisation counter works without root
# (Intel GPUs). `make build` strips file capabilities, so re-run this afterwards.
# Auto-detects doas or sudo; override with PRIV=... if needed.
PRIV ?= $(shell command -v doas >/dev/null 2>&1 && echo doas || echo sudo)
cap: build
	$(PRIV) setcap cap_perfmon+ep $(BIN)
	@getcap $(BIN)

fmt:
	$(GOLANGCI_LINT) fmt ./...

vet:
	$(GO) vet ./...

lint:
	$(GOLANGCI_LINT) run ./...

test:
	$(GO) test -race ./...

# Measures mcmon's own CPU cost with the correct /proc fields (utime=$14,
# stime=$15). See scripts/cpu-budget.sh for why the field choice matters.
budget: build
	./scripts/cpu-budget.sh

check:
	@set -e; \
	  out=$$(gofmt -s -l cmd internal); if [ -n "$$out" ]; then echo "gofmt -s:"; echo "$$out"; exit 1; fi; \
	  echo "gofmt -s: clean"; \
	  fmt_diff=$$($(GOLANGCI_LINT) fmt -d ./...); if [ -n "$$fmt_diff" ]; then echo "goimports/gofmt:"; echo "$$fmt_diff"; exit 1; fi; \
	  echo "goimports: clean"; \
	  $(GO) vet ./... && echo "vet: clean"; \
	  $(GOLANGCI_LINT) run ./... && echo "golangci-lint: clean"; \
	  $(GO) build ./... && echo "build: ok"; \
	  CGO_ENABLED=0 $(GO) build ./... && echo "build CGO_ENABLED=0: ok"; \
	  $(GO) test -race ./... && echo "test -race: ok"; \
	  if [ "$(NVML)" = "1" ]; then \
	    tmp=$$(mktemp); \
	    if $(BUILD_ENV) $(GO) build -tags nvml -o $$tmp ./cmd/mcmon && $$tmp --version >/dev/null; then \
	      rm -f $$tmp; echo "nvml tagged build: starts ok"; \
	    else \
	      rm -f $$tmp; echo "nvml tagged build: FAILED to start"; exit 1; \
	    fi; \
	  fi

gate: check

clean:
	rm -f $(BIN)
