<script setup lang="ts">
import {computed} from 'vue'
import Icon from './Icon.vue'
import HistoryChart from './HistoryChart.vue'
import {storageHealth,agentVersionLabel,agentUpdateState} from './telemetry'

type NodeRow = {agent_release?:any;agent_checked_hash?:string;root_management_ready?:boolean;id:string;name:string;address:string;board_model?:string;soc_model?:string;cpu_topology?:string;state:string;sample?:any;received?:number;alerts?:any[]}
const props = defineProps<{
  nodes: NodeRow[]
  history: any[]
  start: number
  end: number
  step: number
  loading: boolean
  range: string
  events: any[]
  alerts: any[]
}>()
const emit = defineEmits<{
  select: [id:string]
  range: [value:string]
  openEvents: []
  openAlerts: []
  manage: [view:string]
}>()
const ranges = ['1h','24h','7d','30d','90d','1y']
const fresh = computed(()=>props.nodes.filter(n=>n.state==='fresh'))
const activeAlerts = computed(()=>props.alerts.filter(a=>!a.resolved))
const num = (v:any,unit='') => typeof v==='number'&&Number.isFinite(v) ? v.toFixed(1)+unit : '—'
const bytes = (v:any) => typeof v!=='number'||!Number.isFinite(v) ? '—' : v>=1073741824?(v/1073741824).toFixed(2)+' GiB':v>=1048576?(v/1048576).toFixed(0)+' MiB':v>=1024?(v/1024).toFixed(0)+' KiB':v+' B'
const freq = (v:any) => typeof v!=='number'||!Number.isFinite(v)||v<=0 ? '—' : v>=1e9?(v/1e9).toFixed(2)+' GHz':(v/1e6).toFixed(0)+' MHz'
const ioRate = (v:any) => typeof v!=='number'||!Number.isFinite(v) ? '—' : v>=1048576?(v/1048576).toFixed(2)+' MiB/s':v>=1024?(v/1024).toFixed(0)+' KiB/s':v.toFixed(0)+' B/s'
const ratio = (a:any,b:any) => typeof a==='number'&&typeof b==='number'&&b>0 ? Math.max(0,Math.min(100,100*a/b)) : null
const pct = (a:any,b:any) => ratio(a,b)===null?'—':num(ratio(a,b),'%')
const wear = storageHealth
const fleetCores = computed(()=>fresh.value.reduce((sum,node)=>sum+(node.sample?.cores||0),0))
const fleetCpu = computed(()=>fleetCores.value&&fresh.value.every(n=>typeof n.sample?.cpu==='number')?fresh.value.reduce((sum,node)=>sum+(node.sample?.cpu||0)*(node.sample?.cores||0),0)/fleetCores.value:null)
const fleetRam = computed(()=>fresh.value.reduce((sum,node)=>sum+(node.sample?.ram_total||0),0))
const fleetRamUsed = computed(()=>fresh.value.reduce((sum,node)=>sum+(node.sample?.ram_used||0),0))
const fleetDisk = computed(()=>fresh.value.reduce((sum,node)=>sum+(node.sample?.disk_total||0),0))
const fleetDiskUsed = computed(()=>fresh.value.reduce((sum,node)=>sum+(node.sample?.disk_used||0),0))
const fleetDiskAvailable = computed(()=>fresh.value.length&&fresh.value.every(n=>typeof n.sample?.disk_available==='number')?fresh.value.reduce((sum,n)=>sum+n.sample.disk_available,0):null)
const physicalEMMC = computed(()=>fresh.value.length&&fresh.value.every(n=>typeof n.sample?.emmc_bytes==='number')?fresh.value.reduce((sum,n)=>sum+n.sample.emmc_bytes,0):null)
const fleetRx = computed(()=>fresh.value.length&&fresh.value.every(node=>typeof node.sample?.rx==='number')?fresh.value.reduce((sum,node)=>sum+node.sample.rx,0):null)
const fleetTx = computed(()=>fresh.value.length&&fresh.value.every(node=>typeof node.sample?.tx==='number')?fresh.value.reduce((sum,node)=>sum+node.sample.tx,0):null)
const aggregate=(key:string)=>fresh.value.length&&fresh.value.every(n=>typeof n.sample?.[key]==='number')?fresh.value.reduce((v,n)=>v+n.sample[key],0):null
const fleetFreq=computed(()=>{const v=aggregate('cpu_freq_hz');return v===null?null:v/fresh.value.length})
const fleetTemp=computed(()=>{const v=aggregate('temp');return v===null?null:v/fresh.value.length})
const cooling=computed(()=>fresh.value.reduce((v,n)=>{for(const c of n.sample?.cooling||[]){v.total++;if(c.current>0)v.active++}return v},{active:0,total:0}))
const fleetHealth = computed(()=>{
  const counts={good:0,warn:0,bad:0,muted:0}
  for(const node of props.nodes){const tone=wear(node.sample).tone as keyof typeof counts;counts[tone]++}
  return counts
})
const versions = computed(()=>[...new Set(fresh.value.map(node=>node.sample?.agent_version).filter((value:any)=>typeof value==='string'&&value.length))])
const versionLabel = computed(()=>!fresh.value.length?'Not reported':versions.value.length===1&&fresh.value.every(n=>n.sample?.agent_version===versions.value[0])?versions.value[0]:versions.value.length?'Mixed versions':'Unversioned')
const latestRelease = computed(()=>props.nodes.find(n=>n.agent_release?.ready)?.agent_release)
const updatesReady = computed(()=>fresh.value.filter(n=>agentUpdateState(n).eligible).length)
const updatesBlocked = computed(()=>fresh.value.filter(n=>agentUpdateState(n).text.startsWith('Blocked')).length)
const lastUpdate = computed(()=>Math.max(0,...fresh.value.map(node=>node.sample?.at||0)))
const nodeName = (id:string) => props.nodes.find(node=>node.id===id)?.name||id
const agentState = (node:NodeRow) => node.state==='fresh'?'Reporting':node.state==='stale'?'Stale':'Offline'
const activeAlertCount = computed(()=>activeAlerts.value.length)
const pendingUpdateLabel = computed(()=>latestRelease.value?(updatesReady.value+' ready · '+updatesBlocked.value+' blocked'):'No release staged')
</script>

<template>
<div class="fleet-dashboard compact-fleet">
 <section class="panel resource-panel">
  <div class="panel-head"><div><h2>Cluster resources</h2><small>{{fresh.length}} / {{nodes.length}} nodes reporting · fresh samples only</small></div><span class="quiet">Last sample {{lastUpdate?new Date(lastUpdate).toLocaleTimeString(undefined,{hour12:false}):'—'}}</span></div>
  <div class="overview-metrics">
   <div class="overview-metric"><div class="overview-label"><Icon name="system"/>CPU</div><div class="overview-value"><span>{{fleetCores}} cores</span> <b>{{num(fleetCpu,'%')}}</b></div><div class="meter"><i :style="{width:(fleetCpu??0)+'%'}"></i></div><small>Core-weighted utilization</small></div>
   <div class="overview-metric"><div class="overview-label"><Icon name="storage"/>Memory</div><div class="overview-value">{{bytes(fleetRam)}} <b>{{pct(fleetRamUsed,fleetRam)}}</b></div><div class="meter"><i :style="{width:(ratio(fleetRamUsed,fleetRam)??0)+'%'}"></i></div><small>{{bytes(fleetRamUsed)}} used · {{bytes(Math.max(0,fleetRam-fleetRamUsed))}} available</small></div>
   <div class="overview-metric"><div class="overview-label"><Icon name="disk"/>Root storage</div><div class="overview-value">{{bytes(fleetDisk)}} <b>{{pct(fleetDiskUsed,fleetDisk)}}</b></div><div class="meter"><i :class="{warning:(ratio(fleetDiskUsed,fleetDisk)??0)>=85,hot:(ratio(fleetDiskUsed,fleetDisk)??0)>=95}" :style="{width:(ratio(fleetDiskUsed,fleetDisk)??0)+'%'}"></i></div><small>{{bytes(fleetDiskUsed)}} used · {{bytes(fleetDiskAvailable??Math.max(0,fleetDisk-fleetDiskUsed))}} {{fleetDiskAvailable===null?'free incl. reserved':'available'}}</small><small v-if="physicalEMMC!==null">Physical eMMC {{bytes(physicalEMMC)}}</small></div>
   <div class="overview-metric"><div class="overview-label"><Icon name="network"/>Network · aggregate</div><div class="overview-value"><span>{{fleetRx===null?'—':num(fleetRx/1e6,' Mb/s')}} ↓</span><b>{{fleetTx===null?'—':num(fleetTx/1e6,' Mb/s')}} ↑</b></div><small>RX / TX · non-loopback interfaces</small></div>
  </div>
  <div class="overview-metrics hardware-strip" aria-label="Live hardware telemetry">
 <div class="overview-metric" title="Average current CPU frequency reported by the fresh-node cohort; compare with each node's maximum."><div class="hardware-line"><small>Average CPU frequency</small><strong>{{freq(fleetFreq)}}</strong></div><small>Mean reported policy frequency</small></div>
 <div class="overview-metric" title="Short-window block-device read/write throughput. Zero B/s can simply mean the storage is idle."><div class="hardware-line"><small>Disk I/O</small><strong>{{ioRate(aggregate('disk_read_bps'))}} read</strong></div><small>{{ioRate(aggregate('disk_write_bps'))}} write</small></div>
 <div class="overview-metric" title="Mean CPU/SoC sensor temperature. Cooling state counts are kernel cooling requests, not fan count or a direct throttling counter."><div class="hardware-line"><small>Mean temperature</small><strong>{{num(fleetTemp,' °C')}}</strong></div><small>Cooling {{cooling.active}} / {{cooling.total}} active</small></div>
 <div class="overview-metric" title="Combined 1/5/15-minute load averages across fresh nodes. Compare each node's load with its own core count."><div class="hardware-line"><small>Load · 1 / 5 / 15 min</small><strong>{{num(aggregate('load'))}} / {{num(aggregate('load5'))}} / {{num(aggregate('load15'))}}</strong></div><small>{{aggregate('processes_running')??'—'}} / {{aggregate('processes_total')??'—'}} processes · swap {{bytes(aggregate('swap_used'))}} / {{bytes(aggregate('swap_total'))}}</small></div>
 </div></section>
 <div class="fleet-middle-grid">
  <section class="panel inventory-panel">
   <div class="panel-head"><div><h2>Node inventory</h2></div><span class="quiet">{{nodes.length}} registered</span></div>
   <div class="tablewrap"><table class="fleet-table"><thead><tr><th>Node</th><th>Status</th><th>CPU</th><th>RAM</th><th title="Root filesystem capacity; separate from eMMC flash endurance.">Storage</th><th title="CPU/SoC thermal sensor, not ambient temperature.">Temperature</th><th title="Current CPU cpufreq policy frequency.">Frequency</th><th title="eMMC EXT_CSD endurance estimate and reserved-block status.">eMMC wear</th><th>Agent</th></tr></thead>
    <tbody><tr v-for="node in nodes" :key="node.id">
     <td><button class="link node-link" @click="emit('select',node.id)"><Icon name="node"/>{{node.name}}</button><small v-if="node.soc_model||node.cpu_topology" class="node-hardware" :title="[node.board_model,node.soc_model,node.cpu_topology].filter(Boolean).join(' · ')">{{[node.soc_model,node.cpu_topology].filter(Boolean).join(' · ')}}</small><small class="node-address" :title="[node.board_model,node.address].filter(Boolean).join(' · ')">{{node.address}}</small></td>
     <td><span class="state"><span class="dot" :class="node.state==='fresh'?'good':node.state==='stale'?'warn':node.state==='offline telemetry'?'bad':'muted'"></span>{{node.state==='fresh'?'Online':node.state==='stale'?'Stale':node.state==='never seen'?'Never seen':'Offline'}}</span></td>
     <td>{{num(node.sample?.cpu,'%')}}</td>
     <td>{{pct(node.sample?.ram_used,node.sample?.ram_total)}}</td><td>{{pct(node.sample?.disk_used,node.sample?.disk_total)}}</td>
     <td>{{num(node.sample?.temp,' °C')}}</td>
     <td>{{freq(node.sample?.cpu_freq_hz)}}</td>
     <td :title="wear(node.sample).details"><span class="state" :class="'text-'+wear(node.sample).tone"><span class="dot" :class="wear(node.sample).tone"></span>{{wear(node.sample).text}}</span></td>
     <td><span class="state"><span class="dot" :class="node.state==='fresh'?'good':'warn'"></span>{{agentState(node)}}</span><small :title="agentUpdateState(node).text">{{agentVersionLabel(node)}}</small></td>
    </tr><tr v-if="!nodes.length"><td colspan="9" class="empty-cell">No registered nodes</td></tr></tbody>
   </table></div>
  </section>

  <section class="panel fleet-health-panel">
   <div class="panel-head"><div><h2>Fleet health</h2></div><span class="quiet">{{fresh.length}} / {{nodes.length}} online</span></div>
   <div class="fleet-health-list">
    <div><span><Icon name="node"/>Nodes</span><strong>{{fresh.length}} / {{nodes.length}} online</strong></div>
    <div><span><Icon name="agent"/>Agent version</span><strong :title="'Latest release: '+(latestRelease?.version||'Not staged')">{{versionLabel}}<small class="fleet-release-caption">Latest: {{latestRelease?.version||(latestRelease?.ready?'Unversioned':'Not staged')}}</small></strong></div>
    <div><span><Icon name="refresh"/>Pending updates</span><strong>{{pendingUpdateLabel}}</strong></div>
    <div><span><Icon name="disk"/>eMMC wear health</span><strong><i class="text-good">{{fleetHealth.good}} normal</i> / <i class="text-warn">{{fleetHealth.warn}} warning</i> / <i class="text-bad">{{fleetHealth.bad}} critical</i> / <i class="text-muted">{{fleetHealth.muted}} unknown</i></strong></div>
   </div>
   <div class="fleet-health-note">Lifetime A/B are 10% wear bands; Pre-EOL tracks reserved blocks. Hover eMMC status for detail.</div>
   <button class="text-button" @click="emit('openAlerts')">Review {{activeAlertCount}} active alerts <Icon name="right"/></button>
  </section>
 </div>

 <section class="panel monitoring-panel compact-node-history">
  <div class="panel-head"><div><h2>Historical monitoring</h2><small>Persisted samples · shared time range</small></div>
   <div class="ranges" aria-label="History range"><button v-for="item in ranges" :key="item" :aria-pressed="range===item" @click="emit('range',item)">{{item}}</button></div>
  </div>
  <div class="monitoring-grid">
   <section class="monitor-chart"><div class="monitor-chart-head"><strong>CPU &amp; memory utilization</strong><small>Current fresh-node cohort · capacity weighted</small></div><HistoryChart compact mode="resource" :points="history" :start="start" :end="end" :step="step" :loading="loading"/></section>
   <section class="monitor-chart"><div class="monitor-chart-head"><strong>Temperature by node</strong><small>Separate series for each reporting STB</small></div><HistoryChart compact mode="temperature" :nodes="fresh" :points="history" :start="start" :end="end" :step="step" :loading="loading"/></section>
   <section class="monitor-chart"><div class="monitor-chart-head"><strong>Network throughput · aggregate</strong><small>RX download / TX upload</small></div><HistoryChart compact mode="network" :points="history" :start="start" :end="end" :step="step" :loading="loading"/></section>
   <section class="monitor-chart"><div class="monitor-chart-head"><strong>CPU frequency &amp; disk I/O · aggregate</strong><small>Average frequency / summed read-write rates</small></div><HistoryChart compact mode="hardware" :points="history" :start="start" :end="end" :step="step" :loading="loading"/></section>
  </div><p class="compact-history-note">Missing samples remain gaps · {{step>=60000?'Bucket averages':(step/1000)+'-second buckets'}} · current fresh-node cohort</p>
 </section>

 <section class="panel workflow-panel"><div class="panel-head"><h2>Fleet management</h2><span class="quiet">Operator controls</span></div><div class="fleet-management-links"><button @click="emit('manage','Agent Management')"><Icon name="agent"/>Agent management</button><button @click="emit('manage','Provisioning')"><Icon name="node"/>Provisioning</button><button @click="emit('manage','SSH Keys')"><Icon name="system"/>Root SSH keys</button><button @click="emit('manage','Tasks')"><Icon name="tasks"/>Fleet tasks</button></div><p class="compact-history-note">Privileged operations require verified root management credentials, explicit confirmation and task verification.</p></section>

 <div class="bottom-grid">
  <section class="panel"><div class="panel-head"><div><h2>Active alerts</h2><small>Current conditions across the fleet</small></div><span class="quiet">{{activeAlertCount}} active</span></div>
   <div v-if="!activeAlerts.length" class="empty-cell">No active alerts reported</div>
   <div v-for="alert in activeAlerts.slice(0,6)" :key="alert.id" class="alert-row"><span class="alert-icon" :class="'text-'+(alert.severity==='critical'?'bad':'warn')"><Icon name="alerts"/></span><div><strong>{{alert.message}}</strong><small>{{nodeName(alert.node)}} · {{alert.severity}} · {{alert.ack_at?'Acknowledged':'Active'}}</small></div><button class="row-action" @click="emit('select',alert.node)">Open node <Icon name="right"/></button></div>
  </section>
  <section class="panel"><div class="panel-head"><div><h2>Recent events</h2><small>Latest manager activity</small></div><button class="text-button" @click="emit('openEvents')">View all {{events.length}} <Icon name="right"/></button></div>
   <div class="tablewrap"><table class="compact-table"><thead><tr><th>Time</th><th>Event</th><th>Node</th></tr></thead><tbody><tr v-for="(event,index) in events.slice(0,6)" :key="index"><td>{{new Date(event.at).toLocaleTimeString(undefined,{hour12:false})}}</td><td>{{event.kind}}</td><td>{{event.node?nodeName(event.node):'—'}}</td></tr><tr v-if="!events.length"><td colspan="3" class="empty-cell">No events</td></tr></tbody></table></div>
  </section>
 </div>
</div>
</template>
