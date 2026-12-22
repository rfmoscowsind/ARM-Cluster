<script setup lang="ts">
import {computed} from 'vue'
import Icon from './Icon.vue'
import HistoryChart from './HistoryChart.vue'

type NodeRow = {id:string;name:string;address:string;state:string;sample?:any;received?:number;alerts?:any[]}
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
const wear = (sample:any) => {
  const codes=String(sample?.lifetime||'').trim().split(/\s+/)
  const values=codes.map((value:string)=>/^0x[0-9a-f]{1,2}$/i.test(value)?parseInt(value,16):NaN)
  const pre=/^0x[0-9a-f]{1,2}$/i.test(sample?.pre_eol||'')?parseInt(sample.pre_eol,16):NaN
  const max=Math.max(...values.filter((value:number)=>value>=1&&value<=11))
  if(max===11||pre===3)return {text:max===11?'Endurance exceeded':'Pre-EOL urgent',tone:'bad'}
  if(max===10||pre===2)return {text:max===10?'High wear':'Pre-EOL warning',tone:'warn'}
  if(values.length===2&&values.every((value:number)=>value>=1&&value<=9)&&pre===1)return {text:'Normal',tone:'good'}
  return {text:'Unavailable',tone:'muted'}
}
const fleetCores = computed(()=>fresh.value.reduce((sum,node)=>sum+(node.sample?.cores||0),0))
const fleetCpu = computed(()=>fleetCores.value&&fresh.value.every(n=>typeof n.sample?.cpu==='number')?fresh.value.reduce((sum,node)=>sum+(node.sample?.cpu||0)*(node.sample?.cores||0),0)/fleetCores.value:null)
const fleetRam = computed(()=>fresh.value.reduce((sum,node)=>sum+(node.sample?.ram_total||0),0))
const fleetRamUsed = computed(()=>fresh.value.reduce((sum,node)=>sum+(node.sample?.ram_used||0),0))
const fleetDisk = computed(()=>fresh.value.reduce((sum,node)=>sum+(node.sample?.disk_total||0),0))
const fleetDiskUsed = computed(()=>fresh.value.reduce((sum,node)=>sum+(node.sample?.disk_used||0),0))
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
const versionLabel = computed(()=>versions.value.length===1?versions.value[0]:versions.value.length?'Mixed versions':'Version not reported')
const lastUpdate = computed(()=>Math.max(0,...fresh.value.map(node=>node.sample?.at||0)))
const nodeName = (id:string) => props.nodes.find(node=>node.id===id)?.name||id
const agentState = (node:NodeRow) => node.state==='fresh'?'Reporting':node.state==='stale'?'Stale':'Offline'
const activeAlertCount = computed(()=>activeAlerts.value.length)
const pendingUpdateLabel = computed(()=> 'Not managed by this UI yet')
</script>

<template>
<div class="fleet-dashboard">
 <section class="panel resource-panel">
  <div class="panel-head"><div><h2>Cluster resources</h2><small>Live aggregate from fresh nodes · {{fresh.length}} / {{nodes.length}} reporting</small></div><span class="quiet">Last sample {{lastUpdate?new Date(lastUpdate).toLocaleTimeString(undefined,{hour12:false}):'—'}}</span></div>
  <div class="overview-metrics">
   <div class="overview-metric"><div class="overview-label"><Icon name="system"/>CPU</div><div class="overview-value"><span>{{fleetCores}} cores</span> <b>{{num(fleetCpu,'%')}}</b></div><div class="meter"><i :style="{width:(fleetCpu??0)+'%'}"></i></div><small>Core-weighted utilization</small></div>
   <div class="overview-metric"><div class="overview-label"><Icon name="storage"/>Memory</div><div class="overview-value">{{bytes(fleetRam)}} <b>{{pct(fleetRamUsed,fleetRam)}}</b></div><div class="meter"><i :style="{width:(ratio(fleetRamUsed,fleetRam)??0)+'%'}"></i></div><small>{{bytes(fleetRamUsed)}} used · {{bytes(Math.max(0,fleetRam-fleetRamUsed))}} available</small></div>
   <div class="overview-metric"><div class="overview-label"><Icon name="disk"/>Root storage</div><div class="overview-value">{{bytes(fleetDisk)}} <b>{{pct(fleetDiskUsed,fleetDisk)}}</b></div><div class="meter"><i :class="{warning:(ratio(fleetDiskUsed,fleetDisk)??0)>=85,hot:(ratio(fleetDiskUsed,fleetDisk)??0)>=95}" :style="{width:(ratio(fleetDiskUsed,fleetDisk)??0)+'%'}"></i></div><small>{{bytes(fleetDiskUsed)}} used · {{bytes(Math.max(0,fleetDisk-fleetDiskUsed))}} available</small></div>
   <div class="overview-metric"><div class="overview-label"><Icon name="network"/>Network · aggregate</div><div class="overview-value"><span>{{fleetRx===null?'—':num(fleetRx/1e6,' Mb/s')}} ↓</span><b>{{fleetTx===null?'—':num(fleetTx/1e6,' Mb/s')}} ↑</b></div><div class="network-meter"><span>{{fresh.length}} nodes</span><span>RX / TX</span></div><small>Last reported throughput · non-loopback interfaces</small></div>
  </div>
 </section>

 <section class="panel"><div class="panel-head"><h2>Live hardware telemetry</h2><span class="quiet">Fresh nodes only</span></div>
 <div class="overview-metrics hardware-strip">
 <div class="overview-metric"><small>Average CPU frequency</small><div class="overview-value">{{freq(fleetFreq)}}</div><small>Mean reported policy frequency</small></div>
 <div class="overview-metric"><small>Disk read / write</small><div class="overview-value">{{ioRate(aggregate('disk_read_bps'))}} read</div><small>{{ioRate(aggregate('disk_write_bps'))}} write</small></div>
 <div class="overview-metric"><small>Mean temperature</small><div class="overview-value">{{num(fleetTemp,' °C')}}</div><small>Cooling {{cooling.active}} / {{cooling.total}} active</small></div>
 <div class="overview-metric"><small>Load · 1 / 5 / 15 min</small><div class="overview-value">{{num(aggregate('load'))}} / {{num(aggregate('load5'))}} / {{num(aggregate('load15'))}}</div><small>{{aggregate('processes_running')??'—'}} runnable / {{aggregate('processes_total')??'—'}} processes; swap {{bytes(aggregate('swap_used'))}} / {{bytes(aggregate('swap_total'))}}</small></div>
 </div></section>
 <div class="fleet-middle-grid">
  <section class="panel inventory-panel">
   <div class="panel-head"><div><h2>Node inventory</h2><small>Physical STB fleet · select a node to inspect</small></div><span class="quiet">{{nodes.length}} registered</span></div>
   <div class="tablewrap"><table class="fleet-table"><thead><tr><th>Node</th><th>Status</th><th>CPU</th><th>RAM</th><th>Storage</th><th>Temperature</th><th>Frequency</th><th>eMMC wear</th><th>Agent</th></tr></thead>
    <tbody><tr v-for="node in nodes" :key="node.id">
     <td><button class="link node-link" @click="emit('select',node.id)"><Icon name="node"/>{{node.name}}</button><small class="node-address">{{node.address}}</small></td>
     <td><span class="state"><span class="dot" :class="node.state==='fresh'?'good':node.state==='stale'?'warn':node.state==='offline telemetry'?'bad':'muted'"></span>{{node.state==='fresh'?'Online':node.state==='stale'?'Stale':node.state==='never seen'?'Never seen':'Offline'}}</span></td>
     <td>{{num(node.sample?.cpu,'%')}}</td>
     <td>{{pct(node.sample?.ram_used,node.sample?.ram_total)}}</td><td>{{pct(node.sample?.disk_used,node.sample?.disk_total)}}</td>
     <td>{{num(node.sample?.temp,' °C')}}</td>
     <td>{{freq(node.sample?.cpu_freq_hz)}}</td>
     <td><span class="state" :class="'text-'+wear(node.sample).tone"><span class="dot" :class="wear(node.sample).tone"></span>{{wear(node.sample).text}}</span></td>
     <td><span class="state"><span class="dot" :class="node.state==='fresh'?'good':'warn'"></span>{{agentState(node)}}</span><small>{{node.sample?.agent_version||'Version not reported'}}</small></td>
    </tr><tr v-if="!nodes.length"><td colspan="9" class="empty-cell">No registered nodes</td></tr></tbody>
   </table></div>
  </section>

  <section class="panel fleet-health-panel">
   <div class="panel-head"><div><h2>Fleet health</h2><small>Agent and storage condition</small></div><span class="quiet">{{fresh.length}} / {{nodes.length}} online</span></div>
   <div class="fleet-health-list">
    <div><span><Icon name="node"/>Nodes</span><strong>{{fresh.length}} / {{nodes.length}} online</strong></div>
    <div><span><Icon name="agent"/>Agent build</span><strong>{{versionLabel}}</strong></div>
    <div><span><Icon name="refresh"/>Pending updates</span><strong>{{pendingUpdateLabel}}</strong></div>
    <div><span><Icon name="disk"/>eMMC wear health</span><strong><i class="text-good">{{fleetHealth.good}} normal</i> / <i class="text-warn">{{fleetHealth.warn}} warning</i> / <i class="text-bad">{{fleetHealth.bad}} critical</i></strong></div>
   </div>
   <div class="fleet-health-note">Health reflects reported telemetry; a fresh heartbeat does not guarantee every service is healthy.</div>
   <button class="text-button" @click="emit('openAlerts')">Review {{activeAlertCount}} active alerts <Icon name="right"/></button>
  </section>
 </div>

 <section class="panel monitoring-panel">
  <div class="panel-head"><div><h2>Historical monitoring</h2><small>Persisted samples only · gaps are preserved when data is missing</small></div>
   <div class="ranges" aria-label="History range"><button v-for="item in ranges" :key="item" :aria-pressed="range===item" @click="emit('range',item)">{{item}}</button></div>
  </div>
  <div class="monitoring-grid">
   <section class="monitor-chart"><div class="monitor-chart-head"><strong>CPU &amp; memory utilization</strong><small>Current fresh-node cohort · capacity weighted</small></div><HistoryChart mode="resource" :points="history" :start="start" :end="end" :step="step" :loading="loading"/></section>
   <section class="monitor-chart"><div class="monitor-chart-head"><strong>Temperature by node</strong><small>Separate series for each reporting STB</small></div><HistoryChart mode="temperature" :nodes="fresh" :points="history" :start="start" :end="end" :step="step" :loading="loading"/></section>
   <section class="monitor-chart"><div class="monitor-chart-head"><strong>Network throughput · aggregate</strong><small>RX download / TX upload</small></div><HistoryChart mode="network" :points="history" :start="start" :end="end" :step="step" :loading="loading"/></section>
   <section class="monitor-chart"><div class="monitor-chart-head"><strong>CPU frequency &amp; disk I/O · aggregate</strong><small>Average frequency / summed read-write rates</small></div><HistoryChart mode="hardware" :points="history" :start="start" :end="end" :step="step" :loading="loading"/></section>
  </div>
 </section>

 <section class="panel workflow-panel">
  <div class="panel-head"><div><h2>Agent &amp; provisioning</h2><small>Controlled fleet operations · no device changes from this preview</small></div><span class="quiet">Workflow design</span></div>
  <div class="workflow-grid">
   <div class="workflow-card">
    <div class="workflow-title"><Icon name="agent"/><div><strong>Agent rollout</strong><small>Update telemetry agents with staged verification</small></div><span class="workflow-state">Planned</span></div>
    <ol class="workflow-steps"><li>Stage signed artifact</li><li>Verify checksum</li><li>Canary on one node</li><li>Health validation</li><li>Rollback if needed</li></ol>
    <div class="workflow-foot"><span>Current versions are shown only when reported by the agent.</span><button disabled title="Secure rollout API is not implemented yet">Rollout unavailable</button></div>
   </div>
   <div class="workflow-card">
    <div class="workflow-title"><Icon name="node"/><div><strong>Provision new STB</strong><small>Enroll a physical unit into ARM Cluster</small></div><span class="workflow-state">Planned</span></div>
    <ol class="workflow-steps"><li>One-time enrollment</li><li>Identity &amp; host-key verification</li><li>Hardware &amp; eMMC check</li><li>Install telemetry agent</li><li>First telemetry received</li><li>Auto-add to resource tree</li></ol>
    <div class="workflow-foot"><span>Existing SSH identities and device passwords are not reused as enrollment tokens.</span><button disabled title="Enrollment API is not implemented yet">Provision unavailable</button></div>
   </div>
  </div>
 </section>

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
