#!/usr/bin/env bash
# Builds the MCP server binaries of one release for every supported system, from any machine.
# Usage: scripts/build_release.sh VERSION OUTDIR
# Writes one archive per server and target (tar.gz, or zip for Windows) and SHA256SUMS to OUTDIR.
set -euo pipefail
cd "$(dirname "$0")/.."

version="${1:?usage: scripts/build_release.sh VERSION OUTDIR}"
out="${2:?usage: scripts/build_release.sh VERSION OUTDIR}"
servers=(git-mcp filesystem-mcp)
targets=(linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64)

mkdir -p "$out"
out="$(cd "$out" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

for target in "${targets[@]}"; do
  goos="${target%/*}"
  goarch="${target#*/}"
  ext=""
  [ "$goos" = windows ] && ext=".exe"
  for server in "${servers[@]}"; do
    name="${server}_${version}_${goos}_${goarch}"
    mkdir -p "$work/$name"
    # CGO is off, so one Linux runner builds every target; -trimpath keeps local paths out.
    (cd mcp && CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
      go build -trimpath -ldflags "-s -w -X main.version=$version" \
      -o "$work/$name/$server$ext" "./cmd/$server")
    cp LICENSE "$work/$name/"
    if [ "$goos" = windows ]; then
      (cd "$work" && zip -qr "$out/$name.zip" "$name")
    else
      tar -C "$work" -czf "$out/$name.tar.gz" "$name"
    fi
  done
done

(cd "$out" && shasum -a 256 ./*.tar.gz ./*.zip | sed 's#  \./#  #' > SHA256SUMS)
echo "built $(ls "$out" | grep -c -v SHA256SUMS) archives in $out"
