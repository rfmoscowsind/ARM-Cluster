<script setup lang="ts">
import {ref,computed,onMounted,onUnmounted,nextTick} from 'vue'
import {Terminal} from '@xterm/xterm'
import {FitAddon} from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import Icon from './Icon.vue'
import HistoryChart from './HistoryChart.vue'

const views=['Summary','Console','System','Network','Storage','Services','Agent','Alerts']
const ranges=['1h','24h','7d','30d','90d','1y']
const role=ref(''),token=ref(''),otp=ref(''),error=ref(''),nodes=ref<any[]>([]),selected=ref(''),view=ref('Summary'),events=ref<any[]>([]),alertRows=ref<any[]>([]),history=ref<any[]>([])
const range=ref('1h'),windowStart=ref(0),windowEnd=ref(0),bucketStep=ref(5000),search=ref(''),treeOpen=ref(false),tasksOpen=ref(false),firstLoad=ref(true),historyLoading=ref(false),lastRefresh=ref(0),refreshing=ref(false),authBusy=ref(false),booting=ref(true)
const terminalEl=ref<HTMLElement|null>(null),consoleToken=ref(''),consoleState=ref('Disconnected'),consoleError=ref(''),consoleBusy=ref(false)
const filteredNodes=computed(()=>nodes.value.filter(n=>(n.name+' '+n.address).toLowerCase().includes(search.value.trim().toLowerCase())))
const node=computed(()=>nodes.value.find(n=>n.id===selected.value)),sample=computed(()=>node.value?.sample)
const fresh=computed(()=>nodes.value.filter(n=>n.state==='fresh'))
const activeAlerts=computed(()=>alertRows.value.filter(a=>!a.resolved))
const criticalCount=computed(()=>activeAlerts.value.filter(a=>a.severity==='critical').length)
const nodeAlerts=computed(()=>alertRows.value.filter(a=>a.node===selected.value))
const fleetRam=computed(()=>fresh.value.reduce((v,n)=>v+(n.sample?.ram_total||0),0))
const fleetRamUsed=computed(()=>fresh.value.reduce((v,n)=>v+(n.sample?.ram_used||0),0))
const nodeName=(id:string)=>nodes.value.find(n=>n.id===id)?.name||id
let timer:ReturnType<typeof setInterval>|undefined,ws:WebSocket|undefined,term:Terminal|undefined,observer:ResizeObserver|undefined,fitFrame=0,epoch=0,consoleEpoch=0,refreshEpoch=-1

const number=(v:any)=>typeof v==='number'&&Number.isFinite(v)?v:null
const num=(v:any,unit='')=>number(v)==null?'—':v.toFixed(1)+unit
const bytes=(v:any)=>number(v)==null?'—':v>=1073741824?(v/1073741824).toFixed(2)+' GiB':v>=1048576?(v/1048576).toFixed(0)+' MiB':v>=1024?(v/1024).toFixed(0)+' KiB':v+' B'
const ratio=(a:any,b:any)=>number(a)!=null&&number(b)!=null&&b>0?Math.max(0,Math.min(100,100*a/b)):null
const pct=(a:any,b:any)=>num(ratio(a,b),'%')
const stamp=(n:any)=>n?new Date(n).toLocaleString():'Never'
const shortTime=(n:any)=>n?new Date(n).toLocaleTimeString(undefined,{hour12:false}):'—'
const prettyState=(s:string)=>({fresh:'Fresh',stale:'Stale','offline telemetry':'Offline telemetry','never seen':'Never seen'}[s]||s)
const stateClass=(s:string)=>s==='fresh'?'good':s==='stale'?'warn':s==='offline telemetry'?'bad':'muted'
function uptime(n:any){if(number(n)==null)return '—';const d=Math.floor(n/86400),h=Math.floor(n%86400/3600),m=Math.floor(n%3600/60);return (d?d+'d ':'')+h+'h '+m+'m'}
function wear(s:any){
 const codes=String(s?.lifetime||'').trim().split(/\s+/)
 const vals=codes.map(v=>/^0x[0-9a-f]{1,2}$/i.test(v)?parseInt(v,16):NaN)
 const pre=/^0x[0-9a-f]{1,2}$/i.test(s?.pre_eol||'')?parseInt(s.pre_eol,16):NaN
 const max=Math.max(...vals.filter(v=>v>=1&&v<=11))
 if(max===11||pre===3)return {text:max===11?'Endurance exceeded':'Pre-EOL urgent',tone:'bad'}
 if(max===10||pre===2)return {text:max===10?'High wear':'Pre-EOL warning',tone:'warn'}
 if(vals.length===2&&vals.every(v=>v>=1&&v<=9)&&pre===1)return {text:'No wear warning',tone:'good'}
 return {text:'Unavailable',tone:'muted'}
}
class APIError extends Error{constructor(public status:number,message:string){super(message)}}
async function api(path:string,body?:any){
 const r=await fetch('/api/v1/'+path,body===undefined?{}:{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)})
 let d:any
 try{d=await r.json()}catch{throw new APIError(r.status,'Server response unavailable')}
 if(!r.ok)throw new APIError(r.status,d.error||String(r.status))
 return d
}
function closeConsole(){
 consoleEpoch++;const old=ws;ws=undefined;old?.close();observer?.disconnect();observer=undefined;cancelAnimationFrame(fitFrame);term?.dispose();term=undefined;consoleState.value='Disconnected';consoleToken.value='';consoleError.value=''
}
function resetSession(){epoch++;closeConsole();role.value='';nodes.value=[];history.value=[];events.value=[];alertRows.value=[];selected.value='';view.value='Summary';range.value='1h';search.value='';treeOpen.value=false;tasksOpen.value=false;firstLoad.value=true;lastRefresh.value=0;refreshing.value=false;historyLoading.value=false;error.value='';otp.value='';token.value=''}
async function refresh(){
 if(!role.value||refreshEpoch===epoch)return
 const e=epoch;refreshEpoch=e;refreshing.value=true
 try{
  const [n,a,alerts]=await Promise.all([api('nodes'),api('events'),api('alerts')])
  if(e!==epoch)return
  nodes.value=n;events.value=a;alertRows.value=alerts;firstLoad.value=false;lastRefresh.value=Date.now()
  if(selected.value&&(view.value==='Summary'||view.value==='Network')){
   const id=selected.value
   const h=await api('nodes/'+id+'/history?range='+range.value)
   if(e===epoch&&id===selected.value){history.value=h.points;windowStart.value=h.start;windowEnd.value=h.end;bucketStep.value=h.step;historyLoading.value=false}
  }
  if(e===epoch)error.value=''
 }catch(err:any){
  if(e===epoch){
   if(err instanceof APIError&&err.status===401){resetSession();error.value='Session expired. Sign in again'}
   else{error.value=err.message;historyLoading.value=false;firstLoad.value=false}
  }
 }finally{if(refreshEpoch===e){refreshEpoch=-1;refreshing.value=false}}
}
async function login(){authBusy.value=true;error.value='';try{role.value=(await api('login',{token:token.value,otp:otp.value})).role;token.value='';otp.value='';await refresh()}catch(e:any){error.value=e.message}finally{authBusy.value=false}}
async function logout(){try{await api('logout',{});resetSession()}catch(e:any){error.value=e.message}}
async function ackAlert(id:number){try{await api('alerts/'+id+'/ack',{});epoch++;await refresh()}catch(e:any){error.value=e.message}}
function resetHistory(){history.value=[];windowStart.value=0;windowEnd.value=0;historyLoading.value=true}
function setRange(r:string){if(range.value===r)return;epoch++;range.value=r;resetHistory();refresh()}
function choose(id:string,v='Summary'){epoch++;closeConsole();selected.value=id;view.value=v;if(id&&!filteredNodes.value.some(n=>n.id===id))search.value='';treeOpen.value=false;resetHistory();refresh()}
async function connect(){
 if(role.value!=='admin'||!node.value?.console||consoleBusy.value||ws)return
 const n=node.value.id,attempt=++consoleEpoch
 consoleBusy.value=true;consoleError.value='';consoleState.value='Requesting session'
 try{
  const result=await api('nodes/'+n+'/console',{token:consoleToken.value})
  await nextTick()
  if(attempt!==consoleEpoch||!terminalEl.value||selected.value!==n||view.value!=='Console')return
  term?.dispose()
  const terminal=new Terminal({fontSize:13,fontFamily:'ui-monospace, SFMono-Regular, Consolas, monospace',rows:24,cols:80,theme:{background:'#19212a',foreground:'#e2e8ee',cursor:'#9cc9ff'}})
  const fit=new FitAddon();terminal.loadAddon(fit);term=terminal;terminal.open(terminalEl.value)
  const resize=()=>{if(term!==terminal)return;const d=fit.proposeDimensions();if(d){const cols=Math.max(20,Math.min(300,d.cols)),rows=Math.max(8,Math.min(200,d.rows));if(cols!==terminal.cols||rows!==terminal.rows)terminal.resize(cols,rows)}}
  observer=new ResizeObserver(()=>{cancelAnimationFrame(fitFrame);fitFrame=requestAnimationFrame(resize)})
  observer.observe(terminalEl.value);resize()
  const socket=new WebSocket('wss://'+location.host+'/api/v1/console')
  ws=socket;socket.binaryType='arraybuffer';consoleState.value='Connecting'
  const sendSize=()=>{if(ws===socket&&socket.readyState===WebSocket.OPEN)socket.send(JSON.stringify({type:'resize',rows:terminal.rows,cols:terminal.cols}))}
  socket.onopen=()=>{if(ws===socket){socket.send(JSON.stringify({ticket:result.ticket}));sendSize()}}
  socket.onmessage=e=>{if(ws===socket){const first=consoleState.value!=='Connected';consoleState.value='Connected';terminal.write(new Uint8Array(e.data));if(first){resize();terminal.focus()}}}
  socket.onclose=()=>{if(ws===socket){ws=undefined;observer?.disconnect();observer=undefined;if(consoleState.value==='Connecting'){consoleError.value='SSH connection closed before the shell was ready';consoleState.value='Connection error'}else if(consoleState.value!=='Connection error'){consoleState.value='Disconnected'}}}
  socket.onerror=()=>{if(ws===socket){consoleState.value='Connection error';consoleError.value='WebSocket connection failed'}}
  terminal.onData(data=>{if(ws===socket&&consoleState.value==='Connected'&&socket.readyState===WebSocket.OPEN&&socket.bufferedAmount<65536)socket.send(new TextEncoder().encode(data))})
  terminal.onResize(sendSize)
 }catch(e:any){if(attempt===consoleEpoch){consoleState.value='Connection error';consoleError.value=e.message}}
 finally{consoleToken.value='';consoleBusy.value=false}
}
onMounted(async()=>{try{role.value=(await api('me')).role;await refresh()}catch{}finally{booting.value=false}timer=setInterval(refresh,5000)})
onUnmounted(()=>{clearInterval(timer);closeConsole()})
</script>
<template>
<div v-if="booting" class="login"><p role="status">Checking session…</p></div>
<div v-else-if="!role" class="login">
 <div class="login-shell">
  <div class="login-brand"><div class="brand-mark"><Icon name="cluster"/></div><div><strong>MADN ARM Manager</strong><small>Physical node management</small></div></div>
  <form @submit.prevent="login">
   <div class="login-title"><h1>Sign in</h1><p>Connect to your local ARM infrastructure</p></div>
   <label for="token">Access token</label><input id="token" v-model="token" type="password" autocomplete="current-password" required placeholder="Enter access token">
   <label for="otp">Authenticator code <span class="muted-text">(if enabled)</span></label><input id="otp" v-model="otp" inputmode="numeric" autocomplete="one-time-code" maxlength="6" placeholder="6-digit code">
   <p v-if="error" role="alert" class="form-error">{{error}}</p>
   <button :disabled="authBusy" class="primary">{{authBusy?'Signing in…':'Sign in'}}</button>
  </form>
  <div class="login-foot"><Icon name="agent"/><span>Lab environment · private network only</span></div>
 </div>
</div>
<div v-else class="app">
 <header class="topbar">
  <div class="brand"><button class="mobile-menu" aria-label="Toggle node tree" :aria-expanded="treeOpen" @click="treeOpen=!treeOpen"><Icon name="menu"/></button><div class="brand-mark"><Icon name="cluster"/></div><span>MADN ARM Manager</span><small>Lab</small></div>
  <div class="head-actions">
   <span class="header-health"><span class="dot" :class="firstLoad?'muted':fresh.length===nodes.length&&nodes.length?'good':'warn'"></span>{{fresh.length}}/{{nodes.length}} fresh</span>
   <span class="header-role">{{role==='admin'?'Administrator':'Viewer'}}</span>
   <button class="signout" @click="logout"><Icon name="logout"/><span>Sign out</span></button>
  </div>
 </header>
 <div class="work">
  <aside :class="{'tree-open':treeOpen}">
   <div class="aside-heading">Infrastructure <small>{{nodes.length}}</small></div>
   <label class="searchbox"><Icon name="search"/><input aria-label="Search nodes" placeholder="Search nodes" v-model="search"></label>
   <div class="tree">
    <button class="tree-root" :class="{active:!selected}" :aria-current="!selected?'page':undefined" @click="choose('')"><Icon name="down"/><Icon name="cluster"/><span>Datacenter</span></button>
    <button v-for="n in filteredNodes" :key="n.id" class="tree-node" :class="{active:selected===n.id}" :aria-current="selected===n.id?'page':undefined" @click="choose(n.id)">
     <Icon name="node"/><span class="tree-label"><strong>{{n.name}}</strong><small>{{n.address}}</small></span><span class="dot" :class="stateClass(n.state)" :title="prettyState(n.state)"></span><span class="sr-only">{{prettyState(n.state)}}</span>
    </button>
    <p v-if="!filteredNodes.length&&!firstLoad" class="tree-empty">{{search?'No matching nodes':'No registered nodes'}}</p>
   </div>
   <footer><span class="dot" :class="error?'warn':lastRefresh?'good':'muted'"></span>Manager · 5s refresh</footer>
  </aside>
  <nav v-if="selected" aria-label="Node views"><div class="nav-heading">Node workspace</div><button v-for="v in views" :key="v" :aria-label="v" :class="{active:view===v}" :aria-current="view===v?'page':undefined" @click="choose(selected,v)"><Icon :name="v.toLowerCase()"/>{{v}}<span v-if="v==='Alerts'&&nodeAlerts.some(a=>!a.resolved)" class="nav-count">{{nodeAlerts.filter(a=>!a.resolved).length}}</span></button></nav>
  <main :class="{'console-view':selected&&view==='Console'&&role==='admin'&&node?.console}">
   <div class="pagehead"><div><div class="crumb">Datacenter <span v-if="node"> / {{node.name}}</span></div><h1>{{node?node.name+' · '+view:'Datacenter overview'}}</h1><p class="page-subtitle">{{node?node.address+' · '+(sample?.arch||'Physical node'):'Physical ARM nodes and infrastructure health'}}</p></div><div class="page-actions"><button v-if="node&&role==='admin'&&node.console&&view!=='Console'" @click="choose(selected,'Console')"><Icon name="console"/>SSH Console</button><button class="icon-button" :disabled="refreshing" aria-label="Refresh telemetry" title="Refresh telemetry" @click="refresh"><Icon name="refresh"/></button></div></div>
   <div v-if="error" class="notice danger" role="alert">{{error}}. Displayed data may be stale.</div>
   <div v-if="firstLoad" class="empty-panel" role="status">Loading infrastructure…</div>
   <template v-else-if="!selected">
    <div class="stats fleet-stats">
     <div><small>Registered nodes</small><strong>{{nodes.length}}</strong><span>Physical devices</span></div>
     <div><small>Fresh telemetry</small><strong>{{fresh.length}}<em> / {{nodes.length}}</em></strong><span>Latest sample within 15s</span></div>
     <div><small>Reported CPU cores</small><strong>{{nodes.reduce((s,n)=>s+(n.sample?.cores||0),0)}}</strong><span>Last reported inventory</span></div>
     <div><small>Memory in use</small><strong>{{pct(fleetRamUsed,fleetRam)}}</strong><span>{{fleetRam?bytes(fleetRamUsed)+' / '+bytes(fleetRam):'No fresh data'}}</span></div>
    </div>
    <section class="panel fleet-panel"><div class="sectionhead"><div><h2>Physical nodes</h2><small>Latest reported measurements</small></div><span class="quiet">{{nodes.length}} devices</span></div>
     <div class="tablewrap" tabindex="0" aria-label="Physical nodes table"><table><thead><tr><th>Node</th><th>Telemetry</th><th>CPU</th><th>Memory</th><th>Disk</th><th>Temp.</th><th>eMMC health</th></tr></thead><tbody>
      <tr v-for="n in nodes" :key="n.id"><td><button class="link node-link" @click="choose(n.id)"><Icon name="node"/>{{n.name}}</button><small class="node-address">{{n.address}}</small></td><td><span class="state"><span class="dot" :class="stateClass(n.state)"></span>{{prettyState(n.state)}}</span></td>
       <td v-for="(v,i) in [number(n.sample?.cpu),ratio(n.sample?.ram_used,n.sample?.ram_total),ratio(n.sample?.disk_used,n.sample?.disk_total)]" :key="i"><div class="usage-cell"><span>{{num(v,'%')}}</span><div class="meter" v-if="v!=null" aria-hidden="true"><i :class="{hot:i===2&&v>=95,warning:i===2&&v>=85&&v<95}" :style="{width:Math.max(0,Math.min(100,v))+'%'}"></i></div></div></td>
       <td>{{num(n.sample?.temp,' °C')}}</td><td><span class="state" :class="'text-'+wear(n.sample).tone"><span class="dot" :class="wear(n.sample).tone"></span>{{wear(n.sample).text}}</span><small>{{n.sample?.lifetime||'—'}}</small></td></tr>
      <tr v-if="!nodes.length"><td colspan="7" class="empty-cell">No registered nodes</td></tr>
     </tbody></table></div>
    </section>
    <section class="panel"><div class="sectionhead"><div><h2>Active alerts</h2><small>Current conditions across registered nodes</small></div><span class="quiet" :class="{'text-bad':criticalCount}">{{activeAlerts.length}} active · {{criticalCount}} critical</span></div>
     <div v-if="!activeAlerts.length" class="empty-cell">No active alerts reported</div>
     <div v-for="a in activeAlerts.slice(0,12)" :key="a.id" class="alert-row"><span class="alert-icon" :class="'text-'+(a.severity==='critical'?'bad':'warn')"><Icon name="alerts"/></span><div><strong>{{a.message}}</strong><small>{{nodeName(a.node)}} · {{a.severity}} · {{a.ack_at?'Acknowledged':'Active'}}</small></div><button class="small-button" @click="choose(a.node,'Alerts')">View<Icon name="right"/></button></div>
     <p v-if="activeAlerts.length>12" class="note">Showing 12 of {{activeAlerts.length}} active alerts; open a node to see its history</p>
    </section>
   </template>
   <template v-else-if="node">
    <div class="statusline"><span class="state"><span class="dot" :class="stateClass(node.state)"></span>{{prettyState(node.state)}}</span><span>Received {{stamp(node.received)}}</span><span v-if="sample">Uptime {{uptime(sample.uptime)}}</span></div>
    <div v-if="!sample&&view!=='Console'" class="notice">No telemetry has been received for this node</div>
    <template v-if="view==='Summary'">
     <div class="stats node-stats">
      <div><small>CPU utilization</small><strong>{{num(sample?.cpu,'%')}}</strong><span>{{sample?.cores?sample.cores+' cores':'No inventory'}}</span></div>
      <div><small>Memory utilization</small><strong>{{pct(sample?.ram_used,sample?.ram_total)}}</strong><span>{{bytes(sample?.ram_used)}} / {{bytes(sample?.ram_total)}}</span></div>
      <div><small>Root filesystem</small><strong :class="{'text-bad':(ratio(sample?.disk_used,sample?.disk_total)??0)>=95}">{{pct(sample?.disk_used,sample?.disk_total)}}</strong><span>{{bytes(sample?.disk_used)}} / {{bytes(sample?.disk_total)}}</span></div>
      <div><small>Temperature</small><strong>{{num(sample?.temp,' °C')}}</strong><span>Last reported sensor</span></div>
     </div>
     <div class="summary-grid">
      <section class="panel history-panel"><div class="sectionhead"><div><h2>Resource history</h2><small>CPU and memory</small></div><div class="ranges" aria-label="History range"><button v-for="r in ranges" :key="r" @click="setRange(r)" :aria-pressed="range===r">{{r}}</button></div></div><HistoryChart :key="selected+'-'+range" :points="history" :start="windowStart" :end="windowEnd" :step="bucketStep" :loading="historyLoading"/></section>
      <div class="summary-side">
       <section class="panel"><div class="sectionhead"><h2>Node health</h2><button class="text-button" @click="choose(selected,'Alerts')">Alerts <Icon name="right"/></button></div><div v-if="!node.alerts?.length" class="empty-cell">No current conditions reported</div><div v-for="(condition,i) in node.alerts" :key="i" class="condition"><Icon :name="condition.severity==='info'?'agent':'alerts'" :class="'text-'+(condition.severity==='critical'?'bad':condition.severity==='warning'?'warn':'muted')"/><div><strong>{{condition.message}}</strong><small>{{condition.severity}}</small></div></div></section>
       <section class="panel"><div class="sectionhead"><h2>Storage health</h2><button class="text-button" @click="choose(selected,'Storage')">Details <Icon name="right"/></button></div><div class="wear-summary"><span class="state" :class="'text-'+wear(sample).tone"><span class="dot" :class="wear(sample).tone"></span>{{wear(sample).text}}</span><small>Lifetime A / B</small><code>{{sample?.lifetime||'Unavailable'}}</code><small>Pre-EOL {{sample?.pre_eol||'Unavailable'}}</small></div></section>
      </div>
     </div>
     <section class="panel"><div class="sectionhead"><h2>System details</h2></div><dl class="detail-list"><dt>Host</dt><dd>{{sample?.host||'—'}}</dd><dt>Architecture</dt><dd>{{sample?.arch||'—'}}</dd><dt>Kernel</dt><dd>{{sample?.kernel||'—'}}</dd><dt>Load average</dt><dd>{{num(sample?.load)}}</dd><dt>Uptime</dt><dd>{{uptime(sample?.uptime)}}</dd></dl></section>
    </template>
    <section v-else-if="view==='System'" class="panel"><div class="sectionhead"><h2>System inventory</h2></div><dl class="detail-list"><dt>Hostname</dt><dd>{{sample?.host||'—'}}</dd><dt>Architecture</dt><dd>{{sample?.arch||'—'}}</dd><dt>Kernel</dt><dd>{{sample?.kernel||'—'}}</dd><dt>CPU cores</dt><dd>{{sample?.cores||'—'}}</dd><dt>Installed memory</dt><dd>{{bytes(sample?.ram_total)}}</dd><dt>Swap used / total</dt><dd>{{bytes(sample?.swap_used)}} / {{bytes(sample?.swap_total)}}</dd><dt>Uptime</dt><dd>{{uptime(sample?.uptime)}}</dd><dt>Load average</dt><dd>{{num(sample?.load)}}</dd></dl></section>
    <template v-else-if="view==='Network'">
     <div class="stats two-stats"><div><small>Receive</small><strong>{{num(sample?.rx==null?null:sample.rx/1e6,' Mb/s')}}</strong><span>Aggregate non-loopback</span></div><div><small>Transmit</small><strong>{{num(sample?.tx==null?null:sample.tx/1e6,' Mb/s')}}</strong><span>Aggregate non-loopback</span></div></div>
     <section class="panel"><div class="sectionhead"><div><h2>Network history</h2><small>Aggregate traffic · {{node.address}}</small></div><div class="ranges" aria-label="History range"><button v-for="r in ranges" :key="r" @click="setRange(r)" :aria-pressed="range===r">{{r}}</button></div></div><HistoryChart :key="selected+'-'+range" network :points="history" :start="windowStart" :end="windowEnd" :step="bucketStep" :loading="historyLoading"/></section>
    </template>
    <section v-else-if="view==='Storage'" class="panel"><div class="sectionhead"><h2>Root filesystem &amp; eMMC</h2><span class="state" :class="'text-'+wear(sample).tone"><span class="dot" :class="wear(sample).tone"></span>{{wear(sample).text}}</span></div><div class="storage-usage"><div><strong>{{pct(sample?.disk_used,sample?.disk_total)}}</strong><span>{{bytes(sample?.disk_used)}} / {{bytes(sample?.disk_total)}}</span></div><div class="meter large" v-if="ratio(sample?.disk_used,sample?.disk_total)!=null"><i :class="{hot:(ratio(sample?.disk_used,sample?.disk_total)??0)>=95,warning:(ratio(sample?.disk_used,sample?.disk_total)??0)>=85}" :style="{width:pct(sample?.disk_used,sample?.disk_total)}"></i></div></div><dl class="detail-list"><dt>eMMC model</dt><dd>{{sample?.emmc||'Unavailable'}}</dd><dt>Lifetime A / B</dt><dd><code>{{sample?.lifetime||'Unavailable'}}</code></dd><dt>Pre-EOL</dt><dd><code>{{sample?.pre_eol||'Unavailable'}}</code></dd></dl><p class="note">Endurance estimates are device-reported ranges, not precise remaining life. Back up data on high-wear devices.</p></section>
    <section v-else-if="view==='Services'" class="panel"><div class="sectionhead"><div><h2>Reported service state</h2><small>Read-only systemd snapshot · {{stamp(sample?.services_at)}}</small></div></div><p v-if="!sample?.services||!Object.keys(sample.services).length" class="empty-cell">Service data unavailable</p><div v-else class="tablewrap" tabindex="0" aria-label="Services table"><table><thead><tr><th>Unit</th><th>Last reported state</th></tr></thead><tbody><tr v-for="(status,name) in sample.services" :key="name"><td>{{name}}</td><td><span class="state"><span class="dot" :class="status==='active'?'good':status==='failed'?'bad':'muted'"></span>{{status}}</span></td></tr></tbody></table></div></section>
    <section v-else-if="view==='Agent'" class="panel"><div class="sectionhead"><h2>Telemetry agent</h2><span class="state"><span class="dot" :class="stateClass(node.state)"></span>{{prettyState(node.state)}}</span></div><dl class="detail-list"><dt>Latest sample</dt><dd>{{stamp(sample?.at)}}</dd><dt>Sequence</dt><dd>{{sample?.seq||'—'}}</dd><dt>Transport</dt><dd>HTTPS push</dd><dt>Remote execution</dt><dd>Disabled</dd></dl></section>
    <section v-else-if="view==='Alerts'" class="panel"><div class="sectionhead"><div><h2>Alert history</h2><small>Acknowledgment does not resolve a condition</small></div><span class="quiet">{{nodeAlerts.filter(a=>!a.resolved).length}} active</span></div><p v-if="!nodeAlerts.length" class="empty-cell">No recorded alerts</p><div v-else class="tablewrap" tabindex="0" aria-label="Alerts table"><table class="alert-table"><thead><tr><th>Severity</th><th>Condition</th><th>State</th><th>Opened</th><th>Action</th></tr></thead><tbody><tr v-for="a in nodeAlerts" :key="a.id"><td><span class="state" :class="'text-'+(a.severity==='critical'?'bad':'warn')"><span class="dot" :class="a.severity==='critical'?'bad':'warn'"></span>{{a.severity}}</span></td><td>{{a.message}}</td><td>{{a.resolved?'Resolved':a.ack_at?'Acknowledged':'Active'}}</td><td>{{stamp(a.opened)}}</td><td><button v-if="role==='admin'&&!a.resolved&&!a.ack_at" @click="ackAlert(a.id)">Acknowledge</button><span v-else>—</span></td></tr></tbody></table></div></section>
    <section v-else-if="view==='Console'" class="panel console-panel"><div class="sectionhead"><h2>SSH console</h2><span class="state"><span class="dot" :class="consoleState==='Connected'?'good':consoleState==='Connection error'?'bad':'muted'"></span>{{consoleState}}</span></div>
     <p v-if="!node.console||role!=='admin'" class="empty-cell">Console unavailable for this node or role</p>
     <template v-else>
      <form @submit.prevent="connect" class="consoleform"><label for="reauth">Confirm admin token</label><input id="reauth" type="password" autocomplete="current-password" v-model="consoleToken" required :disabled="consoleBusy||consoleState==='Connecting'||consoleState==='Connected'"><button class="primary" :disabled="consoleBusy||consoleState==='Connecting'||consoleState==='Connected'">Connect</button><button type="button" :disabled="consoleState==='Disconnected'" @click="closeConsole">Disconnect</button></form>
      <p v-if="consoleError" class="form-error" role="alert">{{consoleError}}</p>
      <div class="terminal-stage"><div ref="terminalEl" class="terminal" :aria-label="'SSH terminal for '+node.name"></div><div v-if="consoleState==='Disconnected'&&!term" class="terminal-empty"><Icon name="console"/><strong>Console disconnected</strong><span>Confirm your admin token to open a session</span></div></div>
      <div class="console-foot">Direct SSH · Pinned host key · Session closes when leaving this view</div>
     </template>
    </section>
   </template>
   <div v-else class="empty-panel">Selected node is unavailable <button @click="choose('')">Return to Datacenter</button></div>
  </main>
 </div>
 <section class="tasks" aria-label="Task history"><div class="taskbar"><button class="task-toggle" :aria-expanded="tasksOpen" aria-controls="task-table" @click="tasksOpen=!tasksOpen"><Icon name="tasks"/><strong>Task history</strong><small>{{events.length}} recent events</small><Icon :name="tasksOpen?'down':'up'"/></button><span class="update-status"><span class="dot" :class="error?'warn':lastRefresh?'good':'muted'"></span>{{refreshing?'Refreshing':lastRefresh?'Updated '+shortTime(lastRefresh):'Awaiting data'}}</span></div><div v-if="tasksOpen" id="task-table" class="tablewrap task-table" tabindex="0" aria-label="Recent events table"><table><thead><tr><th>Time</th><th>Actor</th><th>Event</th><th>Node</th></tr></thead><tbody><tr v-for="(e,i) in events" :key="i"><td>{{stamp(e.at)}}</td><td>{{e.actor}}</td><td>{{e.kind}}</td><td>{{e.node?nodeName(e.node):'—'}}</td></tr><tr v-if="!events.length"><td colspan="4" class="empty-cell">No events</td></tr></tbody></table></div></section>
</div>
</template>
