# Progress log

Appended at the end of every phase: what was built, gate output summary,
deviations from the spec and why.

## Baseline

- Repo initialised, `docs/SPEC.md` copied from the delivered specification.
- `scaffold/` unpacked from the reference archive and compared file-by-file with
  the checked-in tree: no differences (`cmp` clean for all 38 files).
- Baseline gate on the untouched scaffold: `go vet ./...` clean,
  `go build ./...` ok (cgo warnings about deprecated NVML symbols only),
  `go test ./...` ok for all packages that have tests.