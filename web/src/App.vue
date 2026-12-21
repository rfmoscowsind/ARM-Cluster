<script setup lang="ts">
import {ref,computed,onMounted,onUnmounted,nextTick} from 'vue'
import {Terminal} from '@xterm/xterm'
import {FitAddon} from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import Icon from './Icon.vue'
import HistoryChart from './HistoryChart.vue'

const views=['Summary','Console','System','Network','Storage','Services','Agent','Alerts']
const datacenterViews=['Summary','Nodes','Alerts','Events']
const ranges=['1h','24h','7d','30d','90d','1y']
const role=ref(''),username=ref('admin'),password=ref(''),error=ref(''),nodes=ref<any[]>([]),selected=ref(''),view=ref('Summary'),events=ref<any[]>([]),alertRows=ref<any[]>([]),history=ref<any[]>([]),clusterHistory=ref<any[]>([]),theme=ref<'dark'|'light'>('dark')
const range=ref('1h'),windowStart=ref(0),windowEnd=ref(0),bucketStep=ref(5000),search=ref(''),treeOpen=ref(false),clusterOpen=ref(true),tasksOpen=ref(false),firstLoad=ref(true),historyLoading=ref(false),lastRefresh=ref(0),refreshing=ref(false),authBusy=ref(false),booting=ref(true)
const terminalEl=ref<HTMLElement|null>(null),consolePassword=ref(''),consoleState=ref('Disconnected'),consoleError=ref(''),consoleBusy=ref(false),consoleResumeAvailable=ref(false)
const filteredNodes=computed(()=>nodes.value.filter(n=>(n.name+' '+n.address).toLowerCase().includes(search.value.trim().toLowerCase())))
const node=computed(()=>nodes.value.find(n=>n.id===selected.value)),sample=computed(()=>node.value?.sample)
const fresh=computed(()=>nodes.value.filter(n=>n.state==='fresh'))
const activeAlerts=computed(()=>alertRows.value.filter(a=>!a.resolved))
const criticalCount=computed(()=>activeAlerts.value.filter(a=>a.severity==='critical').length)
const nodeAlerts=computed(()=>alertRows.value.filter(a=>a.node===selected.value))
const fleetRam=computed(()=>fresh.value.reduce((v,n)=>v+(n.sample?.ram_total||0),0))
const fleetRamUsed=computed(()=>fresh.value.reduce((v,n)=>v+(n.sample?.ram_used||0),0))
const fleetCores=computed(()=>fresh.value.reduce((v,n)=>v+(n.sample?.cores||0),0))
const fleetCpu=computed(()=>fleetCores.value?fresh.value.reduce((v,n)=>v+(n.sample?.cpu||0)*(n.sample?.cores||0),0)/fleetCores.value:null)
const fleetDiskTotal=computed(()=>fresh.value.reduce((v,n)=>v+(n.sample?.disk_total||0),0))
const fleetDiskUsed=computed(()=>fresh.value.reduce((v,n)=>v+(n.sample?.disk_used||0),0))
const fleetTemp=computed(()=>{const a=fresh.value.map(n=>n.sample?.temp).filter((v:any)=>typeof v==='number');return a.length?a.reduce((x:number,y:number)=>x+y,0)/a.length:null})

const fleetCpuFreq=computed(()=>{const a=fresh.value.map(n=>n.sample?.cpu_freq_hz).filter((v:any)=>typeof v==='number'&&v>0);return a.length?a.reduce((x:number,y:number)=>x+y,0)/a.length:null})
const fleetFreqNodes=computed(()=>fresh.value.filter(n=>typeof n.sample?.cpu_freq_hz==='number').length)
const fleetDiskRead=computed(()=>fresh.value.reduce((v,n)=>v+(n.sample?.disk_read_bps||0),0))
const fleetDiskWrite=computed(()=>fresh.value.reduce((v,n)=>v+(n.sample?.disk_write_bps||0),0))
const fleetDiskNodes=computed(()=>fresh.value.filter(n=>typeof n.sample?.disk_read_bps==='number'||typeof n.sample?.disk_write_bps==='number').length)
const fleetCooling=computed(()=>fresh.value.reduce((a,n)=>{for(const c of n.sample?.cooling||[]){a.total++;if(c.current>0)a.active++}return a},{active:0,total:0}))
const fleetLoad=computed(()=>[1,5,15].map(k=>{const key=k===1?'load':k===5?'load5':'load15';const vals=fresh.value.map(n=>n.sample?.[key]).filter((v:any)=>typeof v==='number');return vals.length?vals.reduce((a:number,b:number)=>a+b,0):null}))

const fleetHealth=computed(()=>{const c={good:0,warn:0,bad:0,muted:0};for(const n of nodes.value){const tone=wear(n.sample).tone as keyof typeof c;c[tone]++}return c})
const nodeName=(id:string)=>nodes.value.find(n=>n.id===id)?.name||id
let timer:ReturnType<typeof setInterval>|undefined,ws:WebSocket|undefined,term:Terminal|undefined,observer:ResizeObserver|undefined,fitFrame=0,epoch=0,consoleEpoch=0,refreshEpoch=-1,clusterHistoryAt=0

const number=(v:any)=>typeof v==='number'&&Number.isFinite(v)?v:null
const num=(v:any,unit='')=>number(v)==null?'—':v.toFixed(1)+unit
const bytes=(v:any)=>number(v)==null?'—':v>=1073741824?(v/1073741824).toFixed(2)+' GiB':v>=1048576?(v/1048576).toFixed(0)+' MiB':v>=1024?(v/1024).toFixed(0)+' KiB':v+' B'
const freq=(v:any)=>number(v)==null?'—':v>=1e9?(v/1e9).toFixed(2)+' GHz':(v/1e6).toFixed(0)+' MHz'
const ioRate=(v:any)=>number(v)==null?'—':v>=1048576?(v/1048576).toFixed(2)+' MiB/s':v>=1024?(v/1024).toFixed(0)+' KiB/s':v.toFixed(0)+' B/s'
const coolingLabel=(s:any)=>{const a=s?.cooling||[];if(!a.length)return 'Unavailable';const active=a.filter((c:any)=>c.current>0).length;return active+' active / '+a.length+' devices'}
const coolingDetails=(s:any)=>{const a=s?.cooling||[];return a.length?a.map((c:any)=>c.type+' '+c.current+'/'+c.max).join(' · '):'No cooling state reported'}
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
const consoleSessionKey='madn-arm-console-sessions',consoleNavKey='madn-arm-console-nav'
function readConsoleSessions():Record<string,string>{try{const v=JSON.parse(sessionStorage.getItem(consoleSessionKey)||'{}');return v&&typeof v==='object'?v:{}}catch{return {}}}
function savedConsoleSession(id:string){return id?readConsoleSessions()[id]||'':''}
function saveConsoleSession(id:string,sid:string){try{const v=readConsoleSessions();v[id]=sid;sessionStorage.setItem(consoleSessionKey,JSON.stringify(v))}catch{}}
function forgetConsoleSession(id:string){try{const v=readConsoleSessions();delete v[id];sessionStorage.setItem(consoleSessionKey,JSON.stringify(v))}catch{}}
function clearConsoleSessions(){try{sessionStorage.removeItem(consoleSessionKey);sessionStorage.removeItem(consoleNavKey)}catch{}}
function saveConsoleNavigation(){try{sessionStorage.setItem(consoleNavKey,JSON.stringify({node:selected.value,view:view.value}))}catch{}}
function applyTheme(){document.documentElement.dataset.theme=theme.value;try{localStorage.setItem('madn-arm-theme',theme.value)}catch{}}
function toggleTheme(){theme.value=theme.value==='dark'?'light':'dark';applyTheme()}
function viewIcon(v:string){const icons:Record<string,string>={Summary:'summary',Nodes:'node',Console:'console',System:'system',Network:'network',Storage:'storage',Services:'services',Agent:'agent',Alerts:'alerts',Events:'tasks'};return icons[v]||'summary'}
function closeConsole(){
 consoleEpoch++;const old=ws;ws=undefined;old?.close();observer?.disconnect();observer=undefined;cancelAnimationFrame(fitFrame);term?.dispose();term=undefined;consoleState.value='Disconnected';consolePassword.value='';consoleError.value=''
}
function resetSession(){epoch++;closeConsole();clearConsoleSessions();consoleResumeAvailable.value=false;role.value='';nodes.value=[];history.value=[];clusterHistory.value=[];events.value=[];alertRows.value=[];selected.value='';view.value='Summary';range.value='1h';search.value='';treeOpen.value=false;clusterOpen.value=true;tasksOpen.value=false;firstLoad.value=true;lastRefresh.value=0;refreshing.value=false;historyLoading.value=false;clusterHistoryAt=0;error.value='';password.value='';username.value='admin'}
async function loadClusterHistory(e:number,source:any[]){
 const targets=source.filter(n=>n.state==='fresh'&&n.sample)
 if(!targets.length){clusterHistory.value=[];clusterHistoryAt=Date.now();return}
 const result=await Promise.all(targets.map(async target=>({target,data:await api('nodes/'+target.id+'/history?range='+range.value)})))
 if(e!==epoch)return
 const maps=result.map(row=>new Map(row.data.points.map((p:any)=>[p.at,p])))
 const times=[...new Set(result.flatMap(row=>row.data.points.map((p:any)=>p.at)))].sort((a,b)=>a-b)
 const cores=result.reduce((v,row)=>v+(row.target.sample?.cores||0),0)
 const memory=result.reduce((v,row)=>v+(row.target.sample?.ram_total||0),0)
 clusterHistory.value=times.map(at=>{
  const points=maps.map(m=>m.get(at) as any)
  const cpuReady=points.every(p=>p&&p.cpu!==null&&p.cpu!==undefined)
  const ramReady=points.every(p=>p&&p.ram!==null&&p.ram!==undefined)
  return {at,count:points.reduce((v,p)=>v+(p?.count||0),0),
   cpu:cpuReady&&cores?result.reduce((v,row,i)=>v+(points[i].cpu*(row.target.sample?.cores||0)),0)/cores:null,
   ram:ramReady&&memory?result.reduce((v,row,i)=>v+(points[i].ram*(row.target.sample?.ram_total||0)),0)/memory:null,rx:null,tx:null}
 })
 if(result[0]?.data){windowStart.value=result[0].data.start;windowEnd.value=result[0].data.end;bucketStep.value=result[0].data.step}
 clusterHistoryAt=Date.now()
}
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
  }else if(!selected.value&&view.value==='Summary'&&Date.now()-clusterHistoryAt>15000){
   await loadClusterHistory(e,n)
  }
  if(e===epoch)error.value=''
 }catch(err:any){
  if(e===epoch){
   if(err instanceof APIError&&err.status===401){resetSession();error.value='Session expired. Sign in again'}
   else{error.value=err.message;historyLoading.value=false;firstLoad.value=false}
  }
 }finally{if(refreshEpoch===e){refreshEpoch=-1;refreshing.value=false}}
}
async function login(){authBusy.value=true;error.value='';try{role.value=(await api('login',{username:username.value,password:password.value})).role;password.value='';await refresh()}catch(e:any){error.value=e.message}finally{authBusy.value=false}}
async function logout(){try{await api('logout',{});resetSession()}catch(e:any){error.value=e.message}}
async function ackAlert(id:number){try{await api('alerts/'+id+'/ack',{});epoch++;await refresh()}catch(e:any){error.value=e.message}}
function resetHistory(){history.value=[];clusterHistory.value=[];windowStart.value=0;windowEnd.value=0;clusterHistoryAt=0;historyLoading.value=true}
function setRange(r:string){if(range.value===r)return;epoch++;range.value=r;resetHistory();refresh()}
function choose(id:string,v='Summary'){epoch++;closeConsole();selected.value=id;view.value=v;consoleResumeAvailable.value=v==='Console'&&Boolean(savedConsoleSession(id));if(id&&!filteredNodes.value.some(n=>n.id===id))search.value='';treeOpen.value=false;saveConsoleNavigation();resetHistory();refresh()}
async function connect(){
  if(role.value!=='admin'||!node.value?.console||consoleBusy.value||ws)return
  const n=node.value.id,attempt=++consoleEpoch
  consoleBusy.value=true;consoleError.value='';consoleState.value='Requesting session'
  try{
   let result:any
   const existing=savedConsoleSession(n)
   if(existing){
    try{result=await api('console/'+encodeURIComponent(existing)+'/attach',{});consoleResumeAvailable.value=true}
    catch(e:any){
     if(e instanceof APIError&&[404,409,410].includes(e.status)){
      forgetConsoleSession(n);consoleResumeAvailable.value=false;consoleState.value='Disconnected'
      consoleError.value='Previous shell expired. Enter the admin password to start a new session.'
      return
     }
     throw e
    }
   }else{
    if(!consolePassword.value){consoleState.value='Disconnected';consoleError.value='Enter the admin password to start a new SSH session';return}
    result=await api('nodes/'+n+'/console',{password:consolePassword.value})
    if(result.session_id)saveConsoleSession(n,result.session_id)
    consoleResumeAvailable.value=Boolean(result.session_id)
   }
   await nextTick()
   if(attempt!==consoleEpoch||!terminalEl.value||selected.value!==n||view.value!=='Console')return
   term?.dispose()
   const terminal=new Terminal({fontSize:13,fontFamily:'ui-monospace, SFMono-Regular, Consolas, monospace',rows:24,cols:80,theme:{background:'#19212a',foreground:'#e2e8ee',cursor:'#9cc9ff'},scrollback:3000})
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
  finally{consolePassword.value='';consoleBusy.value=false}
 }
 function detachConsole(){closeConsole();consoleResumeAvailable.value=Boolean(savedConsoleSession(selected.value))}
 async function endConsole(){
  const id=selected.value,sid=savedConsoleSession(id)
  closeConsole();forgetConsoleSession(id);consoleResumeAvailable.value=false
  if(sid){try{await api('console/'+encodeURIComponent(sid)+'/end',{})}catch(e:any){consoleError.value=e.message}}
  consoleState.value='Disconnected'
 }
onMounted(async()=>{
 try{const saved=localStorage.getItem('madn-arm-theme');if(saved==='light'||saved==='dark')theme.value=saved}catch{}
 applyTheme()
 try{
  role.value=(await api('me')).role
  try{
   const nav=JSON.parse(sessionStorage.getItem(consoleNavKey)||'null')
   if(nav&&typeof nav.node==='string'&&typeof nav.view==='string'&&(views.includes(nav.view)||datacenterViews.includes(nav.view))){
    selected.value=nav.node;view.value=nav.view
    consoleResumeAvailable.value=nav.view==='Console'&&Boolean(savedConsoleSession(nav.node))
   }
  }catch{}
  await refresh()
  booting.value=false
  if(view.value==='Console'&&selected.value&&savedConsoleSession(selected.value)){
   await nextTick()
   await connect()
  }
 }catch{}finally{booting.value=false}
 timer=setInterval(refresh,5000)
})
onUnmounted(()=>{clearInterval(timer);closeConsole()})
</script>
<template>
<div v-if="booting" class="login"><p role="status">Checking session…</p></div>
<div v-else-if="!role" class="login">
 <div class="login-shell">
  <div class="login-brand"><div class="brand-mark"><Icon name="cluster"/></div><div><strong>MADN ARM Manager</strong><small>Physical ARM infrastructure</small></div></div>
  <form @submit.prevent="login">
   <div class="login-title"><h1>Sign in</h1><p>Connect to your local ARM infrastructure</p></div>
   <label for="username">Username</label><input id="username" v-model="username" type="text" autocomplete="username" required placeholder="Username">
   <label for="password">Password</label><input id="password" v-model="password" type="password" autocomplete="current-password" required placeholder="Enter password">
   <p v-if="error" role="alert" class="form-error">{{error}}</p>
   <button :disabled="authBusy" class="primary">{{authBusy?'Signing in…':'Sign in'}}</button>
  </form>
  <div class="login-foot"><Icon name="agent"/><span>Lab environment · private network only</span></div>
 </div>
</div>
<div v-else class="app">
 <header class="topbar">
  <div class="topbar-left">
   <button class="mobile-menu" aria-label="Toggle node tree" :aria-expanded="treeOpen" @click="treeOpen=!treeOpen"><Icon name="menu"/></button>
   <div class="brand"><div class="brand-mark"><Icon name="cluster"/></div><span>MADN ARM Manager</span><small>Lab</small></div>
   <span class="top-separator"></span>
   <button class="server-view" @click="choose('','Summary')"><Icon name="node"/><span>Server View</span><Icon name="down"/></button>
  </div>
  <div class="head-actions">
   <span class="header-health"><span class="dot" :class="firstLoad?'muted':fresh.length===nodes.length&&nodes.length?'good':'warn'"></span>{{fresh.length}} / {{nodes.length}} nodes</span>
   <button class="theme-button" :aria-label="theme==='dark'?'Switch to light mode':'Switch to dark mode'" :title="theme==='dark'?'Switch to light mode':'Switch to dark mode'" @click="toggleTheme"><Icon :name="theme==='dark'?'sun':'moon'"/></button>
   <span class="header-role">{{role==='admin'?'Administrator':'Viewer'}}</span>
   <button class="signout" @click="logout"><Icon name="logout"/><span>Sign out</span></button>
  </div>
 </header>
 <div class="work">
  <aside :class="{'tree-open':treeOpen}">
   <div class="aside-heading"><span>Server View</span><small>{{nodes.length}}</small></div>
   <label class="searchbox"><Icon name="search"/><input aria-label="Search nodes" placeholder="Search nodes" v-model="search"></label>
   <div class="tree">
    <button class="tree-root" :class="{active:!selected}" :aria-current="!selected?'page':undefined" @click="choose('','Summary')"><Icon name="down"/><Icon name="cluster"/><span>Datacenter</span></button>
    <button class="tree-group" @click="clusterOpen=!clusterOpen"><Icon :name="clusterOpen?'down':'right'"/><Icon name="folder"/><span>ARM Cluster</span><small>{{nodes.length}}</small></button>
    <template v-if="clusterOpen">
     <button v-for="n in filteredNodes" :key="n.id" class="tree-node" :class="{active:selected===n.id}" :aria-current="selected===n.id?'page':undefined" @click="choose(n.id)">
      <Icon name="node"/><span class="tree-label"><strong>{{n.name}}</strong><small>{{n.address}}</small></span><span class="dot" :class="stateClass(n.state)" :title="prettyState(n.state)"></span><span class="sr-only">{{prettyState(n.state)}}</span>
     </button>
     <p v-if="!filteredNodes.length&&!firstLoad" class="tree-empty">{{search?'No matching nodes':'No registered nodes'}}</p>
    </template>
   </div>
   <footer><span class="dot" :class="error?'warn':lastRefresh?'good':'muted'"></span><span>Manager</span><span class="footer-separator">·</span><span>5s refresh</span></footer>
  </aside>
  <nav :aria-label="selected?'Node views':'Datacenter views'">
   <div class="nav-heading"><span>{{selected?node?.name:'Datacenter'}}</span><small>{{selected?'Node':'Cluster'}}</small></div>
   <button v-for="v in (selected?views:datacenterViews)" :key="v" :aria-label="v" :class="{active:view===v}" :aria-current="view===v?'page':undefined" @click="choose(selected,v)"><Icon :name="viewIcon(v)"/><span>{{v}}</span><span v-if="v==='Alerts'&&activeAlerts.length" class="nav-count">{{selected?nodeAlerts.filter(a=>!a.resolved).length:activeAlerts.length}}</span></button>
  </nav>
  <main :class="{'console-view':selected&&view==='Console'&&role==='admin'&&node?.console}">
   <div class="pagehead">
    <div v-if="selected || view !== 'Summary'" class="page-title">
     <div class="crumb"><span>Datacenter</span><Icon name="right"/><span v-if="selected">ARM Cluster</span><Icon v-if="selected" name="right"/><span>{{selected?node?.name:view}}</span></div>
     <h1>{{selected?node?.name+' · '+view:view==='Summary'?'Datacenter overview':view}}</h1>
     <p class="page-subtitle">{{selected?node?.address+' · '+(sample?.arch||'Physical node'):'MADN ARM Cluster · Physical node infrastructure'}}</p>
    </div>
    <div class="page-actions">
     <button v-if="node&&role==='admin'&&node.console&&view!=='Console'" @click="choose(selected,'Console')"><Icon name="console"/>Console</button>
     <button class="toolbar-button" :disabled="refreshing" aria-label="Refresh telemetry" title="Refresh telemetry" @click="refresh"><Icon name="refresh"/>Refresh</button>
    </div>
   </div>
   <div v-if="error" class="notice danger" role="alert">{{error}}. Displayed data may be stale.</div>
   <div v-if="firstLoad" class="empty-panel" role="status">Loading infrastructure…</div>
   <template v-else-if="!selected">
    <template v-if="view==='Summary'">
     <section class="panel resource-panel">
      <div class="panel-head"><div><h2>Cluster resources</h2><small>Aggregate of fresh nodes · {{fresh.length}} / {{nodes.length}} reporting</small></div><span class="quiet">Last update {{shortTime(lastRefresh)}}</span></div>
      <div class="resource-grid">
       <div class="resource-item"><div class="resource-head"><Icon name="system"/><div><small>CPU</small><strong>{{fleetCores}} cores</strong></div><b>{{num(fleetCpu,'%')}}</b></div><div class="resource-sub">Weighted average utilization</div><div class="meter"><i :style="{width:(fleetCpu??0)+'%'}"></i></div></div>
       <div class="resource-item"><div class="resource-head"><Icon name="storage"/><div><small>Memory</small><strong>{{bytes(fleetRam)}}</strong></div><b>{{pct(fleetRamUsed,fleetRam)}}</b></div><div class="resource-sub">{{bytes(fleetRamUsed)}} used · {{bytes(Math.max(0,fleetRam-fleetRamUsed))}} available</div><div class="meter"><i :style="{width:(ratio(fleetRamUsed,fleetRam)??0)+'%'}"></i></div></div>
       <div class="resource-item"><div class="resource-head"><Icon name="disk"/><div><small>Root storage</small><strong>{{bytes(fleetDiskTotal)}}</strong></div><b>{{pct(fleetDiskUsed,fleetDiskTotal)}}</b></div><div class="resource-sub">{{bytes(fleetDiskUsed)}} used · {{bytes(Math.max(0,fleetDiskTotal-fleetDiskUsed))}} available</div><div class="meter"><i :style="{width:(ratio(fleetDiskUsed,fleetDiskTotal)??0)+'%'}"></i></div></div>
       <div class="resource-item"><div class="resource-head"><Icon name="temperature"/><div><small>Temperature</small><strong>{{num(fleetTemp,' °C')}}</strong></div><b>{{fresh.length}} nodes</b></div><div class="resource-sub">Mean reported sensor temperature</div><div class="health-inline"><span class="text-good">{{fleetHealth.good}} normal</span><span class="text-warn">{{fleetHealth.warn}} warning</span><span class="text-bad">{{fleetHealth.bad}} critical</span></div></div>
      </div>
     </section>
     <section class="panel hardware-panel"><div class="panel-head"><div><h2>Hardware telemetry</h2><small>Live readings reported by fresh Armbian agents · measured values only</small></div><span class="quiet">{{fresh.length}} nodes</span></div><div class="resource-grid"><div class="resource-item"><div class="resource-head"><Icon name="system"/><div><small>Average CPU frequency</small><strong>{{freq(fleetCpuFreq)}}</strong></div></div><div class="resource-sub">{{fleetFreqNodes}} / {{fresh.length}} nodes reporting</div></div><div class="resource-item"><div class="resource-head"><Icon name="disk"/><div><small>Disk I/O · aggregate</small><strong>{{ioRate(fleetDiskRead)}} read</strong></div></div><div class="resource-sub">{{ioRate(fleetDiskWrite)}} write · {{fleetDiskNodes}} nodes reporting</div></div><div class="resource-item"><div class="resource-head"><Icon name="agent"/><div><small>Cooling devices</small><strong>{{fleetCooling.active}} / {{fleetCooling.total}} active</strong></div></div><div class="resource-sub">Kernel cooling state · not a throttling counter</div></div><div class="resource-item"><div class="resource-head"><Icon name="system"/><div><small>Combined load average</small><strong>{{num(fleetLoad[0])}} / {{num(fleetLoad[1])}} / {{num(fleetLoad[2])}}</strong></div></div><div class="resource-sub">1 / 5 / 15 minutes · sum of fresh nodes</div></div></div></section>
     <section class="panel history-panel"><div class="panel-head"><div><h2>Cluster utilization</h2><small>CPU and memory · weighted by reported node capacity</small></div><div class="ranges" aria-label="History range"><button v-for="r in ranges" :key="r" @click="setRange(r)" :aria-pressed="range===r">{{r}}</button></div></div><HistoryChart :key="'cluster-'+range" :points="clusterHistory" :start="windowStart" :end="windowEnd" :step="bucketStep" :loading="historyLoading"/></section>
     <section class="panel"><div class="panel-head"><div><h2>Nodes</h2><small>Physical devices · select a node to open its workspace</small></div><span class="quiet">{{nodes.length}} registered</span></div>
      <div class="tablewrap" tabindex="0" aria-label="Physical nodes table"><table><thead><tr><th>Node</th><th>Status</th><th>CPU</th><th>Memory</th><th>Root storage</th><th>Temperature</th><th>eMMC</th><th>Action</th></tr></thead><tbody>
       <tr v-for="n in nodes" :key="n.id"><td><button class="link node-link" @click="choose(n.id)"><Icon name="node"/>{{n.name}}</button><small class="node-address">{{n.address}}</small></td><td><span class="state"><span class="dot" :class="stateClass(n.state)"></span>{{prettyState(n.state)}}</span></td><td><div class="usage-cell"><span>{{num(n.sample?.cpu,'%')}}</span><div class="meter"><i :style="{width:(n.sample?.cpu||0)+'%'}"></i></div></div></td><td><div class="usage-cell"><span>{{pct(n.sample?.ram_used,n.sample?.ram_total)}}</span><div class="meter"><i :style="{width:(ratio(n.sample?.ram_used,n.sample?.ram_total)??0)+'%'}"></i></div></div></td><td><div class="usage-cell"><span>{{pct(n.sample?.disk_used,n.sample?.disk_total)}}</span><div class="meter"><i :class="{hot:(ratio(n.sample?.disk_used,n.sample?.disk_total)??0)>=95,warning:(ratio(n.sample?.disk_used,n.sample?.disk_total)??0)>=85}" :style="{width:(ratio(n.sample?.disk_used,n.sample?.disk_total)??0)+'%'}"></i></div></div></td><td>{{num(n.sample?.temp,' °C')}}</td><td><span class="state" :class="'text-'+wear(n.sample).tone"><span class="dot" :class="wear(n.sample).tone"></span>{{wear(n.sample).text}}</span><small>{{n.sample?.lifetime||'—'}}</small></td><td><button v-if="role==='admin'&&n.console" class="row-action" @click="choose(n.id,'Console')"><Icon name="console"/>Console</button><button v-else class="row-action" @click="choose(n.id)"><Icon name="right"/>Open</button></td></tr>
       <tr v-if="!nodes.length"><td colspan="8" class="empty-cell">No registered nodes</td></tr>
      </tbody></table></div>
     </section>
     <div class="bottom-grid">
      <section class="panel"><div class="panel-head"><div><h2>Active alerts</h2><small>Current conditions across all nodes</small></div><span class="quiet">{{activeAlerts.length}} active · {{criticalCount}} critical</span></div>
       <div v-if="!activeAlerts.length" class="empty-cell">No active alerts reported</div>
       <div v-for="a in activeAlerts.slice(0,8)" :key="a.id" class="alert-row"><span class="alert-icon" :class="'text-'+(a.severity==='critical'?'bad':'warn')"><Icon name="alerts"/></span><div><strong>{{a.message}}</strong><small>{{nodeName(a.node)}} · {{a.severity}} · {{a.ack_at?'Acknowledged':'Active'}}</small></div><button class="row-action" @click="choose(a.node,'Alerts')">View<Icon name="right"/></button></div>
      </section>
      <section class="panel"><div class="panel-head"><div><h2>Recent tasks</h2><small>Latest management events</small></div><button class="text-button" @click="choose('','Events')">View all {{events.length}} <Icon name="right"/></button></div>
       <div class="tablewrap"><table class="compact-table"><thead><tr><th>Time</th><th>Event</th><th>Node</th></tr></thead><tbody><tr v-for="(e,i) in events.slice(0,6)" :key="i"><td>{{stamp(e.at)}}</td><td>{{e.kind}}</td><td>{{e.node?nodeName(e.node):'—'}}</td></tr><tr v-if="!events.length"><td colspan="3" class="empty-cell">No events</td></tr></tbody></table></div>
      </section>
     </div>
    </template>
    <template v-else-if="view==='Nodes'">
     <section class="panel"><div class="panel-head"><div><h2>Node inventory</h2><small>Registered ARM devices</small></div><span class="quiet">{{nodes.length}} nodes</span></div><div class="tablewrap"><table><thead><tr><th>Node</th><th>Address</th><th>Status</th><th>CPU cores</th><th>Memory</th><th>Root storage</th><th>Temperature</th><th>eMMC health</th></tr></thead><tbody><tr v-for="n in nodes" :key="n.id"><td><button class="link node-link" @click="choose(n.id)">{{n.name}}</button></td><td>{{n.address}}</td><td><span class="state"><span class="dot" :class="stateClass(n.state)"></span>{{prettyState(n.state)}}</span></td><td>{{n.sample?.cores??'—'}}</td><td>{{bytes(n.sample?.ram_used)}} / {{bytes(n.sample?.ram_total)}}</td><td>{{bytes(n.sample?.disk_used)}} / {{bytes(n.sample?.disk_total)}}</td><td>{{num(n.sample?.temp,' °C')}}</td><td><span class="state" :class="'text-'+wear(n.sample).tone">{{wear(n.sample).text}}</span></td></tr></tbody></table></div></section>
    </template>
    <template v-else-if="view==='Alerts'">
     <section class="panel"><div class="panel-head"><div><h2>Cluster alerts</h2><small>Active and resolved conditions</small></div><span class="quiet">{{activeAlerts.length}} active</span></div><div class="tablewrap"><table><thead><tr><th>Severity</th><th>Node</th><th>Condition</th><th>State</th><th>Opened</th><th>Action</th></tr></thead><tbody><tr v-for="a in alertRows" :key="a.id"><td><span class="state" :class="'text-'+(a.severity==='critical'?'bad':'warn')"><span class="dot" :class="a.severity==='critical'?'bad':'warn'"></span>{{a.severity}}</span></td><td>{{nodeName(a.node)}}</td><td>{{a.message}}</td><td>{{a.resolved?'Resolved':a.ack_at?'Acknowledged':'Active'}}</td><td>{{stamp(a.opened)}}</td><td><button v-if="role==='admin'&&!a.resolved&&!a.ack_at" class="row-action" @click="ackAlert(a.id)">Acknowledge</button><button v-else class="row-action" @click="choose(a.node,'Alerts')">Open node</button></td></tr><tr v-if="!alertRows.length"><td colspan="6" class="empty-cell">No alerts recorded</td></tr></tbody></table></div></section>
    </template>
    <template v-else-if="view==='Events'">
     <section class="panel"><div class="panel-head"><div><h2>Task history</h2><small>Recent management operations</small></div><span class="quiet">{{events.length}} events</span></div><div class="tablewrap"><table><thead><tr><th>Time</th><th>Actor</th><th>Event</th><th>Node</th></tr></thead><tbody><tr v-for="(e,i) in events" :key="i"><td>{{stamp(e.at)}}</td><td>{{e.actor}}</td><td>{{e.kind}}</td><td>{{e.node?nodeName(e.node):'—'}}</td></tr><tr v-if="!events.length"><td colspan="4" class="empty-cell">No events</td></tr></tbody></table></div></section>
    </template>
   </template>
   <template v-else-if="node">
    <div class="statusline"><span class="state"><span class="dot" :class="stateClass(node.state)"></span>{{prettyState(node.state)}}</span><span>Received {{stamp(node.received)}}</span><span v-if="sample">Uptime {{uptime(sample.uptime)}}</span><span class="status-host">{{sample?.host||node.address}}</span></div>
    <div v-if="!sample&&view!=='Console'" class="notice">No telemetry has been received for this node</div>
    <template v-if="view==='Summary'">
     <div class="node-summary-grid">
      <section class="panel"><div class="panel-head"><h2>Node status</h2><span class="quiet">{{node.address}}</span></div><dl class="detail-list"><dt>Hostname</dt><dd>{{sample?.host||'—'}}</dd><dt>Architecture</dt><dd>{{sample?.arch||'—'}}</dd><dt>CPU cores</dt><dd>{{sample?.cores??'—'}}</dd><dt>Uptime</dt><dd>{{uptime(sample?.uptime)}}</dd><dt>Kernel</dt><dd>{{sample?.kernel||'—'}}</dd><dt>Last sample</dt><dd>{{stamp(sample?.at)}}</dd></dl></section>
      <section class="panel"><div class="panel-head"><h2>Resource usage</h2><span class="quiet">Latest sample</span></div><div class="resource-stack node-stats">
       <div class="resource-line"><div><span>CPU utilization</span><b>{{num(sample?.cpu,'%')}}</b></div><div class="meter"><i :style="{width:(sample?.cpu||0)+'%'}"></i></div></div>
       <div class="resource-line"><div><span>Memory</span><b>{{pct(sample?.ram_used,sample?.ram_total)}}</b></div><div class="resource-sub">{{bytes(sample?.ram_used)}} / {{bytes(sample?.ram_total)}}</div><div class="meter"><i :style="{width:(ratio(sample?.ram_used,sample?.ram_total)??0)+'%'}"></i></div></div>
       <div class="resource-line"><div><span>Root filesystem</span><b>{{pct(sample?.disk_used,sample?.disk_total)}}</b></div><div class="resource-sub">{{bytes(sample?.disk_used)}} / {{bytes(sample?.disk_total)}}</div><div class="meter"><i :class="{hot:(ratio(sample?.disk_used,sample?.disk_total)??0)>=95,warning:(ratio(sample?.disk_used,sample?.disk_total)??0)>=85}" :style="{width:(ratio(sample?.disk_used,sample?.disk_total)??0)+'%'}"></i></div></div>
       <div class="resource-line"><div><span>Temperature</span><b>{{num(sample?.temp,' °C')}}</b></div><div class="resource-sub">Last reported sensor</div></div>
      </div></section>
     </div>
     <section class="panel hardware-panel"><div class="panel-head"><div><h2>Hardware telemetry</h2><small>Current kernel-reported hardware state</small></div></div><div class="resource-grid"><div class="resource-item"><div class="resource-head"><Icon name="system"/><div><small>CPU frequency</small><strong>{{freq(sample?.cpu_freq_hz)}} / {{freq(sample?.cpu_max_freq_hz)}}</strong></div></div><div class="resource-sub">Current / reported maximum</div></div><div class="resource-item"><div class="resource-head"><Icon name="agent"/><div><small>CPU governor</small><strong>{{sample?.cpu_governor||'Unavailable'}}</strong></div></div><div class="resource-sub">Kernel cpufreq policy</div></div><div class="resource-item"><div class="resource-head"><Icon name="system"/><div><small>Load average</small><strong>{{num(sample?.load)}} / {{num(sample?.load5)}} / {{num(sample?.load15)}}</strong></div></div><div class="resource-sub">1 / 5 / 15 minutes</div></div><div class="resource-item"><div class="resource-head"><Icon name="agent"/><div><small>Processes</small><strong>{{sample?.processes_running??'—'}} / {{sample?.processes_total??'—'}}</strong></div></div><div class="resource-sub">Runnable / total processes</div></div><div class="resource-item"><div class="resource-head"><Icon name="disk"/><div><small>Disk I/O</small><strong>{{ioRate(sample?.disk_read_bps)}} read</strong></div></div><div class="resource-sub">{{ioRate(sample?.disk_write_bps)}} write</div></div><div class="resource-item"><div class="resource-head"><Icon name="temperature"/><div><small>Cooling devices</small><strong>{{coolingLabel(sample)}}</strong></div></div><div class="resource-sub">{{coolingDetails(sample)}}</div></div></div></section>
     <section class="panel history-panel"><div class="panel-head"><div><h2>Resource history</h2><small>CPU and memory</small></div><div class="ranges" aria-label="History range"><button v-for="r in ranges" :key="r" @click="setRange(r)" :aria-pressed="range===r">{{r}}</button></div></div><HistoryChart :key="selected+'-'+range" :points="history" :start="windowStart" :end="windowEnd" :step="bucketStep" :loading="historyLoading"/></section>
     <div class="bottom-grid">
      <section class="panel"><div class="panel-head"><h2>Node health</h2><button class="text-button" @click="choose(selected,'Alerts')">Alerts <Icon name="right"/></button></div><div v-if="!node.alerts?.length" class="empty-cell">No current conditions reported</div><div v-for="(condition,i) in node.alerts" :key="i" class="condition"><Icon :name="condition.severity==='info'?'agent':'alerts'"/><div><strong>{{condition.message}}</strong><small>{{condition.severity}}</small></div></div></section>
      <section class="panel"><div class="panel-head"><h2>Storage health</h2><button class="text-button" @click="choose(selected,'Storage')">Details <Icon name="right"/></button></div><div class="wear-summary"><span class="state" :class="'text-'+wear(sample).tone"><span class="dot" :class="wear(sample).tone"></span>{{wear(sample).text}}</span><small>Lifetime A / B</small><code>{{sample?.lifetime||'Unavailable'}}</code><small>Pre-EOL {{sample?.pre_eol||'Unavailable'}}</small></div></section>
     </div>
    </template>
    <section v-else-if="view==='System'" class="panel"><div class="panel-head"><h2>System inventory</h2></div><dl class="detail-list"><dt>Hostname</dt><dd>{{sample?.host||'—'}}</dd><dt>Architecture</dt><dd>{{sample?.arch||'—'}}</dd><dt>Kernel</dt><dd>{{sample?.kernel||'—'}}</dd><dt>CPU cores</dt><dd>{{sample?.cores||'—'}}</dd><dt>Installed memory</dt><dd>{{bytes(sample?.ram_total)}}</dd><dt>Swap used / total</dt><dd>{{bytes(sample?.swap_used)}} / {{bytes(sample?.swap_total)}}</dd><dt>Uptime</dt><dd>{{uptime(sample?.uptime)}}</dd><dt>Load average</dt><dd>{{num(sample?.load)}} / {{num(sample?.load5)}} / {{num(sample?.load15)}}</dd><dt>CPU frequency</dt><dd>{{freq(sample?.cpu_freq_hz)}} / {{freq(sample?.cpu_max_freq_hz)}}</dd><dt>Governor</dt><dd>{{sample?.cpu_governor||'—'}}</dd><dt>Runnable / total processes</dt><dd>{{sample?.processes_running??'—'}} / {{sample?.processes_total??'—'}}</dd><dt>Disk read / write</dt><dd>{{ioRate(sample?.disk_read_bps)}} / {{ioRate(sample?.disk_write_bps)}}</dd><dt>Cooling devices</dt><dd>{{coolingLabel(sample)}}</dd></dl></section>
    <template v-else-if="view==='Network'">
     <section class="panel"><div class="panel-head"><h2>Network throughput</h2><span class="quiet">Aggregate non-loopback interfaces</span></div><div class="resource-grid two"><div class="resource-item"><div class="resource-head"><Icon name="network"/><div><small>Receive</small><strong>{{num(sample?.rx==null?null:sample.rx/1e6,' Mb/s')}}</strong></div></div></div><div class="resource-item"><div class="resource-head"><Icon name="network"/><div><small>Transmit</small><strong>{{num(sample?.tx==null?null:sample.tx/1e6,' Mb/s')}}</strong></div></div></div></div></section>
     <section class="panel"><div class="panel-head"><div><h2>Network history</h2><small>{{node.address}}</small></div><div class="ranges" aria-label="History range"><button v-for="r in ranges" :key="r" @click="setRange(r)" :aria-pressed="range===r">{{r}}</button></div></div><HistoryChart :key="selected+'-'+range" network :points="history" :start="windowStart" :end="windowEnd" :step="bucketStep" :loading="historyLoading"/></section>
    </template>
    <section v-else-if="view==='Storage'" class="panel"><div class="panel-head"><h2>Root filesystem &amp; eMMC</h2><span class="state" :class="'text-'+wear(sample).tone"><span class="dot" :class="wear(sample).tone"></span>{{wear(sample).text}}</span></div><div class="storage-usage"><div><strong>{{pct(sample?.disk_used,sample?.disk_total)}}</strong><span>{{bytes(sample?.disk_used)}} / {{bytes(sample?.disk_total)}}</span></div><div class="meter large" v-if="ratio(sample?.disk_used,sample?.disk_total)!=null"><i :class="{hot:(ratio(sample?.disk_used,sample?.disk_total)??0)>=95,warning:(ratio(sample?.disk_used,sample?.disk_total)??0)>=85}" :style="{width:pct(sample?.disk_used,sample?.disk_total)}"></i></div></div><dl class="detail-list"><dt>eMMC model</dt><dd>{{sample?.emmc||'Unavailable'}}</dd><dt>Lifetime A / B</dt><dd><code>{{sample?.lifetime||'Unavailable'}}</code></dd><dt>Pre-EOL</dt><dd><code>{{sample?.pre_eol||'Unavailable'}}</code></dd></dl><p class="note">Endurance estimates are device-reported ranges, not precise remaining life. Back up data on high-wear devices.</p></section>
    <section v-else-if="view==='Services'" class="panel"><div class="panel-head"><div><h2>Reported service state</h2><small>Read-only systemd snapshot · {{stamp(sample?.services_at)}}</small></div></div><p v-if="!sample?.services||!Object.keys(sample.services).length" class="empty-cell">Service data unavailable</p><div v-else class="tablewrap" tabindex="0" aria-label="Services table"><table><thead><tr><th>Unit</th><th>Last reported state</th></tr></thead><tbody><tr v-for="(status,name) in sample.services" :key="name"><td>{{name}}</td><td><span class="state"><span class="dot" :class="status==='active'?'good':status==='failed'?'bad':'muted'"></span>{{status}}</span></td></tr></tbody></table></div></section>
    <section v-else-if="view==='Agent'" class="panel"><div class="panel-head"><h2>Telemetry agent</h2><span class="state"><span class="dot" :class="stateClass(node.state)"></span>{{prettyState(node.state)}}</span></div><dl class="detail-list"><dt>Latest sample</dt><dd>{{stamp(sample?.at)}}</dd><dt>Sequence</dt><dd>{{sample?.seq||'—'}}</dd><dt>Transport</dt><dd>HTTPS push</dd><dt>Remote execution</dt><dd>Disabled</dd></dl></section>
    <section v-else-if="view==='Alerts'" class="panel"><div class="panel-head"><div><h2>Alert history</h2><small>Acknowledgment does not resolve a condition</small></div><span class="quiet">{{nodeAlerts.filter(a=>!a.resolved).length}} active</span></div><p v-if="!nodeAlerts.length" class="empty-cell">No recorded alerts</p><div v-else class="tablewrap" tabindex="0" aria-label="Alerts table"><table class="alert-table"><thead><tr><th>Severity</th><th>Condition</th><th>State</th><th>Opened</th><th>Action</th></tr></thead><tbody><tr v-for="a in nodeAlerts" :key="a.id"><td><span class="state" :class="'text-'+(a.severity==='critical'?'bad':'warn')"><span class="dot" :class="a.severity==='critical'?'bad':'warn'"></span>{{a.severity}}</span></td><td>{{a.message}}</td><td>{{a.resolved?'Resolved':a.ack_at?'Acknowledged':'Active'}}</td><td>{{stamp(a.opened)}}</td><td><button v-if="role==='admin'&&!a.resolved&&!a.ack_at" @click="ackAlert(a.id)">Acknowledge</button><span v-else>—</span></td></tr></tbody></table></div></section>
    <section v-else-if="view==='Console'" class="panel console-panel"><div class="panel-head"><h2>Shell</h2><span class="state"><span class="dot" :class="consoleState==='Connected'?'good':consoleState==='Connection error'?'bad':'muted'"></span>{{consoleState}}</span></div>
     <p v-if="!node.console||role!=='admin'" class="empty-cell">Console unavailable for this node or role</p>
     <template v-else>
      <form @submit.prevent="connect" class="consoleform"><template v-if="!consoleResumeAvailable"><label for="reauth">Confirm admin password</label><input id="reauth" type="password" autocomplete="current-password" v-model="consolePassword" required :disabled="consoleBusy||consoleState==='Connecting'||consoleState==='Connected'"></template><button class="primary" :disabled="consoleBusy||consoleState==='Connecting'||consoleState==='Connected'">{{consoleResumeAvailable?'Resume session':'Connect'}}</button><button type="button" :disabled="consoleState!=='Connected'" @click="detachConsole">Detach</button><button type="button" :disabled="!savedConsoleSession(selected)" @click="endConsole">End session</button></form>
      <p v-if="consoleError" class="form-error" role="alert">{{consoleError}}</p>
      <div class="terminal-stage"><div ref="terminalEl" class="terminal" :aria-label="'SSH terminal for '+node.name"></div><div v-if="consoleState==='Disconnected'&&!term" class="terminal-empty"><Icon name="console"/><strong>Console disconnected</strong><span>{{consoleResumeAvailable?'Resume the existing shell':'Confirm admin password to open an SSH session'}}</span></div></div>
      <div class="console-foot">SSH · Pinned host key · Detached sessions resume for 30 min · 60 min maximum</div>
     </template>
    </section>
   </template>
   <div v-else class="empty-panel">Selected node is unavailable <button @click="choose('','Summary')">Return to Datacenter</button></div>
  </main>
 </div>
 <section class="tasks" aria-label="Task history"><div class="taskbar"><button class="task-toggle" :aria-expanded="tasksOpen" aria-controls="task-table" @click="tasksOpen=!tasksOpen"><Icon name="tasks"/><strong>Task history</strong><small>{{events.length}} recent events</small><Icon :name="tasksOpen?'down':'up'"/></button><span class="update-status"><span class="dot" :class="error?'warn':lastRefresh?'good':'muted'"></span>{{refreshing?'Refreshing':lastRefresh?'Updated '+shortTime(lastRefresh):'Awaiting data'}}</span></div><div v-if="tasksOpen" id="task-table" class="tablewrap task-table" tabindex="0" aria-label="Recent events table"><table><thead><tr><th>Time</th><th>Actor</th><th>Event</th><th>Node</th></tr></thead><tbody><tr v-for="(e,i) in events" :key="i"><td>{{stamp(e.at)}}</td><td>{{e.actor}}</td><td>{{e.kind}}</td><td>{{e.node?nodeName(e.node):'—'}}</td></tr><tr v-if="!events.length"><td colspan="4" class="empty-cell">No events</td></tr></tbody></table></div></section>
</div>
</template>
