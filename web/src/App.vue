<script setup lang="ts">
import {ref,computed,onMounted,onUnmounted,nextTick} from 'vue'
import {Terminal} from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
const role=ref(''),token=ref(''),otp=ref(''),error=ref(''),nodes=ref<any[]>([]),selected=ref(''),view=ref('Summary'),events=ref<any[]>([]),alertRows=ref<any[]>([]),history=ref<any[]>([]),terminalEl=ref<HTMLElement|null>(null),consoleToken=ref(''),consoleState=ref('Disconnected'),busy=ref(false)
const range=ref('1h'),windowStart=ref(0),windowEnd=ref(0),bucketStep=ref(5000),search=ref('')
const filteredNodes=computed(()=>nodes.value.filter(n=>(n.name+' '+n.address).toLowerCase().includes(search.value.toLowerCase())))
const node=computed(()=>nodes.value.find(n=>n.id===selected.value)),sample=computed(()=>node.value?.sample)
let timer:any,ws:WebSocket|undefined,term:Terminal|undefined,epoch=0,consoleEpoch=0,refreshEpoch=-1
const mib=(n:any)=>n==null?'—':(n/1048576).toFixed(0)+' MiB'
const pct=(a:any,b:any)=>b>0&&a!=null?(100*a/b).toFixed(1)+'%':'—'
const num=(n:any,unit='')=>n==null?'—':Number(n).toFixed(1)+unit
const stamp=(n:any)=>n?new Date(n).toLocaleString():'Never'
async function api(path:string,body?:any){let r=await fetch('/api/v1/'+path,body===undefined?{}:{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});let d=await r.json();if(!r.ok)throw Error(d.error||r.status);return d}
async function refresh(){if(!role.value||refreshEpoch===epoch)return;let e=epoch;refreshEpoch=e;try{const [n,a,alerts]=await Promise.all([api('nodes'),api('events'),api('alerts')]);if(e!==epoch)return;nodes.value=n;events.value=a;alertRows.value=alerts;if(selected.value&&view.value==='Summary'){const id=selected.value;const h=await api('nodes/'+id+'/history?range='+range.value);if(e===epoch&&id===selected.value){history.value=h.points;windowStart.value=h.start;windowEnd.value=h.end;bucketStep.value=h.step}}error.value=''}catch(err:any){if(e===epoch)error.value=err.message}finally{if(refreshEpoch===e)refreshEpoch=-1}}
async function login(){busy.value=true;try{role.value=(await api('login',{token:token.value,otp:otp.value})).role;token.value='';otp.value='';await refresh()}catch(e:any){error.value=e.message}finally{busy.value=false}}
function closeConsole(){consoleEpoch++;const old=ws;ws=undefined;old?.close();term?.dispose();term=undefined;consoleState.value='Disconnected';consoleToken.value=''}
async function logout(){try{await api('logout',{});epoch++;closeConsole();role.value='';nodes.value=[];history.value=[];selected.value='';error.value=''}catch(e:any){error.value=e.message}}
async function ackAlert(id:number){try{await api('alerts/'+id+'/ack',{});await refresh()}catch(e:any){error.value=e.message}}
function setRange(r:string){epoch++;range.value=r;history.value=[];refresh()}
function choose(id:string,v='Summary'){epoch++;closeConsole();selected.value=id;view.value=v;history.value=[];refresh()}
function pathFor(field:string){const data=history.value;const min=windowStart.value,max=windowEnd.value;let d='',start=true,prev=0;for(const s of data){const v=s[field];if(v==null){start=true;continue}if(prev&&s.at-prev>bucketStep.value*2)start=true;prev=s.at;const x=36+Math.max(0,Math.min(1,max===min?0:(s.at-min)/(max-min)))*704;const y=190-Math.max(0,Math.min(100,v))*1.6;d+=(start?'M':'L')+x.toFixed(1)+' '+y.toFixed(1)+' ';start=false}return d}
async function connect(){
 if(!node.value?.console||busy.value||ws)return
 const n=node.value.id,attempt=++consoleEpoch
 busy.value=true;consoleState.value='Requesting session'
 try{
 const result=await api('nodes/'+n+'/console',{token:consoleToken.value});consoleToken.value=''
 await nextTick()
 if(attempt!==consoleEpoch||!terminalEl.value||selected.value!==n||view.value!=='Console')return
 term?.dispose();const terminal=new Terminal({fontSize:13,rows:24,cols:80,theme:{background:'#14191e',foreground:'#d7e1e8'}})
 term=terminal;terminal.open(terminalEl.value)
 const socket=new WebSocket('wss://'+location.host+'/api/v1/console')
 ws=socket;socket.binaryType='arraybuffer';consoleState.value='Connecting'
 socket.onopen=()=>{if(ws===socket)socket.send(JSON.stringify({ticket:result.ticket}))}
 socket.onmessage=e=>{if(ws===socket){consoleState.value='Connected';terminal.write(new Uint8Array(e.data))}}
 socket.onclose=()=>{if(ws===socket){ws=undefined;consoleState.value='Disconnected'}}
 socket.onerror=()=>{if(ws===socket)consoleState.value='Connection error'}
 terminal.onData(data=>{if(ws===socket&&socket.readyState===WebSocket.OPEN&&socket.bufferedAmount<65536)socket.send(new TextEncoder().encode(data))})
 terminal.onResize(({rows,cols})=>{if(ws===socket&&socket.readyState===WebSocket.OPEN)socket.send(JSON.stringify({type:'resize',rows,cols}))})
 }catch(e:any){if(attempt===consoleEpoch){consoleState.value='Connection error';error.value=e.message}}finally{busy.value=false}
}

onMounted(async()=>{try{role.value=(await api('me')).role;await refresh()}catch{}timer=setInterval(refresh,5000)})
onUnmounted(()=>{clearInterval(timer);closeConsole()})
</script>
<template>
<div v-if="!role" class="login"><form @submit.prevent="login"><div class="brand"><i></i>MADN ARM Manager</div><h1>Sign in</h1><p>Local infrastructure access</p><label for="token">Access token</label><input id="token" v-model="token" type="password" autocomplete="current-password" required><label for="otp">Authenticator code (if enabled)</label><input id="otp" v-model="otp" inputmode="numeric" autocomplete="one-time-code" maxlength="6"><button :disabled="busy" class="primary">Sign in</button><p v-if="error" role="alert" class="bad">{{error}}</p><small>Lab build · private network only</small></form></div>
<div v-else class="app">
<header><div class="brand"><i></i>MADN ARM Manager <small>Lab</small></div><div class="head-actions"><span>{{role}}</span><button @click="logout">Sign out</button></div></header>
<div class="work">
<aside><div class="label">Server view</div><input class="node-search" aria-label="Search nodes" placeholder="Search nodes" v-model="search"><button :class="{active:!selected}" @click="choose('')">Datacenter</button><button v-for="n in filteredNodes" :key="n.id" :class="{active:selected===n.id}" @click="choose(n.id)"><span class="dot" :class="n.state==='fresh'?'good':'muted'"></span>{{n.name}}<small>{{n.state}}</small></button><footer>{{nodes.length}} registered nodes</footer></aside>
<nav v-if="selected" aria-label="Node views"><div class="label">Node</div><button v-for="v in ['Summary','Console','System','Network','Storage','Services','Agent','Alerts']" :key="v" :class="{active:view===v}" @click="choose(selected,v)">{{v}}</button></nav>
<main><div class="pagehead"><div><div class="crumb">Datacenter<span v-if="node"> / {{node.name}}</span></div><h1>{{node?node.name+' · '+view:'Datacenter overview'}}</h1></div><button v-if="node" @click="choose(selected,'Console')">SSH Console</button></div>
<div v-if="error" class="notice" role="alert">{{error}}. Displayed data may be stale.</div>
<template v-if="!selected">
<div class="stats"><div><small>Registered</small><strong>{{nodes.length}}</strong></div><div><small>Fresh telemetry</small><strong>{{nodes.filter(n=>n.state==='fresh').length}}</strong></div><div><small>Reported CPU cores</small><strong>{{nodes.reduce((s,n)=>s+(n.sample?.cores||0),0)}}</strong></div></div>
<section><h2>Physical nodes</h2><div class="tablewrap"><table><thead><tr><th>Node</th><th>Telemetry</th><th>CPU</th><th>Memory</th><th>Temperature</th><th>eMMC lifetime</th></tr></thead><tbody><tr v-for="n in nodes" :key="n.id"><td><button class="link" @click="choose(n.id)">{{n.name}}</button><small>{{n.address}}</small></td><td>{{n.state}}</td><td>{{num(n.sample?.cpu,'%')}}</td><td>{{pct(n.sample?.ram_used,n.sample?.ram_total)}}</td><td>{{num(n.sample?.temp,' °C')}}</td><td>{{n.sample?.lifetime||'—'}}</td></tr></tbody></table></div></section>
</template>
<template v-else-if="node">
<div class="statusline"><span class="dot" :class="node.state==='fresh'?'good':'muted'"></span>{{node.state}} <span>Last received {{stamp(node.received)}}</span></div>
<div v-if="!sample&&view!=='Console'" class="notice">No telemetry has been received for this node</div>
<template v-if="view==='Summary'"><div v-for="(condition,i) in node.alerts" :key="i" class="notice">{{condition.severity}} · {{condition.message}}</div>
<div class="stats"><div><small>CPU</small><strong>{{num(sample?.cpu,'%')}}</strong></div><div><small>Memory</small><strong>{{pct(sample?.ram_used,sample?.ram_total)}}</strong><small>{{mib(sample?.ram_used)}} / {{mib(sample?.ram_total)}}</small></div><div><small>Temperature</small><strong>{{num(sample?.temp,' °C')}}</strong></div></div>
<section><div class="sectionhead"><h2>Resource history</h2><div class="ranges" aria-label="History range"><button v-for="r in ['1h','24h','7d','30d','90d','1y']" :key="r" @click="setRange(r)" :aria-pressed="range===r">{{r}}</button></div></div><svg class="chart" viewBox="0 0 760 220" role="img" aria-label="CPU and memory usage over selected time range"><g v-for="i in 5" :key="i"><line x1="36" x2="740" :y1="30+(i-1)*40" :y2="30+(i-1)*40" stroke="#e2e5e9"/><text x="2" :y="34+(i-1)*40">{{100-(i-1)*25}}</text></g><path :d="pathFor('cpu')" stroke="#2166a4" fill="none" stroke-width="2"/><path :d="pathFor('ram')" stroke="#328063" fill="none" stroke-width="2"/></svg><div class="legend">CPU · blue &nbsp; Memory · green · {{windowStart?stamp(windowStart):'—'}} – {{windowEnd?stamp(windowEnd):'—'}} <span v-if="history.length<2"> / Waiting for additional samples</span></div></section>
<section><h2>System details</h2><dl><dt>Host</dt><dd>{{sample?.host||'—'}}</dd><dt>Architecture</dt><dd>{{sample?.arch||'—'}}</dd><dt>Kernel</dt><dd>{{sample?.kernel||'—'}}</dd><dt>Load average</dt><dd>{{num(sample?.load)}}</dd><dt>Uptime (seconds)</dt><dd>{{num(sample?.uptime)}}</dd></dl></section>
</template>
<section v-else-if="view==='System'"><h2>System inventory</h2><dl><dt>Hostname</dt><dd>{{sample?.host||'—'}}</dd><dt>Architecture</dt><dd>{{sample?.arch||'—'}}</dd><dt>Kernel</dt><dd>{{sample?.kernel||'—'}}</dd><dt>Cores</dt><dd>{{sample?.cores||'—'}}</dd><dt>RAM</dt><dd>{{mib(sample?.ram_total)}}</dd><dt>Swap used</dt><dd>{{mib(sample?.swap_used)}}</dd></dl></section>
<section v-else-if="view==='Storage'"><h2>Root filesystem &amp; eMMC</h2><dl><dt>Capacity</dt><dd>{{mib(sample?.disk_total)}}</dd><dt>Used</dt><dd>{{pct(sample?.disk_used,sample?.disk_total)}}</dd><dt>eMMC</dt><dd>{{sample?.emmc||'Unavailable'}}</dd><dt>Lifetime A / B</dt><dd>{{sample?.lifetime||'Unavailable'}}</dd><dt>Pre-EOL</dt><dd>{{sample?.pre_eol||'Unavailable'}}</dd></dl><p class="note">Raw endurance indicators, not a remaining-life percentage</p></section>
<section v-else-if="view==='Network'"><h2>Non-loopback aggregate traffic</h2><dl><dt>Management IP</dt><dd>{{node.address}}</dd><dt>Receive</dt><dd>{{num(sample?.rx==null?null:sample.rx/1000000,' Mbit/s')}}</dd><dt>Transmit</dt><dd>{{num(sample?.tx==null?null:sample.tx/1000000,' Mbit/s')}}</dd></dl></section>
<section v-else-if="view==='Services'"><h2>Reported service state</h2><p class="note">Read-only systemd snapshot · {{stamp(sample?.services_at)}}</p><p v-if="!sample?.services||!Object.keys(sample.services).length">Service data unavailable</p><div class="tablewrap" v-else><table><thead><tr><th>Unit</th><th>Last reported state</th></tr></thead><tbody><tr v-for="(status,name) in sample.services" :key="name"><td>{{name}}</td><td>{{status}}</td></tr></tbody></table></div></section>
<section v-else-if="view==='Alerts'"><h2>Alert history</h2><p class="note">Active and resolved conditions. Acknowledgment does not resolve an alert.</p><p v-if="!alertRows.some(a=>a.node===selected)">No recorded alerts</p><div v-else class="tablewrap"><table><thead><tr><th>Severity</th><th>Condition</th><th>State</th><th>Opened</th><th>Action</th></tr></thead><tbody><tr v-for="a in alertRows.filter(a=>a.node===selected)" :key="a.id"><td>{{a.severity}}</td><td>{{a.message}}</td><td>{{a.resolved?'Resolved':a.ack_at?'Acknowledged':'Active'}}</td><td>{{stamp(a.opened)}}</td><td><button v-if="role==='admin'&&!a.resolved&&!a.ack_at" @click="ackAlert(a.id)">Acknowledge</button><span v-else>—</span></td></tr></tbody></table></div></section>
<section v-else-if="view==='Agent'"><h2>Telemetry agent</h2><dl><dt>State</dt><dd>{{node.state}}</dd><dt>Latest sample</dt><dd>{{stamp(sample?.at)}}</dd><dt>Sequence</dt><dd>{{sample?.seq||'—'}}</dd><dt>Transport</dt><dd>HTTPS push</dd><dt>Remote execution</dt><dd>Disabled</dd></dl></section>
<section v-else-if="view==='Console'"><h2>SSH console</h2><p>{{consoleState}}</p><p v-if="!node.console||role!=='admin'">Console unavailable for this node or role</p><form v-else @submit.prevent="connect" class="consoleform"><label for="reauth">Confirm admin token</label><input id="reauth" type="password" v-model="consoleToken" required><button class="primary" :disabled="busy||consoleState==='Connecting'||consoleState==='Connected'">Connect</button><button type="button" @click="closeConsole">Disconnect</button></form><div ref="terminalEl" class="terminal"></div></section>
</template>
</main></div>
<section class="tasks"><h2>Task history</h2><div class="tablewrap"><table><thead><tr><th>Time</th><th>Actor</th><th>Event</th><th>Node</th></tr></thead><tbody><tr v-for="(e,i) in events.slice(0,8)" :key="i"><td>{{stamp(e.at)}}</td><td>{{e.actor}}</td><td>{{e.kind}}</td><td>{{e.node||'—'}}</td></tr><tr v-if="!events.length"><td colspan="4">No events</td></tr></tbody></table></div></section>
</div></template>
