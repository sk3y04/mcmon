//go:build cgo && nvml && !nonvml

package nvidia

// Link libnvidia-ml explicitly (DT_NEEDED) instead of relying on go-nvml's
// dlopen(RTLD_GLOBAL) to resolve its symbols later. On -fno-plt toolchains
// (Gentoo, hardened) eager binding makes the kernel refuse to exec the binary
// before main runs: "undefined symbol: nvmlGpuInstanceGetComputeInstanceProfileInfoV",
// exit 127. An explicit link resolves every symbol at load time, so the tagged
// build starts without LD_PRELOAD. Trade-off: the tagged binary requires
// libnvidia-ml.so.1 at startup, which is why the Makefile only enables
// -tags nvml when the library is present on the build host (docs/DECISIONS.md
// P2-1). The untagged default build keeps the stub and runs everywhere.

// #cgo LDFLAGS: -lnvidia-ml
import "C"
