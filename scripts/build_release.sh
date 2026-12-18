#!/usr/bin/env bash
# Builds the binaries of one release (the nudge CLI and the MCP servers) for every supported system, from any machine.
# Usage: scripts/build_release.sh VERSION OUTDIR
# Writes one binary per command and target, named COMMAND_VERSION_OS_ARCH (.exe on Windows), and
# SHA256SUMS to OUTDIR. install.sh and install.ps1 download these names.
set -euo pipefail
cd "$(dirname "$0")/.."

version="${1:?usage: scripts/build_release.sh VERSION OUTDIR}"
out="${2:?usage: scripts/build_release.sh VERSION OUTDIR}"
servers=(nudge git-mcp filesystem-mcp)
targets=(linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64)

mkdir -p "$out"
out="$(cd "$out" && pwd)"

for target in "${targets[@]}"; do
  goos="${target%/*}"
  goarch="${target#*/}"
  ext=""
  [ "$goos" = windows ] && ext=".exe"
  for server in "${servers[@]}"; do
    # CGO is off, so one Linux runner builds every target; -trimpath keeps local paths out.
    (CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
      go build -trimpath -ldflags "-s -w -X main.version=$version" \
      -o "$out/${server}_${version}_${goos}_${goarch}$ext" "./cmd/$server")
  done
done

(cd "$out" && shasum -a 256 ./*_"$version"_* | sed 's#  \./#  #' > SHA256SUMS)
echo "built $(grep -c . "$out/SHA256SUMS") binaries in $out"
