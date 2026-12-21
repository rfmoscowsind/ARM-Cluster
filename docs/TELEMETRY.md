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
