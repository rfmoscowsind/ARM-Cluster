# ARM Manager lab acceptance

This is a feature-branch lab candidate, not a production release. No live hub
deployment, live STB enrollment, or production SSH acceptance is implied.

## Implemented source

- Go ARM64 agent with HTTPS push, scoped CA trust, CPU/memory/load/uptime,
  temperature, non-loopback aggregate network rates, root filesystem and
  best-effort eMMC indicators. Fixed read-only systemd service collection.
  No command channel or persistent telemetry spool on the agent.
- Go hub, per-node high-entropy hashed credentials, atomic duplicate-safe raw
  samples, sequence and freshness checks, last-known inventory, SQLite WAL,
  weighted minute/hour aggregates and deduplicated alert history.
- Raw retention 7d; minute retention 90d; hourly retention 365d. History
  ranges 1h/24h/7d/30d/90d/1y, bounded bucket counts. Missing values are not
  zero-filled; the first bucket may begin slightly before the requested range.
- Admin/viewer roles, secure cookies, origin checks, optional lab admin TOTP
  with durable replay protection. Acknowledgment is admin-only, separate
  from resolution; missing measurements do not imply recovery.
- Non-root SSH console with pinned host key, one-use ticket, fresh admin
  credential confirmation, bounded setup/session lifetime, PTY resize and
  logout revocation. Console target is server-side inventory, not client input.
- Vue 3 node tree, overview, summary, console, system, storage, network,
  services, agent, alerts and task history. No production demo values.
- Independent, uninstalled Hermes QA contract in integrations/hermes.

## Repeatable isolated tests

Use a disposable reviewed checkout with no live credentials or device routes.
Go 1.24+, Node.js 20+, Python 3. Run scripts/source-qa.sh with the reviewed
40-character commit SHA as an unprivileged user. The script checks a clean,
formatted checkout, runs Go tests/vet, builds both binaries, installs locked
frontend build dependencies and builds Vue, then runs contract tests.

Optional browser fixture: install Chromium and a pinned playwright-core test
dependency outside the runtime tree. Build web/dist first, then run
ARM_BROWSER_QA=1 NODE_PATH=<test-node-modules> go test -count=1 -run '^TestBrowserQA$' -v ./cmd/hub
in the repository root. The fixture is loopback-only, uses synthetic data and
a temporary HTTPS certificate. Certificate exceptions apply to that browser
fixture only, not to agent or production TLS. The test exercises real frontend
navigation, history ranges, alerts, viewer restrictions, search, mobile layout
and logout. Backend SSH round-trip tests use a loopback mock SSH server and
ephemeral test keys, not live devices.

## Remaining release gates

Live TLS trust, agent enrollment and measured STB footprint, actual SSH
credentials and host-key verification, four-node soak, hardware/sensor
calibration, non-root systemd sandbox compatibility, operational backup
schedule and off-LXC restore, dependency and release security review. MFA
must be enabled and validated before production; the lab permits it to be
omitted. Alert thresholds are simple instantaneous defaults, not calibrated
hysteresis/duration rules. Current history aggregates sums/counts and averages,
not all planned min/max metrics. Live deployment and any worker integration
require independently reviewed authorized procedures. Do not bypass a blocked
operation by using a different agent or shell.

Never commit local configuration, inventory, secrets, certificates, SSH keys
or tokens. Do not expose this lab to the public internet. Preserve existing
DNS and SSH configuration. Roll back only dedicated manager/agent artifacts
and panel-specific credentials using the approved deployment procedure.
