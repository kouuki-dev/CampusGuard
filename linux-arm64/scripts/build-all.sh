#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${VERSION:-1.0.0}"
COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo unknown)"
mkdir -p release

build_one() {
  local goos="$1" goarch="$2" out="$3"
  echo "building ${goos}/${goarch} -> ${out}"
  CGO_ENABLED=0 GOOS="${goos}" GOARCH="${goarch}" \
    go build -trimpath -buildvcs=false \
    -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
    -o "${out}" ./cmd/campusguard
  file "${out}" || true
}

build_one linux arm64 release/campusguard-linux-arm64
build_one linux amd64 release/campusguard-linux-amd64
build_one darwin arm64 release/campusguard-darwin-arm64

(
  cd release
  sha256sum campusguard-linux-arm64 > campusguard-linux-arm64.sha256
  sha256sum campusguard-linux-amd64 > campusguard-linux-amd64.sha256
  sha256sum campusguard-darwin-arm64 > campusguard-darwin-arm64.sha256
)
