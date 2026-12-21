# ARM Manager fleet observability v2

## Scope

This branch adds a richer Datacenter Summary to the existing Proxmox-inspired workspace. It does not replace the node workspace, change SSH behavior, or add remote execution to the telemetry agent.

## Dashboard

- Cluster totals are calculated from fresh nodes only. CPU utilization is core-weighted; RAM and root filesystem totals are summed from reported capacities.
- Inventory displays each registered node's online/stale/offline state, CPU, RAM, temperature, frequency, eMMC wear and telemetry reporting state.
- Historical monitoring exposes CPU/memory, per-node temperature, aggregate network throughput, and CPU frequency/disk I/O.
- Charts use persisted sample/rollup values only. Missing values remain gaps; no interpolation or mock values are inserted.
- One-point history is shown as a point with an explanatory message, not as a fabricated trend.
- Temperature, frequency and disk I/O historical rollups are introduced as schema version 2. Existing version-1 rollups are upgraded additively. Historical values for newly added metrics begin after the migration; compacted periods are not reconstructed from nonexistent data.
- For long ranges, nullable counts preserve the distinction between an actual zero and a sensor that did not report.

## Agent update workflow

The dashboard describes the intended sequence but does not run updates yet:
1. Stage a pinned, signed/checksummed ARM64 artifact.
2. Verify target architecture, expected current version and artifact digest.
3. Canary one eligible node after health and eMMC review.
4. Install atomically with a root-only backup of binary, config and unit.
5. Restart the agent and verify service state, binary digest and fresh telemetry.
6. Continue node-by-node only after acceptance; abort and restore the previous agent on failure.

Do not roll out to every node simultaneously. The historical inventory shows STB25 eMMC lifetime A/B 0x0b/0x0b (endurance estimate exceeded) and STB28 0x04/0x0a (high wear indicator); verify current wear and backup before selecting a canary. Prefer a healthy, backed-up device and put the highest-wear devices last.

## New-unit provisioning

Provisioning remains a planned workflow, not an enabled button. The eventual flow must use one-time enrollment, a unique node identity and instance ID, pinned SSH host-key verification, hardware/eMMC preflight, per-node telemetry credential issuance, agent installation, first-sample validation, and automatic addition to the resource tree. Do not reuse a dashboard password, SSH private key or another node's token as an enrollment secret.

Existing physical fleet reference: ZTE B860H / Amlogic S905X ARM64; current registered nodes are STB22 (192.168.16.22), STB24 (.24), STB25 (.25) and STB28 (.28). Verify live identity and address before any provisioning action. Do not infer USB3, PCIe, SATA or external-storage support from this inventory.

## Explicitly out of scope

- No STB agent installation/update or restart.
- No device reboot, kernel/bootloader update, or SSH configuration change.
- No new enrollment token, SSH key, password or secret issuance.
- No backend API for fleet rollout or provisioning in this UI-only branch.
- No deployment to CT167 and no merge to main.

## QA gates before deployment

- Go tests, race detector and vet.
- Linux ARM64 agent and amd64 hub builds.
- Vue/Vite production build and dependency audit.
- Browser E2E for 4-node summary, history ranges, gaps, hover/scrub, temperature series, light/dark mode, mobile layout, RBAC and unchanged console lifecycle.
- API tests for version-1 to version-2 history migration, raw/rollup consistency, zero-vs-null semantics and retention.
- Confirm the old CT167 snapshot remains the rollback point; UI-only rollback must not restore the SQLite DB.
