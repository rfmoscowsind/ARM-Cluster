# Fleet management

This release adds one-time LAN enrollment, a separate root-management key inventory, signed ARM64 agent staging, per-node power/restart/update/rollback tasks and a persistent task log. Existing console SSH users and the telemetry-only agent remain separate.

## Operator configuration

Enable fleet_enabled in the hub config, set fleet_subnet to the approved IPv4 LAN and fleet_release_dir to an operator-owned directory. The release directory contains agent, sha256 (one lowercase SHA-256 plus newline), signature (RSA SHA-256 signature of sha256), release.pub (PEM public key), ca.crt, madn-arm-agent.service, madn-arm-rootctl and provision-arm-node.py. Keep the release signing private key outside the hub service account and repository. The manager checks the signature, artifact digest and ARM64 ELF architecture before accepting updates.

## Root authorization

Existing console keys are not implicitly promoted to root. Prepare a distinct per-node key in SSH Keys, or configure an existing operator-owned root_ssh_key and root_ssh_fingerprint in the node configuration. Only the restricted public key line is displayed. Install the reviewed root-owned helper and release public key through an existing authorized root session, append the restricted public key, then use Verify root. Do not weaken SSH policy or replace existing recovery keys. No root shell is exposed. Power operations require an explicit per-node confirmation and admin reauthentication.

## Provision

Reserve an unused node ID and approved LAN address, save the one-time enrollment JSON (0600), and transfer the signed bundle to a fresh physical node. Run provision-arm-node.py as authorized local root, using independently verified CA and release-key fingerprints. A valid source address, one-time code and first authenticated sample are required before registration. Pending enrollment may be canceled. Do not run bootstrap over an existing agent. If installation fails after claiming the code, inspect the device and cancel/recreate the enrollment rather than blindly retrying.

## Safety and scope

The first successful update for a release must be a canary. Updates require normal reported eMMC health and a verified root helper. One task at a time; no automatic retries after uncertain results. Reboot success requires changed boot identity and fresh telemetry. Shutdown reports observed offline telemetry, not proven physical power-off. Power-on, arbitrary service commands, bulk automatic rollout, automatic SSH key rotation/revocation and decommissioning active nodes are not implemented in this release. Existing agents without version reporting remain supported. No live power action or root authorization is part of hub deployment.
