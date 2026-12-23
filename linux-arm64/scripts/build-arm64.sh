#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${VERSION:-1.0.0}"
COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo unknown)"
mkdir -p release
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
  go build -trimpath -buildvcs=false \
  -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
  -o release/campusguard-linux-arm64 ./cmd/campusguard
( cd release && sha256sum campusguard-linux-arm64 > campusguard-linux-arm64.sha256 )
file release/campusguard-linux-arm64 || true
# Backwards-compatible wrapper: full multi-platform builds use scripts/build-all.sh.

