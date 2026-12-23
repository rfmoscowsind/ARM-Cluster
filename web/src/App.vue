<script setup lang="ts">
import {ref,computed,onMounted,onUnmounted,nextTick} from 'vue'
import {Terminal} from '@xterm/xterm'
import {FitAddon} from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import Icon from './Icon.vue'
import HistoryChart from './HistoryChart.vue'
import FleetDashboard from './FleetDashboard.vue'
import FleetManagement from './FleetManagement.vue'
import {storageHealth,filesystemFree,agentVersionLabel} from './telemetry'

const views=['Summary','Console','System','Network','Storage','Services','Agent','SSH Keys','Power Management','Tasks','Alerts']
const datacenterViews=['Summary','Nodes','Agent Management','Provisioning','SSH Keys','Tasks','Alerts','Events']
const fleetIntent=ref('')
const ranges=['1h','24h','7d','30d','90d','1y']
const role=ref(''),username=ref('admin'),password=ref(''),error=ref(''),nodes=ref<any[]>([]),selected=ref(''),view=ref('Summary'),events=ref<any[]>([]),alertRows=ref<any[]>([]),history=ref<any[]>([]),clusterHistory=ref<any[]>([]),theme=ref<'dark'|'light'>('dark')
const range=ref('1h'),windowStart=ref(0),windowEnd=ref(0),bucketStep=ref(5000),search=ref(''),treeOpen=ref(false),clusterOpen=ref(true),tasksOpen=ref(false),firstLoad=ref(true),historyLoading=ref(false),lastRefresh=ref(0),refreshing=ref(false),authBusy=ref(false),booting=ref(true),showPassword=ref(false)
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
const wear = storageHealth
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
function viewIcon(v:string){const icons:Record<string,string>={Summary:'summary',Nodes:'node',Console:'console',System:'system',Network:'network',Storage:'storage',Services:'services',Agent:'agent','Agent Management':'agent',Provisioning:'node','SSH Keys':'system','Power Management':'system',Tasks:'tasks',Alerts:'alerts',Events:'tasks'};return icons[v]||'summary'}
function closeConsole(){
 consoleEpoch++;const old=ws;ws=undefined;old?.close();observer?.disconnect();observer=undefined;cancelAnimationFrame(fitFrame);term?.dispose();term=undefined;consoleState.value='Disconnected';consolePassword.value='';consoleError.value=''
}
function resetSession(){fleetIntent.value='';epoch++;closeConsole();clearConsoleSessions();consoleResumeAvailable.value=false;role.value='';nodes.value=[];history.value=[];clusterHistory.value=[];events.value=[];alertRows.value=[];selected.value='';view.value='Summary';range.value='1h';search.value='';treeOpen.value=false;clusterOpen.value=true;tasksOpen.value=false;firstLoad.value=true;lastRefresh.value=0;refreshing.value=false;historyLoading.value=false;clusterHistoryAt=0;error.value='';password.value='';username.value='admin'}
async function loadClusterHistory(e:number,source:any[]){
 const targets=source.filter(n=>n.state==='fresh'&&n.sample)
 if(!targets.length){clusterHistory.value=[];clusterHistoryAt=Date.now();historyLoading.value=false;return}
 const result=await Promise.all(targets.map(async target=>({target,data:await api('nodes/'+target.id+'/history?range='+range.value)})))
 if(e!==epoch)return
 const step=Math.max(15000,result[0].data.step)
 const keys=['cpu','ram','rx','tx','temp','cpu_freq_hz','disk_read_bps','disk_write_bps']
 const maps=result.map(row=>{
  const grouped=new Map<number,any[]>()
  for(const p of row.data.points){
   const at=Math.floor(p.at/step)*step
   if(!grouped.has(at))grouped.set(at,[])
   grouped.get(at)!.push(p)
  }
  return new Map([...grouped].map(([at,points])=>{
   const bucket:any={at,count:points.reduce((sum,p)=>sum+(p.count||0),0)}
   for(const key of keys){
    const values=points.filter(p=>typeof p[key]==='number'&&Number.isFinite(p[key]))
    bucket[key]=values.length?values.reduce((sum,p)=>sum+p[key],0)/values.length:null
   }
   return [at,bucket]
  }))
 })
 const times=[...new Set(maps.flatMap(m=>[...m.keys()]))].sort((a,b)=>a-b)
 const cores=result.reduce((v,row)=>v+(row.target.sample?.cores||0),0)
 const memory=result.reduce((v,row)=>v+(row.target.sample?.ram_total||0),0)
 clusterHistory.value=times.map(at=>{
  const points=maps.map(m=>m.get(at))
  const ready=(k:string)=>points.every(p=>typeof p?.[k]==='number')
  const sum=(k:string)=>ready(k)?points.reduce((v,p)=>v+p[k],0):null
  const tempByNode:Record<string,number|null>={}
  result.forEach((row,i)=>{tempByNode[row.target.id]=points[i]?.temp??null})
  return {at,count:points.reduce((v,p)=>v+(p?.count||0),0),
   cpu:ready('cpu')&&cores?result.reduce((v,row,i)=>v+points[i].cpu*row.target.sample.cores,0)/cores:null,
   ram:ready('ram')&&memory?result.reduce((v,row,i)=>v+points[i].ram*row.target.sample.ram_total,0)/memory:null,
   rx:sum('rx'),tx:sum('tx'),tempByNode,
   cpu_freq_hz:ready('cpu_freq_hz')?sum('cpu_freq_hz')!/result.length:null,
   disk_read_bps:sum('disk_read_bps'),disk_write_bps:sum('disk_write_bps')}
 })
 windowStart.value=Math.floor(Math.min(...result.map(r=>r.data.start))/step)*step
 windowEnd.value=Math.max(...result.map(r=>r.data.end));bucketStep.value=step
 clusterHistoryAt=Date.now();historyLoading.value=false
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
function openPower(action:string){choose(selected.value,'Power Management');fleetIntent.value=action}
function choose(id:string,v='Summary'){fleetIntent.value='';epoch++;closeConsole();selected.value=id;view.value=v;consoleResumeAvailable.value=v==='Console'&&Boolean(savedConsoleSession(id));if(id&&!filteredNodes.value.some(n=>n.id===id))search.value='';treeOpen.value=false;saveConsoleNavigation();resetHistory();refresh()}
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
<div v-else-if="!role" class="login login-page">
 <section class="login-shell" aria-label="MADN ARM Manager sign in">
  <div class="login-panel">
   <a class="login-brand-v2" href="#" aria-label="MADN ARM Manager">
    <svg class="login-logo" viewBox="0 0 48 48" role="img" aria-label="MADN">
     <defs><linearGradient id="madnLogo" x1="0" y1="0" x2="1" y2="1"><stop stop-color="#39B8FF"/><stop offset="1" stop-color="#0757E8"/></linearGradient></defs>
     <path d="M5 38 12 8q1-4 5-4h3l8 16 8-16h3q4 0 5 4l7 30H39l-4-18-7 13h-2l-7-13-4 18Z" fill="url(#madnLogo)" transform="translate(-2 2) scale(.94)"/>
    </svg>
    <span><strong>MADN</strong><b>ARM Manager</b></span>
   </a>
   <div class="login-copy">
    <span class="login-eyebrow">PHYSICAL ARM INFRASTRUCTURE</span>
    <h1>Welcome to <span>MADN ARM Manager</span></h1>
    <p>Sign in to your account to continue.</p>
   </div>
   <form class="auth-form" @submit.prevent="login">
    <div class="auth-field">
     <label for="username">Username</label>
     <div class="auth-input-wrap">
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2M12 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8Z"/></svg>
      <input id="username" v-model="username" type="text" autocomplete="username" required placeholder="Enter your username">
     </div>
    </div>
    <div class="auth-field">
     <label for="password">Password</label>
     <div class="auth-input-wrap">
      <svg viewBox="0 0 24 24" aria-hidden="true"><rect x="4" y="10" width="16" height="11" rx="2"/><path d="M8 10V7a4 4 0 1 1 8 0v3M12 14v3"/></svg>
      <input id="password" v-model="password" :type="showPassword?'text':'password'" autocomplete="current-password" required placeholder="Enter your password">
      <button class="password-toggle" type="button" :aria-label="showPassword?'Hide password':'Show password'" :aria-pressed="showPassword" @click="showPassword=!showPassword">
       <svg v-if="!showPassword" viewBox="0 0 24 24" aria-hidden="true"><path d="M2 12s3.6-7 10-7 10 7 10 7-3.6 7-10 7S2 12 2 12Z"/><circle cx="12" cy="12" r="3"/></svg>
       <svg v-else viewBox="0 0 24 24" aria-hidden="true"><path d="m3 3 18 18M10.6 10.6a2 2 0 0 0 2.8 2.8M9.9 5.2A10.8 10.8 0 0 1 12 5c6.4 0 10 7 10 7a16 16 0 0 1-3.1 3.8M6.2 6.2C3.5 8 2 12 2 12s3.6 7 10 7a10 10 0 0 0 4-.8"/></svg>
      </button>
     </div>
    </div>
    <p v-if="error" role="alert" class="form-error">{{error}}</p>
    <button :disabled="authBusy" class="primary auth-submit">{{authBusy?'Signing in…':'Sign In'}}</button>
   </form>
   <div class="login-secure-note">
    <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 22s8-4 8-11V5l-8-3-8 3v6c0 7 8 11 8 11Z"/><path d="m9 12 2 2 4-4"/></svg>
    <span>Secure access to your workspace</span>
   </div>
   <div class="login-copyright">MADN NETWORK <span>·</span> INFRASTRUCTURE MANAGEMENT</div>
  </div>
  <div class="login-visual" aria-hidden="true">
   <div class="visual-glow visual-glow-one"></div><div class="visual-glow visual-glow-two"></div>
   <svg class="login-illustration" viewBox="0 0 760 680" role="presentation">
    <defs>
     <linearGradient id="visualBg" x1="0" y1="0" x2="1" y2="1"><stop stop-color="#244DEB"/><stop offset=".52" stop-color="#0878F5"/><stop offset="1" stop-color="#20B9F0"/></linearGradient>
     <linearGradient id="screenFace" x1="0" y1="0" x2="1" y2="1"><stop stop-color="#102B82"/><stop offset="1" stop-color="#0753C9"/></linearGradient>
     <linearGradient id="deviceTop" x1="0" y1="0" x2="1" y2="1"><stop stop-color="#55D7FF"/><stop offset="1" stop-color="#1688F4"/></linearGradient>
     <linearGradient id="platformTop" x1="0" y1="0" x2="1" y2="1"><stop stop-color="#54DFFF"/><stop offset="1" stop-color="#0874EE"/></linearGradient>
     <filter id="softShadow" x="-30%" y="-30%" width="160%" height="170%"><feGaussianBlur stdDeviation="12"/></filter>
    </defs>
    <ellipse cx="386" cy="570" rx="280" ry="35" fill="#052E91" opacity=".28" filter="url(#softShadow)"/>
    <path d="m90 482 280-162 300 174-281 164Z" fill="#0639B9" opacity=".9"/>
    <path d="m90 463 280-162 300 174-281 163Z" fill="url(#platformTop)" stroke="#70E7FF" stroke-width="2"/>
    <path d="m90 463 0 22 299 174v-20Z" fill="#0746C6"/><path d="m389 659 281-163v-21L389 637Z" fill="#073AAE"/>
    <g opacity=".24" fill="#A9F4FF"><path d="m132 460 61-35 60 35-61 36Z"/><path d="m508 500 43-25 43 25-43 25Z"/><path d="m310 565 36-21 36 21-36 21Z"/></g>
    <g transform="translate(265 105)">
     <path d="m0 83 190-110 191 110v236L191 429 0 319Z" fill="#062F9F" opacity=".55"/>
     <path d="m20 75 170-98 171 98v207L190 380 20 282Z" fill="#B6F6FF" opacity=".95"/>
     <path d="m32 77 158-91 158 91v192l-158 91-158-91Z" fill="url(#screenFace)" stroke="#83E7FF" stroke-width="4"/>
     <path d="m54 89 136-78 136 78v162l-136 79-136-79Z" fill="#1767D9"/>
     <path d="M77 115h92v10H77zm0 25h63v7H77zm0 20h72v7H77z" fill="#40C9FF" opacity=".8"/>
     <path d="M203 226v-60h17v60zm31 0v-93h17v93zm31 0v-72h17v72zm31 0v-119h17v119z" fill="#67E8FF"/>
     <path d="m83 72 22-13 20 12-22 13Z" fill="#54DFFF"/><text x="92" y="73" fill="#B8F8FF" font-size="21" font-weight="700">M</text>
     <path d="m170 382 38 22-18 27-47-27Z" fill="#D8FAFF"/><path d="m181 405 9 26 18-27" fill="#68DFFF"/>
    </g>
    <g transform="translate(90 315)">
     <path d="m0 62 89-51 94 54-90 52Z" fill="#8AF0FF"/><path d="m0 62v68l93 54v-67Z" fill="#0A69D8"/><path d="m93 117 90-52v67l-90 52Z" fill="#0848BE"/>
     <path d="m0 62 89-51 94 54-90 52Z" fill="url(#deviceTop)" stroke="#9AF4FF" stroke-width="2"/>
     <path d="m35 50 54-31 55 32-54 31Z" fill="#0B55C8"/><path d="m35 50v32l55 31V81Z" fill="#063DAD"/><path d="m90 81 54-30v32l-54 30Z" fill="#0738A0"/>
     <path d="m51 50 30-17 18 10-30 17Z" fill="#64DFFF"/><circle cx="55" cy="94" r="4" fill="#79F5FF"/>
    </g>
    <g transform="translate(487 365) scale(.88)">
     <path d="m0 62 89-51 94 54-90 52Z" fill="#8AF0FF"/><path d="m0 62v68l93 54v-67Z" fill="#0A69D8"/><path d="m93 117 90-52v67l-90 52Z" fill="#0848BE"/>
     <path d="m0 62 89-51 94 54-90 52Z" fill="url(#deviceTop)" stroke="#9AF4FF" stroke-width="2"/>
     <path d="m35 50 54-31 55 32-54 31Z" fill="#0B55C8"/><path d="m35 50v32l55 31V81Z" fill="#063DAD"/><path d="m90 81 54-30v32l-54 30Z" fill="#0738A0"/>
     <path d="m51 50 30-17 18 10-30 17Z" fill="#64DFFF"/><circle cx="55" cy="94" r="4" fill="#79F5FF"/>
    </g>
    <g transform="translate(328 475) scale(.72)">
     <path d="m0 62 89-51 94 54-90 52Z" fill="#8AF0FF"/><path d="m0 62v68l93 54v-67Z" fill="#0A69D8"/><path d="m93 117 90-52v67l-90 52Z" fill="#0848BE"/>
     <path d="m0 62 89-51 94 54-90 52Z" fill="url(#deviceTop)" stroke="#9AF4FF" stroke-width="2"/>
     <path d="m35 50 54-31 55 32-54 31Z" fill="#0B55C8"/><path d="m35 50v32l55 31V81Z" fill="#063DAD"/><path d="m90 81 54-30v32l-54 30Z" fill="#0738A0"/>
    </g>
    <g transform="translate(112 112)"><rect width="116" height="82" rx="12" fill="#0B49C6" stroke="#59DFFF" stroke-width="2"/><path d="M24 60V43h12v17zm24 0V28h12v32zm24 0V16h12v44z" fill="#75EDFF"/><path d="M20 68h78" stroke="#4AC8FF" stroke-width="3" opacity=".6"/></g>
    <g transform="translate(555 100)"><rect width="104" height="72" rx="11" fill="#5BDDFB" opacity=".85"/><path d="M22 46V28h12v18zm22 0V19h12v27zm22 0V35h12v11z" fill="#D8FCFF"/></g>
    <g transform="translate(572 216)"><rect width="88" height="65" rx="11" fill="#143EB7" stroke="#52DFFF" stroke-width="2"/><text x="25" y="46" font-size="36" font-weight="700" fill="#75E9FF">M</text></g>
    <g fill="#8DF3FF"><circle cx="75" cy="270" r="5"/><circle cx="236" cy="85" r="4"/><circle cx="650" cy="330" r="5"/><circle cx="490" cy="75" r="4"/></g>
   </svg>
  </div>
 </section>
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
   <div class="pagehead" :class="{'compact-node-head':selected&&view==='Summary','compact-fleet-head':!selected&&view==='Summary'}">
    <div v-if="selected || view !== 'Summary'" class="page-title">
     <div class="crumb"><span>Datacenter</span><Icon name="right"/><span v-if="selected">ARM Cluster</span><Icon v-if="selected" name="right"/><span>{{selected?node?.name:view}}</span></div>
     <h1>{{selected?node?.name+' · '+view:view==='Summary'?'Datacenter overview':view}}</h1>
     <p v-if="!selected||view!=='Summary'" class="page-subtitle">{{selected?node?.address+' · '+(sample?.arch||'Physical node'):'MADN ARM Cluster · Physical node infrastructure'}}</p>
    </div>
    <h1 v-else class="compact-fleet-title">Datacenter · Summary</h1>
    <div class="page-actions">
     <button v-if="node&&role==='admin'&&view==='Summary'" @click="openPower('reboot')">Reboot</button>
     <button v-if="node&&role==='admin'&&view==='Summary'" @click="openPower('shutdown')">Shutdown</button>
     <button v-if="node&&role==='admin'&&node.console&&view!=='Console'" @click="choose(selected,'Console')"><Icon name="console"/>Console</button>
     <button class="toolbar-button" :disabled="refreshing" aria-label="Refresh telemetry" title="Refresh telemetry" @click="refresh"><Icon name="refresh"/>Refresh</button>
    </div>
   </div>
   <div v-if="error" class="notice danger" role="alert">{{error}}. Displayed data may be stale.</div>
   <div v-if="firstLoad" class="empty-panel" role="status">Loading infrastructure…</div>
   <template v-else-if="!selected">
    <template v-if="view==='Summary'">
     <FleetDashboard :nodes="nodes" :history="clusterHistory" :start="windowStart" :end="windowEnd" :step="bucketStep" :loading="historyLoading" :range="range" :events="events" :alerts="alertRows" @select="(id)=>choose(id)" @range="setRange" @open-events="choose('','Events')" @open-alerts="choose('','Alerts')" @manage="v=>choose('',v)"/>
    </template>
    <template v-else-if="view==='Nodes'">
     <section class="panel"><div class="panel-head"><div><h2>Node inventory</h2><small>Registered ARM devices</small></div><span class="quiet">{{nodes.length}} nodes</span></div><div class="tablewrap"><table><thead><tr><th>Node</th><th>Hardware</th><th>Address</th><th>Status</th><th>Memory</th><th>Root storage</th><th>Temperature</th><th>eMMC health</th></tr></thead><tbody><tr v-for="n in nodes" :key="n.id"><td><button class="link node-link" @click="choose(n.id)">{{n.name}}</button></td><td class="hardware-cell"><strong>{{n.soc_model||'SoC not recorded'}}</strong><small>{{n.cpu_topology||'CPU topology not recorded'}}</small><small>{{n.board_model||'Board model not recorded'}}</small></td><td>{{n.address}}</td><td><span class="state"><span class="dot" :class="stateClass(n.state)"></span>{{prettyState(n.state)}}</span></td><td>{{bytes(n.sample?.ram_used)}} / {{bytes(n.sample?.ram_total)}}</td><td>{{bytes(n.sample?.disk_used)}} / {{bytes(n.sample?.disk_total)}}</td><td>{{num(n.sample?.temp,' °C')}}</td><td><span class="state" :class="'text-'+wear(n.sample).tone">{{wear(n.sample).text}}</span></td></tr></tbody></table></div></section>
    </template>
    <template v-else-if="view==='Alerts'">
     <section class="panel"><div class="panel-head"><div><h2>Cluster alerts</h2><small>Active and resolved conditions</small></div><span class="quiet">{{activeAlerts.length}} active</span></div><div class="tablewrap"><table><thead><tr><th>Severity</th><th>Node</th><th>Condition</th><th>State</th><th>Opened</th><th>Action</th></tr></thead><tbody><tr v-for="a in alertRows" :key="a.id"><td><span class="state" :class="'text-'+(a.severity==='critical'?'bad':'warn')"><span class="dot" :class="a.severity==='critical'?'bad':'warn'"></span>{{a.severity}}</span></td><td>{{nodeName(a.node)}}</td><td>{{a.message}}</td><td>{{a.resolved?'Resolved':a.ack_at?'Acknowledged':'Active'}}</td><td>{{stamp(a.opened)}}</td><td><button v-if="role==='admin'&&!a.resolved&&!a.ack_at" class="row-action" @click="ackAlert(a.id)">Acknowledge</button><button v-else class="row-action" @click="choose(a.node,'Alerts')">Open node</button></td></tr><tr v-if="!alertRows.length"><td colspan="6" class="empty-cell">No alerts recorded</td></tr></tbody></table></div></section>
    </template>
    <FleetManagement v-else-if="['Agent Management','Provisioning','SSH Keys','Tasks'].includes(view)" :mode="view" :nodes="nodes" :role="role" :api="api" @refresh="refresh"/>
    <template v-else-if="view==='Events'">
     <section class="panel"><div class="panel-head"><div><h2>Task history</h2><small>Recent management operations</small></div><span class="quiet">{{events.length}} events</span></div><div class="tablewrap"><table><thead><tr><th>Time</th><th>Actor</th><th>Event</th><th>Node</th></tr></thead><tbody><tr v-for="(e,i) in events" :key="i"><td>{{stamp(e.at)}}</td><td>{{e.actor}}</td><td>{{e.kind}}</td><td>{{e.node?nodeName(e.node):'—'}}</td></tr><tr v-if="!events.length"><td colspan="4" class="empty-cell">No events</td></tr></tbody></table></div></section>
    </template>
   </template>
   <template v-else-if="node">
    <div v-if="view==='Summary'" class="compact-node-meta"><span class="state"><span class="dot" :class="stateClass(node.state)"></span>{{prettyState(node.state)}}</span><span>{{node.address}}</span><span class="compact-last-sample">Last sample {{stamp(sample?.at)}}<span v-if="sample" class="compact-received"> · Received {{stamp(node.received)}}</span></span></div>
    <div v-else class="statusline"><span class="state"><span class="dot" :class="stateClass(node.state)"></span>{{prettyState(node.state)}}</span><span>Received {{stamp(node.received)}}</span><span v-if="sample">Uptime {{uptime(sample.uptime)}}</span><span class="status-host">{{sample?.host||node.address}}</span></div>
    <div v-if="!sample&&view!=='Console'" class="notice">No telemetry has been received for this node</div>
    <template v-if="view==='Summary'">
     <div class="compact-node-summary">
     <section class="panel node-overview"><div class="panel-head"><h2>Node overview</h2><span class="quiet">{{sample?'Latest sample':'No sample'}}</span></div>
      <div class="node-overview-grid">
       <section class="node-overview-section"><h3>System</h3><dl class="detail-list compact-details"><dt>Hostname</dt><dd>{{sample?.host||'—'}}</dd><dt>Board model</dt><dd>{{node.board_model||'Not recorded'}}</dd><dt>SoC</dt><dd>{{node.soc_model||'Not recorded'}}</dd><dt>CPU topology</dt><dd>{{node.cpu_topology||'Not recorded'}}</dd><dt>Architecture</dt><dd>{{sample?.arch||'—'}}</dd><dt>CPU cores</dt><dd>{{sample?.cores??'—'}}</dd><dt>Kernel</dt><dd>{{sample?.kernel||'—'}}</dd><dt>Uptime</dt><dd>{{uptime(sample?.uptime)}}</dd></dl></section>
       <section class="node-overview-section"><h3>Resource usage</h3><div class="resource-stack node-stats">
       <div class="resource-line"><div><span>CPU utilization</span><b>{{num(sample?.cpu,'%')}}</b></div><div class="meter"><i :style="{width:(sample?.cpu||0)+'%'}"></i></div></div>
       <div class="resource-line"><div><span>Memory</span><b>{{pct(sample?.ram_used,sample?.ram_total)}}</b></div><div class="resource-sub">{{bytes(sample?.ram_used)}} / {{bytes(sample?.ram_total)}}</div><div class="meter"><i :style="{width:(ratio(sample?.ram_used,sample?.ram_total)??0)+'%'}"></i></div></div>
       <div class="resource-line"><div><span>Root filesystem</span><b>{{pct(sample?.disk_used,sample?.disk_total)}}</b></div><div class="resource-sub">{{bytes(sample?.disk_used)}} / {{bytes(sample?.disk_total)}}</div><div class="meter"><i :class="{hot:(ratio(sample?.disk_used,sample?.disk_total)??0)>=95,warning:(ratio(sample?.disk_used,sample?.disk_total)??0)>=85}" :style="{width:(ratio(sample?.disk_used,sample?.disk_total)??0)+'%'}"></i></div></div>
       <div class="resource-line"><div><span>Temperature</span><b>{{num(sample?.temp,' °C')}}</b></div></div>
      </div></section>
       <section class="node-overview-section node-overview-hardware"><h3>Hardware telemetry</h3><dl class="detail-list compact-details"><dt title="Current CPU cpufreq policy frequency compared with the maximum reported by the kernel.">CPU frequency</dt><dd>{{freq(sample?.cpu_freq_hz)}} / {{freq(sample?.cpu_max_freq_hz)}}</dd><dt title="Linux CPU frequency policy; performance requests the highest available policy frequency.">Governor</dt><dd>{{sample?.cpu_governor||'Unavailable'}}</dd><dt title="Average runnable or uninterruptible task queue over 1, 5 and 15 minutes; compare with this node’s core count.">Load · 1 / 5 / 15 min</dt><dd>{{num(sample?.load)}} / {{num(sample?.load5)}} / {{num(sample?.load15)}}</dd><dt title="Runnable tasks / total process count; the first number is not CPU utilization.">Processes · run / total</dt><dd>{{sample?.processes_running??'—'}} / {{sample?.processes_total??'—'}}</dd><dt title="Short-window block-device throughput; zero can simply mean the device was idle during the sample interval.">Disk read / write</dt><dd><span>{{ioRate(sample?.disk_read_bps)}} read</span> / <span>{{ioRate(sample?.disk_write_bps)}} write</span></dd><dt title="Kernel cooling-device state counters, not a physical fan count or a direct thermal-throttling counter.">Cooling devices</dt><dd>{{coolingLabel(sample)}}</dd></dl><p class="compact-cooling">{{coolingDetails(sample)}}</p></section>
      </div>
     </section>
     <section class="panel history-panel compact-node-history"><div class="panel-head"><div><h2>Resource history</h2><small>Persisted measurements · shared time range</small></div><div class="ranges" aria-label="History range"><button v-for="r in ranges" :key="r" @click="setRange(r)" :aria-pressed="range===r">{{r}}</button></div></div><div class="monitoring-grid">
<section class="monitor-chart"><div class="monitor-chart-head"><strong>CPU &amp; memory</strong></div><HistoryChart compact :key="selected+'-resource-'+range" mode="resource" :points="history" :start="windowStart" :end="windowEnd" :step="bucketStep" :loading="historyLoading"/></section>
<section class="monitor-chart"><div class="monitor-chart-head"><strong>Network RX / TX</strong></div><HistoryChart compact :key="selected+'-network-'+range" mode="network" :points="history" :start="windowStart" :end="windowEnd" :step="bucketStep" :loading="historyLoading"/></section>
<section class="monitor-chart"><div class="monitor-chart-head"><strong>Temperature</strong></div><HistoryChart compact :key="selected+'-temperature-'+range" mode="temperature" :points="history" :start="windowStart" :end="windowEnd" :step="bucketStep" :loading="historyLoading"/></section>
<section class="monitor-chart"><div class="monitor-chart-head"><strong>CPU frequency &amp; disk I/O</strong></div><HistoryChart compact :key="selected+'-hardware-'+range" mode="hardware" :points="history" :start="windowStart" :end="windowEnd" :step="bucketStep" :loading="historyLoading"/></section>
</div><p class="compact-history-note">Missing samples remain gaps · {{bucketStep>=60000?'Bucket averages':(bucketStep/1000)+'-second buckets'}}</p></section>
     </div>
     <div class="bottom-grid">
      <section class="panel"><div class="panel-head"><h2>Node health</h2><button class="text-button" @click="choose(selected,'Alerts')">Alerts <Icon name="right"/></button></div><div v-if="!node.alerts?.length" class="empty-cell">No current conditions reported</div><div v-for="(condition,i) in node.alerts" :key="i" class="condition"><Icon :name="condition.severity==='info'?'agent':'alerts'"/><div><strong>{{condition.message}}</strong><small>{{condition.severity}}</small></div></div></section>
      <section class="panel"><div class="panel-head"><h2>Storage health</h2><button class="text-button" @click="choose(selected,'Storage')">Details <Icon name="right"/></button></div><div class="wear-summary"><div class="wear-summary-head"><span class="state" :class="'text-'+wear(sample).tone"><span class="dot" :class="wear(sample).tone"></span>{{wear(sample).text}}</span><small title="eMMC EXT_CSD endurance indicators; not filesystem capacity.">eMMC endurance</small></div><div class="wear-summary-grid"><div><small>Lifetime A</small><strong>{{wear(sample).aLabel}}</strong><code>{{wear(sample).aRaw}}</code></div><div><small>Lifetime B</small><strong>{{wear(sample).bLabel}}</strong><code>{{wear(sample).bRaw}}</code></div><div><small>Pre-EOL</small><strong>{{wear(sample).preLabel}}</strong><code>{{wear(sample).preRaw}}</code></div></div><small class="wear-summary-note">10% estimate bands · not remaining storage capacity or exact lifespan.</small></div></section>
     </div>
    </template>
    <section v-else-if="view==='System'" class="panel"><div class="panel-head"><h2>System inventory</h2></div><dl class="detail-list"><dt>Hostname</dt><dd>{{sample?.host||'—'}}</dd><dt>Architecture</dt><dd>{{sample?.arch||'—'}}</dd><dt>Kernel</dt><dd>{{sample?.kernel||'—'}}</dd><dt>CPU cores</dt><dd>{{sample?.cores||'—'}}</dd><dt>Installed memory</dt><dd>{{bytes(sample?.ram_total)}}</dd><dt>Swap used / total</dt><dd>{{bytes(sample?.swap_used)}} / {{bytes(sample?.swap_total)}}</dd><dt>Uptime</dt><dd>{{uptime(sample?.uptime)}}</dd><dt title="Average runnable or uninterruptible task queue over 1, 5 and 15 minutes; this is not a percentage.">Load average</dt><dd>{{num(sample?.load)}} / {{num(sample?.load5)}} / {{num(sample?.load15)}}</dd><dt title="Current CPU cpufreq policy frequency compared with the maximum reported by the kernel.">CPU frequency</dt><dd>{{freq(sample?.cpu_freq_hz)}} / {{freq(sample?.cpu_max_freq_hz)}}</dd><dt title="Linux CPU frequency policy; performance requests the highest available policy frequency.">Governor</dt><dd>{{sample?.cpu_governor||'—'}}</dd><dt title="Runnable tasks / total process count; the first number is not CPU utilization.">Runnable / total processes</dt><dd>{{sample?.processes_running??'—'}} / {{sample?.processes_total??'—'}}</dd><dt title="Short-window block-device throughput; zero can simply mean the device was idle during the sample interval.">Disk read / write</dt><dd>{{ioRate(sample?.disk_read_bps)}} / {{ioRate(sample?.disk_write_bps)}}</dd><dt title="Kernel cooling-device state counters, not a physical fan count or a direct thermal-throttling counter.">Cooling devices</dt><dd>{{coolingLabel(sample)}}</dd></dl></section>
    <template v-else-if="view==='Network'">
     <section class="panel"><div class="panel-head"><h2>Network throughput</h2><span class="quiet">Aggregate non-loopback interfaces</span></div><div class="resource-grid two"><div class="resource-item"><div class="resource-head"><Icon name="network"/><div><small>Receive</small><strong>{{num(sample?.rx==null?null:sample.rx/1e6,' Mb/s')}}</strong></div></div></div><div class="resource-item"><div class="resource-head"><Icon name="network"/><div><small>Transmit</small><strong>{{num(sample?.tx==null?null:sample.tx/1e6,' Mb/s')}}</strong></div></div></div></div></section>
     <section class="panel"><div class="panel-head"><div><h2>Network history</h2><small>{{node.address}}</small></div><div class="ranges" aria-label="History range"><button v-for="r in ranges" :key="r" @click="setRange(r)" :aria-pressed="range===r">{{r}}</button></div></div><HistoryChart :key="selected+'-'+range" network :points="history" :start="windowStart" :end="windowEnd" :step="bucketStep" :loading="historyLoading"/></section>
    </template>
    <div v-else-if="view==='Storage'" class="storage-layout">
     <section class="panel">
      <div class="panel-head"><div><h2>Root filesystem</h2><small>Capacity and space utilization</small></div></div>
      <div class="storage-usage"><div><strong>{{pct(sample?.disk_used,sample?.disk_total)}}</strong><span>{{bytes(sample?.disk_used)}} used / {{bytes(sample?.disk_total)}} total</span></div><div class="meter large" v-if="ratio(sample?.disk_used,sample?.disk_total)!=null"><i :class="{hot:(ratio(sample?.disk_used,sample?.disk_total)??0)>=95,warning:(ratio(sample?.disk_used,sample?.disk_total)??0)>=85}" :style="{width:pct(sample?.disk_used,sample?.disk_total)}"></i></div></div>
      <dl class="detail-list"><dt title="Filesystem capacity usage; this does not measure NAND flash wear.">Used / total</dt><dd>{{bytes(sample?.disk_used)}} / {{bytes(sample?.disk_total)}}</dd><dt>{{filesystemFree(sample).label}}</dt><dd>{{bytes(filesystemFree(sample).value)}}</dd><dt>Physical eMMC</dt><dd>{{bytes(sample?.emmc_bytes)}}</dd></dl>
     </section>
     <section class="panel">
      <div class="panel-head"><div><h2>eMMC health</h2><small>Device-reported EXT_CSD endurance indicators</small></div><span class="state" :class="'text-'+wear(sample).tone"><span class="dot" :class="wear(sample).tone"></span>{{wear(sample).text}}</span></div>
      <dl class="detail-list"><dt>eMMC model</dt><dd>{{sample?.emmc||'Unavailable'}}</dd></dl>
      <div class="emmc-health-grid">
       <div class="emmc-health-item"><small>Lifetime A</small><strong>{{wear(sample).aLabel}}</strong><code>{{wear(sample).aRaw}}</code></div>
       <div class="emmc-health-item"><small>Lifetime B</small><strong>{{wear(sample).bLabel}}</strong><code>{{wear(sample).bRaw}}</code></div>
       <div class="emmc-health-item"><small>Pre-EOL</small><strong>{{wear(sample).preLabel}}</strong><code>{{wear(sample).preRaw}}</code></div>
      </div>
      <div class="emmc-explanation">
       <p><strong>Lifetime A / B</strong> are two eMMC-reported endurance estimates for internal NAND categories, not partitions. Each code represents a 10% band of estimated life used: 0x01 = 0–10%, 0x02 = 10–20%, through 0x0A = 90–100%; 0x0B means the estimate has been exceeded.</p>
       <p><strong>Pre-EOL</strong> is a separate reserved-block indicator: 0x01 = normal, 0x02 = warning (about 80% consumed), 0x03 = urgent (about 90% consumed).</p>
       <p>These are estimates, not remaining storage capacity, an exact lifespan, or SMART/NVMe health data. Keep backups current, especially when wear is high.</p>
      </div>
     </section>
    </div>
    <section v-else-if="view==='Services'" class="panel"><div class="panel-head"><div><h2>Reported service state</h2><small>Read-only systemd snapshot · {{stamp(sample?.services_at)}}</small></div></div><p v-if="!sample?.services||!Object.keys(sample.services).length" class="empty-cell">Service data unavailable</p><div v-else class="tablewrap" tabindex="0" aria-label="Services table"><table><thead><tr><th>Unit</th><th>Last reported state</th></tr></thead><tbody><tr v-for="(status,name) in sample.services" :key="name"><td>{{name}}</td><td><span class="state"><span class="dot" :class="status==='active'?'good':status==='failed'?'bad':'muted'"></span>{{status}}</span></td></tr></tbody></table></div></section>
    <template v-else-if="view==='Agent'">
     <section  class="panel"><div class="panel-head"><h2>Telemetry agent</h2><span class="state"><span class="dot" :class="stateClass(node.state)"></span>{{prettyState(node.state)}}</span></div><dl class="detail-list"><dt>Latest sample</dt><dd>{{stamp(sample?.at)}}</dd><dt>Sequence</dt><dd>{{sample?.seq||'—'}}</dd><dt>Agent version</dt><dd>{{agentVersionLabel(node)}}</dd><dt>Transport</dt><dd>HTTPS push</dd><dt>Remote execution by telemetry agent</dt><dd>Disabled</dd><dt>Source commit</dt><dd><code>{{sample?.agent_commit||'Not reported'}}</code></dd><dt>Build SHA-256</dt><dd><code>{{sample?.agent_build||node?.agent_checked_hash||'Not reported'}}</code><small v-if="!sample?.agent_build&&node?.agent_checked_hash">Last root check</small></dd><dt>Latest release</dt><dd>{{node?.agent_release?.version||'Not staged'}}</dd></dl></section>
     <FleetManagement :mode="view" :nodes="nodes" :role="role" :selected="selected" :api="api" @refresh="refresh"/>
    </template>
    <FleetManagement v-else-if="['SSH Keys','Power Management','Tasks'].includes(view)" :mode="view" :nodes="nodes" :role="role" :selected="selected" :intent="fleetIntent" :api="api" @refresh="refresh"/>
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
