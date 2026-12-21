# MADN ARM Manager

A bare-metal Linux monitoring panel for ARM nodes: Go telemetry agent and hub, Vue 3, SQLite, and a dedicated SSH-key console.

**Lab MVP only.** See [docs/LAB.md](docs/LAB.md) for build, deployment limitations, and rollback. Not a hypervisor. Keep private inventory, tokens, and credentials outside this public repository.

Build with Go 1.24+ and Node.js 20+: `go test ./...`, `go vet ./...`, `go build ./cmd/hub`; build the ARM64 agent with `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./cmd/agent`. Frontend: `cd web && npm ci && npm run build`.
