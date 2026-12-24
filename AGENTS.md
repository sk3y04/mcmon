# Agent Rules — mcmon (Go)

These rules are non-negotiable for every change in this repository.

## Go Style

- Follow [Effective Go](https://go.dev/doc/effective_go) and the [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments).
- Format with `gofmt -s` and `goimports` (standard library, third-party, then local `github.com/sk3y04/mcmon` imports).
- Keep functions shallow: prefer early returns; remove `else` after `return`/`continue`.
- Remove dead code, unused parameters, pointless wrappers, and unnecessary single-implementation interfaces when safe.
- Preserve exported API compatibility and the `--dump-json` schema (`internal/models`, including the absent `null` vs `0` contract) unless a breaking change is explicitly requested.
- Prefer the standard library and existing package patterns over new dependencies.
- Keep collectors pure and testable behind configurable `--proc-root`/`--sys-root` roots with no hidden global state; the runner owns goroutines, panic containment, and cadence.

## Comments

- Write concise, idiomatic godoc comments for exported packages, types, functions, methods, constants, and vars; start with the symbol name.
- Inline and internal comments explain **why** (invariants, trade-offs, workarounds, security/concurrency constraints, compatibility reasons), never **what** the code plainly does.
- Zero AI narration: no `// Step 1: ...`, no restating code, no section-divider banners, no filler docstrings on obvious unexported helpers, and no comments that merely echo a field or flag name.
- Preserve all compiler/tool directives (`//go:build`, `//go:embed`, `//go:generate`, `// +build`, cgo) and license headers.
- Do not add `//nolint` directives unless a lint finding is genuinely unavoidable (for example, an exported API signature fixed by compatibility). Every `//nolint` must name the linter and include a short justification: `//nolint:gocritic // reason`.

## TUI & Specs

- Do not block `Update` or `View` with I/O; side effects run in `tea.Cmd` callbacks.
- Respect `NO_COLOR` and `TERM=dumb` (zero SGR escape sequences) so plain-text rendering and golden frames stay readable.
- Regenerate golden frames (`UPDATE_GOLDEN=1 go test ./internal/tui`) only for intended visual changes and inspect every diff line.
- Record intentional deviations or extensions to `docs/SPEC.md` in `docs/DECISIONS.md`.

## Definition of Done

- A task is not complete until `make check` passes with zero errors and zero warnings.
- `make check` runs the formatting check (`gofmt -s` and import grouping), `go vet ./...`, `golangci-lint run`, cgo and `CGO_ENABLED=0` builds, `go test -race ./...`, and the NVML start check when `libnvidia-ml.so.1` is present.
- Do not weaken linters, exclude files, or introduce unjustified `//nolint` directives to make a change pass.
- Run commands from the repository root.
