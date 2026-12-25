#!/usr/bin/env bash
# Builds the binaries of one release (the nudge CLI and the MCP servers) for every supported system, from any machine.
# Usage: scripts/build_release.sh VERSION OUTDIR
# Writes one archive per target to OUTDIR, nudge_VERSION_OS_ARCH.tar.gz (.zip for Windows), and
# SHA256SUMS. Each archive has the binaries under their plain names (nudge, git-mcp,
# filesystem-mcp, with .exe on Windows) and LICENSE. install.sh and install.ps1 download these names.
set -euo pipefail
cd "$(dirname "$0")/.."

version="${1:?usage: scripts/build_release.sh VERSION OUTDIR}"
out="${2:?usage: scripts/build_release.sh VERSION OUTDIR}"
servers=(nudge git-mcp filesystem-mcp)
targets=(linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64)

mkdir -p "$out"
out="$(cd "$out" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# The files in a tar.gz belong to root, not to the user of the build machine. The tar of macOS has
# other names for these options, and adds its own metadata files unless COPYFILE_DISABLE is set.
export COPYFILE_DISABLE=1
owner=(--uid 0 --gid 0)
case "$(tar --version)" in *GNU*) owner=(--owner=0 --group=0 --numeric-owner) ;; esac

archives=()
for target in "${targets[@]}"; do
  goos="${target%/*}"
  goarch="${target#*/}"
  ext=""
  [ "$goos" = windows ] && ext=".exe"
  name="nudge_${version}_${goos}_${goarch}"
  mkdir "$work/$name"
  cp LICENSE "$work/$name/LICENSE"
  files=(LICENSE)
  for server in "${servers[@]}"; do
    # CGO is off, so one Linux runner builds every target; -trimpath keeps local paths out.
    (CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
      go build -trimpath -ldflags "-s -w -X main.version=$version" \
      -o "$work/$name/$server$ext" "./cmd/$server")
    files+=("$server$ext")
  done
  if [ "$goos" = windows ]; then
    archive="$name.zip"
    rm -f "$out/$archive"
    (cd "$work/$name" && zip -q -X "$out/$archive" "${files[@]}")
  else
    archive="$name.tar.gz"
    tar -czf "$out/$archive" "${owner[@]}" -C "$work/$name" "${files[@]}"
  fi
  archives+=("$archive")
done

(cd "$out" && shasum -a 256 "${archives[@]}" > SHA256SUMS)
echo "built ${#archives[@]} archives in $out"
