#!/bin/sh
# Installs the nudge binaries on macOS and Linux: the nudge CLI that the kit's skills run, and the
# MCP servers git-mcp and filesystem-mcp.
#
#   curl -fsSL https://raw.githubusercontent.com/is-equal/nudge/main/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/is-equal/nudge/main/install.sh | sh -s -- --version 0.1.0 nudge git-mcp
#
# It downloads the archive for this system from a GitHub release, checks it against the
# release's SHA256SUMS, and puts its binaries in ~/.local/bin, or the folder of --dir. It changes no
# shell profile and no PATH: when the folder is not on PATH, it says how to add it. Windows uses
# install.ps1. To read it first: curl -fsSLO <the URL above>, read install.sh, then sh install.sh.
#
# Options: --version VERSION (default: the latest release), --dir DIR, and the binaries to
# install: nudge, git-mcp, filesystem-mcp (default: all three). To update, run it again.
# NUDGE_RELEASES replaces the release address, for tests.
set -eu

releases="${NUDGE_RELEASES:-https://github.com/is-equal/nudge/releases}"
version=""
dir="${HOME}/.local/bin"
servers=""

fail() {
  echo "nudge install: $*" >&2
  exit 1
}

while [ $# -gt 0 ]; do
  case "$1" in
    --version) [ $# -ge 2 ] || fail "--version needs a value"; version="${2#v}"; shift 2 ;;
    --dir) [ $# -ge 2 ] || fail "--dir needs a value"; dir="$2"; shift 2 ;;
    nudge | git-mcp | filesystem-mcp) servers="$servers $1"; shift ;;
    -h | --help) sed -n '2,17p' "$0" 2>/dev/null || true; exit 0 ;;
    *) fail "unknown argument: $1 (binaries: nudge, git-mcp, filesystem-mcp)" ;;
  esac
done
[ -n "$servers" ] || servers="nudge git-mcp filesystem-mcp"

case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) fail "this script is for macOS and Linux; on Windows run install.ps1" ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) fail "no binary for the CPU $(uname -m)" ;;
esac

command -v curl >/dev/null 2>&1 || fail "curl is needed"
command -v tar >/dev/null 2>&1 || fail "tar is needed"
if command -v sha256sum >/dev/null 2>&1; then
  sha() { sha256sum "$1" | cut -d' ' -f1; }
elif command -v shasum >/dev/null 2>&1; then
  sha() { shasum -a 256 "$1" | cut -d' ' -f1; }
else
  fail "sha256sum or shasum is needed to check the download"
fi

# Only HTTPS, and redirects only to HTTPS; a test release folder uses file://.
proto='=https'
case "$releases" in file://*) proto='=file' ;; esac
fetch() {
  curl -fsSL --proto "$proto" --proto-redir '=https' -o "$2" "$1" || fail "could not download $1"
}

if [ -z "$version" ]; then
  # The latest release redirects to its tag page, which names the version.
  latest="$(curl -fsSLI --proto '=https' -o /dev/null -w '%{url_effective}' "$releases/latest")" ||
    fail "could not find the latest release; pass --version"
  version="${latest##*/v}"
fi
case "$version" in
  *[!0-9.]* | "") fail "not a version: $version" ;;
esac

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
fetch "$releases/download/v$version/SHA256SUMS" "$work/SHA256SUMS"
asset="nudge_${version}_${os}_${arch}.tar.gz"
want="$(awk -v a="$asset" '$2 == a { print $1 }' "$work/SHA256SUMS")"
[ -n "$want" ] || fail "release v$version has no $asset; install 0.4.0 or older with the install.sh of its own tag"
fetch "$releases/download/v$version/$asset" "$work/$asset"
got="$(sha "$work/$asset")"
[ "$got" = "$want" ] || fail "$asset does not match the release SHA256SUMS (want $want, got $got); nothing was installed"

# Every binary is unpacked before any is installed, so a failure installs nothing.
mkdir "$work/bin"
# shellcheck disable=SC2086 # The names are a list, and each one was checked above.
tar -xzf "$work/$asset" -C "$work/bin" $servers || fail "could not unpack $asset; nothing was installed"
mkdir -p "$dir"
for server in $servers; do
  chmod 755 "$work/bin/$server"
  # The rename replaces a running binary safely and never leaves half a file.
  cp "$work/bin/$server" "$dir/.$server.partial"
  mv -f "$dir/.$server.partial" "$dir/$server"
  echo "installed $server $version in $dir"
done

case ":${PATH}:" in
  *":$dir:"*) ;;
  *) echo "add $dir to PATH, for example with this line in your shell profile: export PATH=\"$dir:\$PATH\"" ;;
esac
