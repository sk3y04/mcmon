#!/bin/sh
# install.sh - download, verify, and install a prebuilt Linux release of mcmon.
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/sk3y04/mcmon/main/scripts/install.sh | sh
#   sh scripts/install.sh [--version v1.0.0] [--dir /usr/local/bin]
set -eu

REPO="sk3y04/mcmon"
VERSION="${MCMON_VERSION:-}"
INSTALL_DIR="${MCMON_INSTALL_DIR:-}"
MAN_DIR=""

usage() {
  cat <<'EOF'
Usage: install.sh [--version TAG] [--dir DIR] [--help]

Downloads a prebuilt static Linux release of mcmon from GitHub Releases,
verifies its SHA-256 checksum against SHA256SUMS, and installs the binary
(plus the man page when writable).

Options:
  --version TAG  Install a specific release tag (default: latest release)
  --dir DIR      Target bin directory (default: /usr/local/bin if writable,
                 otherwise $HOME/.local/bin)
  -h, --help     Show this help message

Environment:
  MCMON_VERSION      Same as --version
  MCMON_INSTALL_DIR  Same as --dir
EOF
}

die() {
  msg="$1"
  printf 'mcmon install: %s\n' "$msg" >&2
  exit 1
}

need_cmd() {
  cmd="$1"
  command -v "$cmd" >/dev/null 2>&1 || die "required command not found: $cmd"
}

while [ $# -gt 0 ]; do
  case "$1" in
    --version)
      [ $# -ge 2 ] || die "--version requires a value"
      VERSION="$2"
      shift 2
      ;;
    --version=*)
      VERSION="${1#--version=}"
      shift
      ;;
    --dir)
      [ $# -ge 2 ] || die "--dir requires a value"
      INSTALL_DIR="$2"
      shift 2
      ;;
    --dir=*)
      INSTALL_DIR="${1#--dir=}"
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      die "unknown argument: $1 (try --help)"
      ;;
  esac
done

os=$(uname -s)
[ "$os" = "Linux" ] || die "mcmon only supports Linux (detected: $os)"

raw_arch=$(uname -m)
case "$raw_arch" in
  x86_64|amd64) arch="amd64" ;;
  aarch64|arm64) arch="arm64" ;;
  *) die "unsupported architecture: $raw_arch (supported: amd64, arm64)" ;;
esac

need_cmd tar
need_cmd sha256sum

if command -v curl >/dev/null 2>&1; then
  downloader="curl"
elif command -v wget >/dev/null 2>&1; then
  downloader="wget"
else
  die "either curl or wget is required"
fi

fetch_file() {
  url="$1"
  dest="$2"
  if [ "$downloader" = "curl" ]; then
    curl --proto '=https' --tlsv1.2 -fsSL --retry 3 -o "$dest" "$url"
  else
    wget --https-only --secure-protocol=TLSv1_2 -qO "$dest" "$url"
  fi
}

resolve_latest_version() {
  latest_url="https://github.com/${REPO}/releases/latest"
  if [ "$downloader" = "curl" ]; then
    effective=$(curl --proto '=https' --tlsv1.2 -fsSLI -o /dev/null -w '%{url_effective}' "$latest_url") || return 1
    tag="${effective##*/}"
  else
    api_url="https://api.github.com/repos/${REPO}/releases/latest"
    tag=$(wget --https-only --secure-protocol=TLSv1_2 --max-redirect=0 -qO- "$api_url" | sed -n 's/.*"tag_name":[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1) || return 1
  fi
  case "$tag" in
    v*) printf '%s\n' "$tag" ;;
    *) return 1 ;;
  esac
}

if [ -z "$VERSION" ]; then
  VERSION=$(resolve_latest_version) || die "could not determine latest release tag; pass --version v1.0.0"
fi

case "$VERSION" in
  v*) ;;
  *) VERSION="v${VERSION}" ;;
esac

if [ -z "$INSTALL_DIR" ]; then
  if [ "$(id -u)" -eq 0 ] || [ -w /usr/local/bin ]; then
    INSTALL_DIR="/usr/local/bin"
    MAN_DIR="/usr/local/share/man/man1"
  else
    INSTALL_DIR="${HOME}/.local/bin"
    MAN_DIR="${XDG_DATA_HOME:-${HOME}/.local/share}/man/man1"
  fi
fi

tmpdir=$(mktemp -d)
cleanup() {
  rm -rf "$tmpdir"
}
trap cleanup EXIT INT TERM

archive="mcmon-${VERSION}-linux-${arch}.tar.gz"
base_url="https://github.com/${REPO}/releases/download/${VERSION}"

printf 'Downloading %s...\n' "$archive"
fetch_file "${base_url}/${archive}" "${tmpdir}/${archive}" || die "failed to download ${archive}"
fetch_file "${base_url}/SHA256SUMS" "${tmpdir}/SHA256SUMS" || die "failed to download SHA256SUMS"

expected_line=$(awk -v f="$archive" '$2 == f { print; exit }' "${tmpdir}/SHA256SUMS")
[ -n "$expected_line" ] || die "checksum entry for ${archive} not found in SHA256SUMS"
printf '%s\n' "$expected_line" > "${tmpdir}/expected.sha256"

(cd "$tmpdir" && sha256sum -c expected.sha256 >/dev/null) || die "SHA-256 verification failed for ${archive}"
printf 'Checksum verified.\n'

tar -xzf "${tmpdir}/${archive}" -C "$tmpdir"
bin_src=$(find "$tmpdir" -maxdepth 2 -type f -name mcmon | head -n 1)
[ -n "$bin_src" ] || die "mcmon binary not found inside ${archive}"

mkdir -p "$INSTALL_DIR"
if command -v install >/dev/null 2>&1; then
  install -m 0755 "$bin_src" "${INSTALL_DIR}/mcmon"
else
  cp "$bin_src" "${INSTALL_DIR}/mcmon"
  chmod 0755 "${INSTALL_DIR}/mcmon"
fi

man_src=$(find "$tmpdir" -maxdepth 3 -type f -name mcmon.1 | head -n 1 || true)
if [ -n "$man_src" ] && [ -n "$MAN_DIR" ] && mkdir -p "$MAN_DIR" 2>/dev/null && [ -w "$MAN_DIR" ]; then
  cp "$man_src" "${MAN_DIR}/mcmon.1"
  chmod 0644 "${MAN_DIR}/mcmon.1"
fi

printf 'Installed mcmon %s to %s/mcmon\n' "$VERSION" "$INSTALL_DIR"

case ":${PATH}:" in
  *":${INSTALL_DIR}:"*) ;;
  *)
    printf '\nNote: %s is not on your PATH. Add it with:\n' "$INSTALL_DIR"
    printf '  export PATH="%s:$PATH"\n' "$INSTALL_DIR"
    ;;
esac

printf '\nOptional Linux setup:\n'
printf '  Intel xe GPU device counters (no root): sudo setcap cap_perfmon+ep "%s/mcmon"\n' "$INSTALL_DIR"
printf '  NVIDIA GPUs (NVML): prebuilt binaries are pure Go; build locally with `NVML=1 make build`.\n'
