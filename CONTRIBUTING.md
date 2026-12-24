# Contributing

Thanks for taking the time to look at mcmon. This is a small project with a
strict gate, so the fastest path to a merged change is a small patch plus the
evidence that it passes.

## Before you start

- Open an issue for anything larger than a typo or an obvious bug fix, so the
  design is agreed before the code exists.
- mcmon targets Linux only and reads kernel interfaces directly. A change that
  adds a metric should name the interface it reads (`/proc/...`, `/sys/...`,
  DRM fdinfo, hwmon, D-Bus) and the kernel version it was checked on.

## Building and testing

```sh
make build     # ./mcmon, NVML enabled automatically when libnvidia-ml is present
make check     # gofmt -s, goimports, vet, golangci-lint, cgo/pure-Go builds, go test -race, NVML start
```

`make check` (aliased as `make gate`) is the verification gate; a pull request that fails it will not be
reviewed. See [AGENTS.md](AGENTS.md) for the repository style and comment rules. If you touch anything under `internal/tui`, also run:

```sh
UPDATE_GOLDEN=1 go test ./internal/tui
git diff internal/tui/testdata/golden
```

Commit regenerated goldens only when the visual change is intended, and say so
in the pull request. A golden diff is the review of the UI change; an
unexplained one is a bug.

## Test expectations

- Collectors are tested against fixtures under `internal/testdata` and the
  configurable `--proc-root`/`--sys-root` options. Do not add a test that only
  passes on one machine without also covering the fixture path.
- Tests that genuinely need live hardware (systemd on the bus, a usable xe
  card, a real `/proc`) must skip cleanly when it is absent — CI runs on a
  stock Ubuntu runner.
- New behaviour needs a test that fails before the change. Bug fixes should
  reproduce the bug in a test first.

## Code style

- `gofmt -s`, `goimports`, `go vet`, and `golangci-lint` are non-negotiable; `make check` enforces all of them.
- Keep collectors pure where possible: read a root, return a snapshot, no
  global state. The runner owns goroutines, panics and cadence.
- `internal/models` is the contract between collectors and the UI. JSON field
  names and the absent-vs-zero (`null` vs `0`) distinction are part of the
  public `--dump-json` schema; changing them is a breaking change.
- Prefer a small, explained deviation in `docs/DECISIONS.md` over silent
  divergence from `docs/SPEC.md`.

## Commit messages

Imperative subject line, one logical change per commit, body explaining the
*why* when it is not obvious. Reference an issue number when one exists.

## Reporting a bug

Please include:

- `mcmon --version` and `uname -r`;
- distribution and init system (systemd or OpenRC);
- GPU vendors and drivers, if the bug involves a GPU;
- terminal and size (`echo $TERM`, `stty size`);
- the relevant part of `mcmon --dump-json --only=<domain>`, with hostnames,
  usernames and paths you do not want public removed.

Security-sensitive reports: please do not open a public issue with exploit
details. There is no dedicated security address yet; open a minimal issue
asking for a private channel and you will be contacted.

## License

By contributing you agree that your contribution is licensed under the
project's licence, GPL-3.0-or-later (see `LICENSE`).