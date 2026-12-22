# Armbian telemetry fields

The agent reports kernel-provided values only. Optional fields are omitted when the
running kernel or device does not expose a trustworthy source.

Existing fields remain unchanged for compatibility with older agents:
CPU utilization, RAM/swap, load1, uptime, thermal-zone temperature, root filesystem,
aggregate non-loopback RX/TX, eMMC lifetime/pre-EOL, and selected systemd services.

New optional fields:
- \`load5\`, \`load15\`: Linux \`/proc/loadavg\` five- and fifteen-minute averages.
- \`processes_running\`, \`processes_total\`: runnable and total process counts from
  the fourth \`/proc/loadavg\` token.
- \`cpu_freq_hz\`, \`cpu_max_freq_hz\`, \`cpu_governor\`: average values across
  readable cpufreq policies under \`/sys/devices/system/cpu/cpufreq\`.
- \`disk_read_bps\`, \`disk_write_bps\`: byte rates derived from deltas in
  \`/proc/diskstats\`; partitions and virtual loop/ram/zram/dm/md devices are excluded.
- \`cooling\`: kernel cooling-device current/max state and type from
  \`/sys/class/thermal/cooling_device*\`.

Cooling state is not a thermal-throttling counter. Do not label it as confirmed
throttling. The four current STBs expose no voltage/current/power channels through
\`/sys/class/power_supply\` and no usable GPU devfreq frequency files, so voltage,
amperage, watts and GPU frequency must remain unavailable unless a real sensor is
later exposed and verified.

All new fields are optional and omitted by older agents. The hub accepts both old
and new samples without a database schema migration; raw sample JSON stores the
new fields as they arrive.


## Static hardware identity in node inventory

Static physical hardware identity is operator-maintained inventory metadata, separate from dynamic telemetry. Each configured node may define optional `board_model`, `soc_model`, and `cpu_topology` fields. The hub returns these safe fields through the authenticated node inventory API. Missing metadata is shown as not recorded; the UI does not infer a processor model from CPU core count alone.

The four ZTE B860H nodes were directly checked over SSH on 2026-12-22:
- Device-tree model: `ZTE B860H`; root compatible: `zte,b860h`, `amlogic,p212`.
- CPU info on each node: four processors, ARM implementer `0x41`, CPU part `0xd03` (Cortex-A53).
- SoC inventory identity: Amlogic S905X / Meson GXL platform, consistent with the previously verified P212 board inventory.
- Display form: `Amlogic S905X (Meson GXL)` and `4× Cortex-A53`.

These values are configured per static node after direct device verification. They are not claimed as live agent telemetry. Dynamically enrolled nodes without an operator hardware profile remain unclassified until verified.
