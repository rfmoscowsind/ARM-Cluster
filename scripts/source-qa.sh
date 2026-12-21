#!/bin/sh
set -eu
# Intended for a disposable non-root checkout; no deployment or device access.
test "$(id -u)" -ne 0
test "$#" -eq 1
case "$1" in *[!0-9a-f]*|"") exit 2;; esac
test "${#1}" -eq 40
test "$(git rev-parse HEAD)" = "$1"
test -z "$(git status --porcelain)"
test -z "$(gofmt -l cmd internal)"
export GOTOOLCHAIN=local
go test -count=1 -mod=readonly ./...
go vet -mod=readonly ./...
mkdir -p bin
go build -mod=readonly -o bin/madn-arm-manager ./cmd/hub
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -mod=readonly -trimpath -ldflags="-s -w" -o bin/madn-arm-agent ./cmd/agent
(cd web; npm ci --ignore-scripts --no-audit --no-fund; npm run build)
python3 -m unittest discover -s integrations/hermes -v
sha256sum bin/madn-arm-manager bin/madn-arm-agent
