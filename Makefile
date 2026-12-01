GO ?= go
BIN := mcmon

# NVIDIA support stays opt-in at the source level (-tags nvml; the stub is the
# fallback so builds without the NVIDIA stack still run), but `make build`
# auto-enables it when libnvidia-ml is present on the build host. The tagged
# build links -lnvidia-ml explicitly (internal/collectors/gpu/nvidia/link.go),
# so it starts without LD_PRELOAD; in exchange it requires the library at
# runtime. Force either way with NVML=1 / NVML=0. See docs/DECISIONS.md P2-1.
NVML ?= $(shell ldconfig -p 2>/dev/null | grep -q 'libnvidia-ml\.so\.1' && echo 1 || echo 0)
ifeq ($(NVML),1)
BUILD_TAGS := -tags nvml
endif

.PHONY: build test vet fmt gate clean budget cap

build:
	$(GO) build $(BUILD_TAGS) -o $(BIN) ./cmd/mcmon

# Grant CAP_PERFMON so the xe PMU device-utilisation counter works without root
# (Intel GPUs). `make build` strips file capabilities, so re-run this afterwards.
# Uses doas by default; override with PRIV=... (e.g. PRIV=sudo) if needed.
PRIV ?= doas
cap: build
	$(PRIV) setcap cap_perfmon+ep $(BIN)
	@getcap $(BIN)

fmt:
	gofmt -l .

vet:
	$(GO) vet ./...

test:
	$(GO) test -race ./...

# Measures mcmon's own CPU cost with the correct /proc fields (utime=$14,
# stime=$15). See scripts/cpu-budget.sh for why the field choice matters.
budget: build
	./scripts/cpu-budget.sh

gate:
	@set -e; \
	  out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt:"; echo "$$out"; exit 1; fi; \
	  echo "gofmt: clean"; \
	  $(GO) vet ./... && echo "vet: clean"; \
	  $(GO) build ./... && echo "build: ok"; \
	  CGO_ENABLED=0 $(GO) build ./... && echo "build CGO_ENABLED=0: ok"; \
	  $(GO) test -race ./... && echo "test -race: ok"; \
	  if [ "$(NVML)" = "1" ]; then \
	    tmp=$$(mktemp); \
	    if $(GO) build -tags nvml -o $$tmp ./cmd/mcmon && $$tmp --version >/dev/null; then \
	      rm -f $$tmp; echo "nvml tagged build: starts ok"; \
	    else \
	      rm -f $$tmp; echo "nvml tagged build: FAILED to start"; exit 1; \
	    fi; \
	  fi

clean:
	rm -f $(BIN)