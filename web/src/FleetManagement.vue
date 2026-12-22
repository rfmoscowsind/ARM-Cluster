<script setup lang="ts">
import {computed,onMounted,onUnmounted,ref,watch} from 'vue'
import {agentVersionLabel,agentUpdateState} from './telemetry'

const props=defineProps<{mode:string;nodes:any[];role:string;selected?:string;intent?:string;api:(path:string,body?:any)=>Promise<any>}>()
const emit=defineEmits<{refresh:[];navigate:[view:string]}>()
const data=ref<any>(null),error=ref(''),busy=ref(false),loading=ref(false)
const nodeID=ref(props.selected||''),operation=ref(props.intent||''),password=ref(''),otp=ref(''),confirmation=ref(''),hostPin=ref('')
const newID=ref(''),newName=ref(''),newAddress=ref(''),canary=ref(true),enrollment=ref<any>(null)
let timer:ReturnType<typeof setInterval>|undefined,disposed=false
const admin=computed(()=>props.role==='admin')
const keys=computed(()=>data.value?.keys||[])
const key=computed(()=>keys.value.find((k:any)=>k.node===nodeID.value))
const current=computed(()=>props.nodes.find(n=>n.id===nodeID.value))
const running=computed(()=>data.value?.tasks?.some((t:any)=>t.status==='running'))
const target=computed(()=>operation.value==='reserve'?newID.value:nodeID.value)
const isPower=computed(()=>['shutdown','reboot'].includes(operation.value))
const isEnrollment=computed(()=>['reserve','cancel'].includes(operation.value))
const actions:Record<string,string>={'add-key':'Add root key','prepare-key':'Prepare root key','verify-key':'Verify root connection','reboot':'Reboot node','shutdown':'Shutdown node','restart-agent':'Restart agent','agent-update':'Update agent','agent-rollback':'Rollback agent','reserve':'Reserve new unit','cancel':'Cancel enrollment'}
const time=(v:number)=>v?new Date(v).toLocaleString():'—'
const hash=(v:string)=>v?v.slice(0,12)+'…':'Not reported'
function keyFor(id:string){return keys.value.find((k:any)=>k.node===id)}
async function load(){
 if(loading.value||disposed)return
 loading.value=true
 try{const v=await props.api('fleet');if(!disposed)data.value=v}
 catch(e:any){if(!disposed)error.value=e.message||'Fleet status unavailable'}
 finally{loading.value=false}
}
function clearForm(){password.value='';otp.value='';confirmation.value='';hostPin.value='';operation.value=''}
function begin(id:string,op:string){
 clearForm();nodeID.value=id;operation.value=op;canary.value=!data.value?.canary_passed;hostPin.value=keyFor(id)?.host_pin||'';if(op==='add-key')confirmation.value=id;error.value=''
}
function ready(id:string){return admin.value&&data.value?.enabled&&keyFor(id)?.status==='verified'&&!running.value}
function requestID(){return Array.from(crypto.getRandomValues(new Uint8Array(32)),v=>v.toString(16).padStart(2,'0')).join('')}
const formReady=computed(()=>Boolean(admin.value&&data.value?.enabled&&!busy.value&&password.value&&target.value&&confirmation.value===target.value&&(!data.value?.mfa_required||otp.value.length===6)))
async function submit(){
 if(!formReady.value)return
 busy.value=true;error.value='';enrollment.value=null
 const op=operation.value,id=target.value
 const auth={password:password.value,otp:otp.value,confirm:confirmation.value}
 try{
  if(op==='reserve'){
   enrollment.value=await props.api('fleet/enrollment',{...auth,op,id,name:newName.value,address:newAddress.value})
  }else if(op==='cancel'){
   await props.api('fleet/enrollment',{...auth,op,id})
  }else if(op==='prepare-key'||op==='add-key'){
   await props.api('fleet/key',{...auth,id,host_pin:hostPin.value,add:op==='add-key'})
  }else{
   const body:any={...auth,id,action:op,request_id:requestID()}
   if(op==='agent-update'){body.release_hash=data.value?.release?.hash;body.canary=canary.value}
   await props.api('fleet/action',body)
  }
  clearForm();await load();emit('refresh')
 }catch(e:any){error.value=e.message||'Operation failed'}
 finally{password.value='';otp.value='';busy.value=false}
}
function downloadEnrollment(){
 if(!enrollment.value)return
 const url=URL.createObjectURL(new Blob([JSON.stringify(enrollment.value,null,2)+'\n'],{type:'application/json'}))
 const link=document.createElement('a');link.href=url;link.download='enrollment-'+enrollment.value.id+'.json';link.click();setTimeout(()=>URL.revokeObjectURL(url),1000)
}
watch(()=>[props.selected,props.intent,props.mode],()=>{
 clearForm();enrollment.value=null
 nodeID.value=props.selected||''
 if(props.intent&&props.selected)begin(props.selected,props.intent)
})
onMounted(()=>{if(props.intent&&props.selected)begin(props.selected,props.intent);load();timer=setInterval(load,5000)})
onUnmounted(()=>{disposed=true;if(timer)clearInterval(timer);clearForm();enrollment.value=null})
const visibleNodes=computed(()=>props.selected?props.nodes.filter(n=>n.id===props.selected):props.nodes)
const tasks=computed(()=>props.selected?(data.value?.tasks||[]).filter((t:any)=>t.node===props.selected):data.value?.tasks||[])
const updateReady=(n:any)=>ready(n.id)&&agentUpdateState(n).eligible&&data.value?.release?.ready
</script>

<template>
<div class="fleet-management">
 <p v-if="error" class="notice danger" role="alert">{{error}}</p>
 <section v-if="!data" class="panel"><div class="panel-head"><h2>Fleet management</h2><button :disabled="loading" @click="load">Refresh</button></div><p class="empty-cell">{{loading?'Loading…':'Status unavailable'}}</p></section>
 <template v-else>
  <div v-if="!data.enabled" class="notice">Fleet operations are disabled by the hub operator.</div>
  <section v-if="mode==='Agent Management'||mode==='Agent'" class="panel">
   <div class="panel-head"><h2>Agent management</h2><span class="quiet">{{data.release?.ready?'Signed release staged':'No signed release'}}</span></div>
   <div class="fleet-release-strip"><span>Latest release <strong>{{data.release?.version||(data.release?.ready?'Unversioned':'—')}}</strong> · <code :title="data.release?.hash">{{hash(data.release?.hash)}}</code></span><span>Canary: {{data.canary_passed?'Verified':'Required'}}</span><span>Rollout: one node at a time</span></div>
   <div class="tablewrap"><table><thead><tr><th>Node</th><th>Telemetry</th><th>Installed version</th><th>Build SHA</th><th>Update status</th><th>Root access</th><th>Actions</th></tr></thead><tbody>
    <tr v-for="n in visibleNodes" :key="n.id"><td>{{n.name}}</td><td>{{n.state}}</td><td>{{agentVersionLabel(n)}}<small v-if="n.sample?.agent_commit">{{n.sample.agent_commit.slice(0,7)}}</small></td><td><code :title="n.sample?.agent_build||n.agent_checked_hash">{{hash(n.sample?.agent_build||n.agent_checked_hash)}}</code><small v-if="!n.sample?.agent_build&&n.agent_checked_hash">Last root check</small></td><td :class="'text-'+agentUpdateState(n).tone">{{agentUpdateState(n).text}}</td><td>{{keyFor(n.id)?.status||'Not configured'}}</td><td class="fleet-action-cell"><button :disabled="!updateReady(n)" @click="begin(n.id,'agent-update')">Update</button><button :disabled="!ready(n.id)||n.state!=='fresh'" @click="begin(n.id,'restart-agent')">Restart</button><button :disabled="!ready(n.id)||n.state!=='fresh'" @click="begin(n.id,'agent-rollback')">Rollback</button></td></tr>
   </tbody></table></div>
   <p class="compact-history-note">Update requires a verified root key, healthy reported eMMC and a signed ARM64 release. No simultaneous fleet-wide restarts. First update must be a canary.</p>
  </section>
  <section v-if="mode==='Provisioning'" class="panel">
   <div class="panel-head"><h2>Provision new STB</h2><a v-if="admin&&data.release?.ready" class="link" href="/api/v1/fleet/bundle">Download signed agent bundle</a></div>
   <div class="fleet-form-fields">
    <label>Node ID<input v-model="newID" placeholder="stb30" maxlength="64" :disabled="!admin||busy"/></label>
    <label>Display name<input v-model="newName" placeholder="STB30" maxlength="128" :disabled="!admin||busy"/></label>
    <label>Management IPv4<input v-model="newAddress" placeholder="192.168.x.x" :disabled="!admin||busy"/></label>
    <button :disabled="!admin||!data.enabled||!newID||!newName||!newAddress||busy" @click="begin('','reserve')">Reserve unit</button>
   </div>
   <p class="compact-history-note">Approved LAN: {{data.subnet||'Not configured'}} · one-time code expires after 15 minutes. Install from the physical unit's authorized root session; first valid telemetry adds it to the tree.</p>
   <div v-if="enrollment" class="fleet-enrollment-result">
    <strong>Enrollment created for {{enrollment.id}}</strong><p>Save the one-time file now, transfer it securely to the intended unit and set mode 0600. The code is not shown again after leaving this view.</p>
    <button @click="downloadEnrollment">Save enrollment JSON</button>
    <p class="quiet">Expires {{time(enrollment.expires)}}</p>
   </div>
   <div v-if="data.release?.ready" class="fleet-bootstrap">
    <strong>Local bootstrap</strong>
    <p>Extract the bundle on the new STB. Verify the release key and CA fingerprints against the trusted hub. Run as authorized local root, after setting the enrollment file permissions to 0600.</p>
    <pre>python3 provision-arm-node.py --bundle . --enrollment enrollment.json --release-key-sha256 {{data.fingerprints?.['release.pub']}} --ca-sha256 {{data.fingerprints?.['ca.crt']}}</pre>
   </div>
   <div class="tablewrap"><table><thead><tr><th>Node</th><th>Address</th><th>Enrollment</th><th>Expires</th><th>Action</th></tr></thead><tbody>
    <tr v-for="e in data.reservations" :key="e.id"><td>{{e.name}} ({{e.id}})</td><td>{{e.address}}</td><td>{{e.state}}</td><td>{{e.state==='active'?'—':time(e.expires)}}</td><td><button v-if="e.state!=='active'" :disabled="!admin||!data.enabled" @click="begin(e.id,'cancel')">Cancel</button></td></tr>
    <tr v-if="!data.reservations.length"><td colspan="5" class="empty-cell">No enrollment requests</td></tr>
   </tbody></table></div>
  </section>
  <section v-if="mode==='SSH Keys'" class="panel">
   <div class="panel-head"><h2>Root SSH keys</h2><span class="quiet">{{keys.filter((k:any)=>k.status==='verified').length}} / {{nodes.length}} verified</span></div>
   <div class="tablewrap"><table><thead><tr><th>Node</th><th>Root access</th><th>Fingerprint</th><th>Last check</th><th>Action</th></tr></thead><tbody>
    <tr v-for="n in visibleNodes" :key="n.id"><td>{{n.name}}</td><td><span class="state" :class="keyFor(n.id)?.status==='verified'?'text-good':keyFor(n.id)?.status==='verification failed'?'text-warn':''"><span class="dot" :class="keyFor(n.id)?.status==='verified'?'good':keyFor(n.id)?.status==='verification failed'?'warn':'muted'"></span>{{keyFor(n.id)?.status==='verified'?'Ready':keyFor(n.id)?.status||'Not configured'}}</span></td><td><code>{{keyFor(n.id)?.fingerprint||'—'}}</code></td><td>{{time(keyFor(n.id)?.checked)}}</td><td class="fleet-action-cell"><button :disabled="!admin||!data.enabled||!!running||busy" @click="begin(n.id,'add-key')">{{keyFor(n.id)?.status==='verified'?'Verify key':'Add key'}}</button></td></tr>
   </tbody></table></div>
   <p class="compact-history-note">Add key prepares and verifies a dedicated management identity. An operator-approved root bootstrap identity is required for first installation; existing recovery keys remain untouched.</p>
   <details v-if="admin&&visibleNodes.some(n=>keyFor(n.id)?.status!=='verified'&&keyFor(n.id)?.public_key)" class="fleet-bootstrap"><summary>Advanced · manual enrollment fallback</summary><div v-for="n in visibleNodes.filter(n=>keyFor(n.id)?.status!=='verified'&&keyFor(n.id)?.public_key)" :key="n.id"><strong>{{n.name}}</strong><pre>{{keyFor(n.id).public_key}}</pre><small>Host pin: {{keyFor(n.id).host_pin}}</small><p>Use only an authorized root session and the reviewed helper and release public key from the provisioning bundle.</p></div></details>
  </section>
  <section v-if="mode==='Power Management'" class="panel">
   <div class="panel-head"><h2>Power management</h2><span class="quiet">Physical node</span></div>
   <div v-for="n in visibleNodes" :key="n.id" class="fleet-power-row"><div><strong>{{n.name}}</strong><small>{{n.state}} · root {{keyFor(n.id)?.status||'not configured'}}</small></div><button :disabled="!ready(n.id)||n.state!=='fresh'" @click="begin(n.id,'reboot')">Reboot</button><button :disabled="!ready(n.id)||n.state!=='fresh'" @click="begin(n.id,'shutdown')">Shutdown</button></div>
   <p class="compact-history-note">Reboot is verified using boot identity and fresh telemetry. Shutdown can only confirm observed loss of telemetry, not physical power. Remote power-on is unavailable.</p>
  </section>
  <section v-if="operation&&admin" class="panel fleet-confirm" aria-label="Confirm fleet action">
   <div class="panel-head"><h2>{{actions[operation]||operation}}</h2><button :disabled="busy" @click="clearForm">Cancel</button></div>
   <form class="fleet-confirm-form" @submit.prevent="submit">
    <p v-if="isPower" class="notice">This interrupts services on the selected physical node. Verify dependencies, backup and a recovery path before confirming. Shutdown may require manual power-on.</p>
    <p v-if="operation==='add-key'" class="quiet">Add or verify the restricted management key on {{target}}. Existing recovery keys are preserved. No reboot or agent restart.</p>
    <label v-if="operation==='add-key'&&!keyFor(target)?.host_pin">Verified SSH host fingerprint<input v-model="hostPin" placeholder="SHA256:…" required/></label>
    <label v-if="operation==='agent-update'" class="fleet-inline-check"><input v-model="canary" type="checkbox" :disabled="!data.canary_passed"/> Canary update (one node)</label>
    <label v-if="operation!=='add-key'">Type node ID to confirm: <strong>{{target}}</strong><input v-model="confirmation" autocomplete="off" required/></label>
    <label>Admin password<input v-model="password" type="password" autocomplete="current-password" required/></label>
    <label v-if="data.mfa_required">Authenticator code<input v-model="otp" inputmode="numeric" maxlength="6" autocomplete="one-time-code" required/></label>
    <button class="primary" type="submit" :disabled="!formReady||(!isEnrollment&&operation!=='prepare-key'&&running)">{{busy?'Submitting…':'Confirm '+(actions[operation]||operation)}}</button>
   </form>
  </section>
  <section class="panel">
   <div class="panel-head"><h2>Fleet tasks</h2><span class="quiet">Persistent audit · newest first</span></div>
   <div class="tablewrap"><table><thead><tr><th>Started</th><th>Node</th><th>Action</th><th>Status</th><th>Result</th></tr></thead><tbody>
    <tr v-for="t in tasks" :key="t.id"><td>{{time(t.started)}}</td><td>{{t.node}}</td><td>{{t.action}}{{t.canary?' (canary)':''}}</td><td><span class="state" :class="t.status==='succeeded'?'text-good':t.status==='failed'?'text-bad':t.status==='uncertain'?'text-warn':''">{{t.status}}</span></td><td>{{t.detail}}</td></tr>
    <tr v-if="!tasks.length"><td colspan="5" class="empty-cell">No fleet tasks yet</td></tr>
   </tbody></table></div>
  </section>
 </template>
</div>
</template>
