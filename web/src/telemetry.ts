export type HealthTone = 'good' | 'warn' | 'bad' | 'muted'

export type StorageHealth = {
  text: string
  tone: HealthTone
  aRaw: string
  bRaw: string
  aLabel: string
  bLabel: string
  preRaw: string
  preLabel: string
  details: string
}

function extCsdCode(raw: unknown): number | null {
  if (typeof raw !== 'string' || !/^0x[0-9a-f]{1,2}$/i.test(raw.trim())) return null
  return Number.parseInt(raw.trim().slice(2), 16)
}

function lifetimeLabel(code: number | null): string {
  if (code === null) return 'Not reported'
  if (code === 0) return 'Not defined'
  if (code === 11) return 'Estimated life exceeded'
  if (code >= 1 && code <= 10) {
    const low = (code - 1) * 10
    return `${low}–${code * 10}% estimated life used`
  }
  return 'Unknown code'
}

function preEolLabel(code: number | null): string {
  if (code === null) return 'Not reported'
  if (code === 0) return 'Not defined'
  if (code === 1) return 'Normal'
  if (code === 2) return 'Warning · approximately 80% of reserved blocks consumed'
  if (code === 3) return 'Urgent · approximately 90% of reserved blocks consumed'
  return 'Unknown code'
}

export function storageHealth(sample: any): StorageHealth {
  const parts = typeof sample?.lifetime === 'string' ? sample.lifetime.trim().split(/\s+/).filter(Boolean) : []
  const aRaw = parts[0] || '—'
  const bRaw = parts[1] || '—'
  const a = extCsdCode(parts[0])
  const b = extCsdCode(parts[1])
  const preRaw = typeof sample?.pre_eol === 'string' && sample.pre_eol.trim() ? sample.pre_eol.trim() : '—'
  const pre = extCsdCode(sample?.pre_eol)

  let text = 'Unavailable'
  let tone: HealthTone = 'muted'

  // Lifetime estimates and Pre-EOL are independent signals. Never let a
  // normal Pre-EOL code hide a device-reported endurance-exceeded estimate.
  if (a === 11 || b === 11) {
    text = 'Endurance exceeded'
    tone = 'bad'
  } else if (pre === 3) {
    text = 'Pre-EOL urgent'
    tone = 'bad'
  } else if (pre === 2) {
    text = 'Pre-EOL warning'
    tone = 'warn'
  } else if (a === 9 || a === 10 || b === 9 || b === 10) {
    text = 'High wear'
    tone = 'warn'
  } else if (a !== null && b !== null && a >= 1 && a <= 8 && b >= 1 && b <= 8 && pre === 1) {
    text = 'Normal'
    tone = 'good'
  } else if (a !== null || b !== null || pre !== null) {
    text = 'Partial data'
    tone = 'muted'
  }

  const aLabel = lifetimeLabel(a)
  const bLabel = lifetimeLabel(b)
  const preLabel = preEolLabel(pre)
  const details = `Lifetime A: ${aRaw} — ${aLabel}; Lifetime B: ${bRaw} — ${bLabel}; Pre-EOL: ${preRaw} — ${preLabel}. These are device-reported EXT_CSD estimates, not remaining capacity or an exact lifespan.`

  return { text, tone, aRaw, bRaw, aLabel, bLabel, preRaw, preLabel, details }
}

export function agentVersionLabel(node: any): string {
  return node?.sample?.agent_version || (node?.sample ? 'Unversioned' : 'Not reported')
}
export function agentUpdateState(node: any): {text:string; tone:HealthTone; eligible:boolean} {
  const release=node?.agent_release
  const sample=node?.sample
  const actual=sample?.agent_build
  if(node?.state!=='fresh') return {text:'Offline / stale',tone:'muted',eligible:false}
  if(!release?.ready) return {text:'No release',tone:'muted',eligible:false}
  if(actual===release.hash && (!release.version || sample.agent_version===release.version))return {text:'Up to date',tone:'good',eligible:false}
  if(actual===release.hash)return {text:'Version mismatch',tone:'warn',eligible:false}
  if(!node.root_management_ready)return {text:'Root key required',tone:'warn',eligible:false}
  const life=typeof sample?.lifetime==='string'?sample.lifetime.trim().split(/\s+/).map(extCsdCode):[]
  if(sample?.arch!=='arm64'||sample?.pre_eol!=='0x01'||life.length!==2||life.some((v:any)=>v===null||v<1||v>9))return {text:'Blocked · eMMC / architecture',tone:'warn',eligible:false}
  return {text:actual||node.agent_checked_hash?'Update available':'Version unknown · update available',tone:'warn',eligible:true}
}
export function filesystemFree(sample:any):{value:number|null; label:string}{
  if(typeof sample?.disk_available==='number')return {value:sample.disk_available,label:'Available'}
  if(typeof sample?.disk_total==='number'&&sample.disk_total>0&&typeof sample?.disk_used==='number')return {value:Math.max(0,sample.disk_total-sample.disk_used),label:'Free incl. reserved'}
  return {value:null,label:'Free'}
}
