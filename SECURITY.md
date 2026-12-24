# Security Policy

## Supported Versions

| Version | Supported |
|---|---|
| `1.x` | Yes |
| `< 1.0` | No |

## Reporting a Vulnerability

Please **do not** open a public GitHub issue with exploit details or proof-of-concept payloads.

Instead, report security issues privately through one of these channels:

1. **GitHub Security Advisories** (preferred): use the **Report a vulnerability** button under the repository's **Security** tab.
2. **Email**: send details to `skey@tutamail.com` with the subject prefix `[mcmon security]`.

Please include the affected `mcmon --version`, kernel version (`uname -r`), reproduction steps, and expected impact. You can expect an acknowledgement within 72 hours.

## Privilege Model & Threat Boundaries

- `mcmon` is designed to run as an unprivileged user. It reads `/proc`, `/sys`, DRM `fdinfo`, hwmon, and D-Bus directly without a setuid helper daemon.
- Optional Intel `xe` GPU device-wide counters use `CAP_PERFMON` (`setcap cap_perfmon+ep`), which grants read-only access to Linux performance events without granting `CAP_SYS_ADMIN` or root privileges.
- Sending signals (`x`/`X`) guards against PID reuse by re-checking `/proc/<pid>/stat` field 22 (`starttime`) immediately before `kill(2)`.
- Service lifecycle actions (`u`/`d`/`r`/`e`/`D`) delegate authorization to systemd and polkit over D-Bus; `mcmon` never escalates privileges itself.
- Release downloads via `scripts/install.sh` verify archive integrity against `SHA256SUMS` before extracting or installing.
