#!/bin/sh
# Build an immutable ARM64 release from a clean, committed source tree.
set -eu
cd "$(git rev-parse --show-toplevel)"
test -z "$(git status --porcelain --untracked-files=no)"
version=$(cat AGENT_VERSION)
printf '%s\n' "$version" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
commit=$(git rev-parse HEAD)
out=$1
test -n "$out"
mkdir -p "$out"
test ! -e "$out/agent"
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -mod=readonly -trimpath \
 -ldflags="-s -w -X main.agentVersion=$version -X main.agentCommit=$commit" \
 -o "$out/agent" ./cmd/agent
digest=$(sha256sum "$out/agent" | cut -d ' ' -f1)
printf '%s\n' "$digest" > "$out/sha256"
printf '{"version":"%s","commit":"%s","sha256":"%s"}\n' "$version" "$commit" "$digest" > "$out/release.json"
printf 'Agent %s commit=%s sha256=%s\n' "$version" "$commit" "$digest"
