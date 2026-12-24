# Third-party notices

This file lists the Go modules linked into the `mcmon` binary and the licence
of each, as detected from the `LICENSE` file shipped in the module itself
(`go list -deps ./cmd/mcmon`, mcmon v1.0.0). Full licence texts are in each module's
own repository; the versions are pinned in `go.mod`/`go.sum`.

| Module | Version | Licence |
|---|---|---|
| `charm.land/bubbletea/v2` | `v2.2.0` | MIT |
| `charm.land/lipgloss/v2` | `v2.1.1` | MIT |
| `github.com/NVIDIA/go-nvml` *(optional, `-tags nvml` only)* | `v0.13.4-1` | Apache-2.0 |
| `github.com/charmbracelet/colorprofile` | `v0.4.3` | MIT |
| `github.com/charmbracelet/ultraviolet` | `v0.0.0-20261125122737-8ed499892fb4` | MIT |
| `github.com/charmbracelet/x/ansi` | `v0.12.0` | MIT |
| `github.com/charmbracelet/x/term` | `v0.2.2` | MIT |
| `github.com/charmbracelet/x/termios` | `v0.1.1` | MIT |
| `github.com/charmbracelet/x/windows` | `v0.2.2` | MIT |
| `github.com/clipperhouse/displaywidth` | `v0.11.0` | MIT |
| `github.com/clipperhouse/uax29/v2` | `v2.7.0` | MIT |
| `github.com/godbus/dbus/v5` | `v5.2.4` | BSD-2-Clause |
| `github.com/lucasb-eyer/go-colorful` | `v1.4.1` | MIT |
| `github.com/mattn/go-runewidth` | `v0.0.31` | MIT |
| `github.com/muesli/cancelreader` | `v0.2.2` | MIT |
| `github.com/rivo/uniseg` | `v0.4.8-0.20261110175422-3a370411ca06` | MIT |
| `github.com/xo/terminfo` | `v1.3.1` | MIT |
| `golang.org/x/sync` | `v0.25.0` | BSD-3-Clause |
| `golang.org/x/sys` | `v0.50.0` | BSD-3-Clause |

Modules that appear only in the module graph (test-only or `go.mod`-only
dependencies, not compiled into the binary) are omitted.

`mcmon` itself is GPL-3.0-or-later; see `LICENSE` and `NOTICE`.

## app-detection (MIT)

The app/process grouping rules in `internal/aggregator/appmatch` were specified
from the `app-detection` crate ("rummage"), pinned at revision
`26b93b8c6f0de6912f0a17022f7ece76bad87612`. Its licence, as fetched from that
revision, follows.

```
The MIT License (MIT)

Copyright © 2026 Mission Center Developers

Permission is hereby granted, free of charge, to any person obtaining a
copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation
the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the
Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in
all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS
OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING
FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER
DEALINGS IN THE SOFTWARE.
```
