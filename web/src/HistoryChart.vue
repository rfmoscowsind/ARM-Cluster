<script setup lang="ts">
import {computed, ref, watch, onUnmounted} from 'vue'
type Point={at:number;count:number;cpu:number|null;ram:number|null;rx:number|null;tx:number|null}
const props=defineProps<{points:Point[];start:number;end:number;step:number;network?:boolean;loading:boolean}>()
const series=computed(()=>props.network?[{key:'rx' as const,label:'Receive',color:'#245fa2'},{key:'tx' as const,label:'Transmit',color:'#30836d'}]:[{key:'cpu' as const,label:'CPU',color:'var(--chart-cpu)'},{key:'ram' as const,label:'Memory',color:'var(--chart-ram)'}])
const hovered=ref<number|null>(null)
const active=computed(()=>hovered.value===null?props.points.at(-1):props.points[hovered.value])
const svgEl=ref<SVGSVGElement|null>(null),width=ref(780)
let observer:ResizeObserver|undefined
watch(svgEl,el=>{observer?.disconnect();if(el){observer=new ResizeObserver(entries=>{width.value=Math.max(280,Math.round(entries[0].contentRect.width))});observer.observe(el)}})
onUnmounted(()=>observer?.disconnect())
watch(()=>props.points.length,length=>{if(hovered.value!==null&&hovered.value>=length)hovered.value=length?length-1:null})
const left=40,right=computed(()=>width.value-12),plotWidth=computed(()=>right.value-left),ticks=computed(()=>width.value<480?3:5)
const value=(p:Point,key:'cpu'|'ram'|'rx'|'tx')=>p[key]==null?null:p[key]!/(props.network?1e6:1)
const ceiling=computed(()=>{
 if(!props.network)return 100
 let max=1
 for(const p of props.points)for(const s of series.value)max=Math.max(max,value(p,s.key)??0)
 const pow=10**Math.floor(Math.log10(max))
 return Math.ceil(max/pow)*pow
})
const x=(at:number)=>left+Math.max(0,Math.min(1,(at-props.start)/Math.max(1,props.end-props.start)))*plotWidth.value
const y=(v:number)=>208-Math.max(0,Math.min(1,v/ceiling.value))*180
function shape(key:'cpu'|'ram'|'rx'|'tx'){
 let path='',prev=0,pen=false
 const dots:{x:number;y:number;isolated:boolean}[]=[]
 for(const p of props.points){
  const v=value(p,key)
  if(v==null){pen=false;continue}
  const px=x(p.at),py=y(v)
  const connected=pen&&p.at-prev<=props.step*1.5
  path+=(connected?'L':'M')+px.toFixed(2)+' '+py.toFixed(2)+' '
  if(connected&&dots.length)dots[dots.length-1].isolated=false
  dots.push({x:px,y:py,isolated:!connected});pen=true;prev=p.at
 }
 return {path,dots}
}
const plots=computed(()=>series.value.map(s=>({...s,...shape(s.key)})))
const hasData=computed(()=>plots.value.some(p=>p.dots.length))
const timeLabel=(at:number)=>!at?'—':new Date(at).toLocaleString(undefined,props.end-props.start>2*86400000?{month:'short',day:'numeric'}:{hour:'2-digit',minute:'2-digit',hour12:false})
const format=(p:Point,key:'cpu'|'ram'|'rx'|'tx')=>value(p,key)==null?'—':value(p,key)!.toFixed(1)+(props.network?' Mb/s':'%')
function hover(e:PointerEvent){
 const svg=e.currentTarget as SVGSVGElement, rect=svg.getBoundingClientRect()
 const position=(e.clientX-rect.left)*width.value/rect.width
 const at=props.start+Math.max(0,Math.min(1,(position-left)/plotWidth.value))*(props.end-props.start)
 let nearest=-1,distance=Infinity
 props.points.forEach((p,i)=>{const diff=Math.abs(p.at-at);if(diff<distance){nearest=i;distance=diff}})
 hovered.value=nearest<0?null:nearest
}
function move(by:number){
 if(!props.points.length)return
 hovered.value=Math.max(0,Math.min(props.points.length-1,(hovered.value??props.points.length-1)+by))
}
</script>
<template>
<div class="history-chart">
 <div class="chart-legend"><span v-for="s in series" :key="s.key"><i :style="{background:s.color}"></i>{{s.label}}</span><span class="chart-unit">{{network?'Mb/s':'Utilization (%)'}}</span></div>
 <div v-if="!hasData" class="chart-empty" role="status">{{loading?'Loading history…':'No measurements in this time range'}}</div>
 <template v-else>
  <svg ref="svgEl" class="chart" :viewBox="'0 0 '+width+' 248'" role="img" :aria-label="network?'Network traffic history':'CPU and memory usage over selected time range'" @pointermove="hover" @pointerleave="hovered=null">
   <g v-for="i in 5" :key="i"><line :x1="left" :x2="right" :y1="28+(i-1)*45" :y2="28+(i-1)*45" class="chart-grid"/><text :x="left-8" :y="32+(i-1)*45" text-anchor="end">{{Number((ceiling*(5-i)/4).toPrecision(3))}}</text></g>
   <g v-for="i in ticks" :key="i"><line :x1="left+(i-1)*plotWidth/(ticks-1)" :x2="left+(i-1)*plotWidth/(ticks-1)" y1="28" y2="208" class="chart-grid vertical"/><text :x="left+(i-1)*plotWidth/(ticks-1)" y="232" :text-anchor="i===1?'start':i===ticks?'end':'middle'">{{timeLabel(start+(i-1)*(end-start)/(ticks-1))}}</text></g>
   <g v-for="s in plots" :key="s.key"><path :d="s.path" :stroke="s.color" fill="none" stroke-width="2" vector-effect="non-scaling-stroke" stroke-linecap="round"/><circle v-for="(dot,i) in s.dots.filter(d=>d.isolated)" :key="i" :cx="dot.x" :cy="dot.y" r="2.5" :fill="s.color"/></g>
   <g v-if="active"><line :x1="x(active.at)" :x2="x(active.at)" y1="28" y2="208" stroke="var(--chart-crosshair)" stroke-dasharray="3 4"/><template v-for="s in series" :key="s.key"><circle v-if="value(active,s.key)!=null" :cx="x(active.at)" :cy="y(value(active,s.key)!)" r="3" :fill="s.color" stroke="#fff" stroke-width="1.5"/></template></g>
  </svg>
  <div class="chart-readout">
   <div><small>{{hovered===null?'Latest bucket':'Selected bucket'}}</small><strong>{{active?new Date(active.at).toLocaleString():'—'}}</strong></div>
   <div v-for="s in series" :key="s.key"><small>{{s.label}}</small><strong>{{active?format(active,s.key):'—'}}</strong></div>
   <div><small>Samples</small><strong>{{active?.count??'—'}}</strong></div>
   <div class="chart-scrub"><label for="history-scrub" class="sr-only">Inspect history point</label><input id="history-scrub" type="range" :min="0" :max="Math.max(0,points.length-1)" :value="hovered??Math.max(0,points.length-1)" :disabled="points.length<2" @input="hovered=Number(($event.target as HTMLInputElement).value)" @keydown.left.prevent="move(-1)" @keydown.right.prevent="move(1)"></div>
  </div>
 </template>
 <p class="chart-caption">Missing samples are left as gaps. {{step>=60000?'Bucket averages':'5-second buckets'}}</p>
</div>
</template>
