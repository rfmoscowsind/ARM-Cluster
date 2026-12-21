# Lab MVP, not production-ready

This branch implements an initial vertical slice: Go agent, HTTPS telemetry ingestion, SQLite raw history, Vue dashboard and key-pinned non-root SSH console with a short-lived ticket. Admin/viewer credentials are high-entropy random tokens configured as SHA-256 hashes; MFA, full audit durability, rollups, alerts, service metrics, enrollment UX, SSE and production release gates remain unfinished. Do not expose the lab to the internet. No root console. A valid trusted TLS certificate and per-node credentials are mandatory. Never commit actual network configuration, passwords, keys or tokens.

Build: go mod tidy; go test ./...; go build ./cmd/hub; CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./cmd/agent; cd web && npm install && npm run build. Dependency lock files must be committed before release. Hub accepts a config JSON (see Go Config and Node); agent accepts a config JSON with node, url, token_file and ca_file. Install with dedicated users and restrict file permissions. For laboratory use only until acceptance.

Design choice: custom Go slice to establish a single data path and exact API, not a performance comparison against Beszel. No historical telemetry or raw secrets stored on the STB. No hypervisor, no agent shell RPC, no automatic package updates. Raw history limited to 7 days; dashboard displays recent one-hour series only. Initial eMMC read is best effort and unsupported/missing sensors stay unavailable.

Rollback: stop and disable only the newly installed manager/agent units; revoke only the panel-specific keys and credentials; preserve backups and existing SSH/production DNS configurations. No live deployment has been validated by this commit alone.
