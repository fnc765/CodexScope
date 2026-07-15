#!/usr/bin/env bash
set -euo pipefail

VERSION="${VERSION:-$(tr -d '\r\n' < VERSION)}"
BUILD_DATE="${BUILD_DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
COMMIT="${COMMIT:-source-build}"
OUT="${OUT:-dist}"

mkdir -p "$OUT"
go test -count=1 ./...
go vet ./...

COMMON="-s -w -buildid= -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.buildDate=${BUILD_DATE}"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
  -ldflags="${COMMON} -H=windowsgui" \
  -o "${OUT}/CodexScope-v${VERSION}-windows-x64.exe" .
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
  -ldflags="${COMMON}" \
  -o "${OUT}/CodexScope-v${VERSION}-windows-x64-console.exe" .

(
  cd "$OUT"
  sha256sum "CodexScope-v${VERSION}-windows-x64.exe" \
            "CodexScope-v${VERSION}-windows-x64-console.exe" > SHA256SUMS.txt
)
