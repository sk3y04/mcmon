GO ?= go
BIN := mcmon

.PHONY: build test vet fmt gate clean

build:
	$(GO) build -o $(BIN) ./cmd/mcmon

fmt:
	gofmt -l .

vet:
	$(GO) vet ./...

test:
	$(GO) test -race ./...

gate:
	@set -e; \
	  out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt:"; echo "$$out"; exit 1; fi; \
	  echo "gofmt: clean"; \
	  $(GO) vet ./... && echo "vet: clean"; \
	  $(GO) build ./... && echo "build: ok"; \
	  CGO_ENABLED=0 $(GO) build ./... && echo "build CGO_ENABLED=0: ok"; \
	  $(GO) test -race ./... && echo "test -race: ok"

clean:
	rm -f $(BIN)