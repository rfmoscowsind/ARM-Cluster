<script setup lang="ts">
import {computed, ref, watch, onUnmounted, useId} from 'vue'

type Point = {
  at: number
  count: number
  cpu: number | null
  ram: number | null
  rx: number | null
  tx: number | null
  temp?: number | null
  tempByNode?: Record<string, number | null>
  cpu_freq_hz?: number | null
  disk_read_bps?: number | null
  disk_write_bps?: number | null
}
type NodeRef = { id: string; name: string }
type Series = { key: string; label: string; color: string; axis: 'left' | 'right' }

const props = defineProps<{
  points: Point[]
  start: number
  end: number
  step: number
  compact?: boolean
  network?: boolean
  mode?: 'resource' | 'network' | 'temperature' | 'hardware'
  nodes?: NodeRef[]
  loading: boolean
}>()
const mode = computed(() => props.mode || (props.network ? 'network' : 'resource'))
const palette = ['#398bd0', '#35a77d', '#e0a342', '#9a7bd1', '#d87979', '#55aeb5']
const series = computed<Series[]>(() => {
  if (mode.value === 'network') return [
    { key: 'rx', label: 'RX · download', color: '#398bd0', axis: 'left' },
    { key: 'tx', label: 'TX · upload', color: '#35a77d', axis: 'left' }
  ]
  if (mode.value === 'temperature') {
    if (props.nodes?.length) return props.nodes.map((node, i) => ({
      key: 'temp:' + node.id, label: node.name, color: palette[i % palette.length], axis: 'left'
    }))
    return [{ key: 'temp', label: 'Temperature', color: '#e0a342', axis: 'left' }]
  }
  if (mode.value === 'hardware') return [
    { key: 'cpu_freq_hz', label: 'CPU frequency', color: '#e0a342', axis: 'left' },
    { key: 'disk_read_bps', label: 'Disk read', color: '#398bd0', axis: 'right' },
    { key: 'disk_write_bps', label: 'Disk write', color: '#9a7bd1', axis: 'right' }
  ]
  return [
    { key: 'cpu', label: 'CPU', color: 'var(--chart-cpu)', axis: 'left' },
    { key: 'ram', label: 'Memory', color: 'var(--chart-ram)', axis: 'left' }
  ]
})
const hovered = ref<number | null>(null)
const active = computed(() => hovered.value === null ? props.points.at(-1) : props.points[hovered.value])
const svgEl = ref<SVGSVGElement | null>(null)
const width = ref(780)
const scrubId = useId()
let observer: ResizeObserver | undefined
watch(svgEl, el => {
  observer?.disconnect()
  if (el) {
    observer = new ResizeObserver(entries => {
      width.value = Math.max(280, Math.round(entries[0].contentRect.width))
    })
    observer.observe(el)
  }
})
onUnmounted(() => observer?.disconnect())
watch(() => props.points.length, length => {
  if (hovered.value !== null && hovered.value >= length) hovered.value = length ? length - 1 : null
})
const left = computed(() => 46)
const right = computed(() => width.value - (mode.value === 'hardware' ? 54 : 14))
const plotWidth = computed(() => right.value - left.value)
const ticks = computed(() => width.value < 480 ? 3 : 5)
const plotTop = computed(() => props.compact ? 18 : 28)
const plotBottom = computed(() => props.compact ? 130 : 208)
const plotHeight = computed(() => plotBottom.value - plotTop.value)
const chartHeight = computed(() => props.compact ? 164 : 248)
const timeY = computed(() => props.compact ? 152 : 232)

function rawValue(point: Point, key: string): number | null {
  let value: number | null | undefined
  if (key.startsWith('temp:')) value = point.tempByNode?.[key.slice(5)]
  else value = (point as any)[key]
  return typeof value === 'number' && Number.isFinite(value) ? value : null
}
function converted(point: Point, item: Series): number | null {
  const value = rawValue(point, item.key)
  if (value === null) return null
  if (item.key === 'rx' || item.key === 'tx') return value / 1e6
  if (item.key === 'cpu_freq_hz') return value / 1e9
  if (item.key === 'disk_read_bps' || item.key === 'disk_write_bps') return value / 1048576
  return value
}
function niceCeiling(value: number) {
  if (value <= 0) return 1
  const power = 10 ** Math.floor(Math.log10(value))
  const fraction = value / power
  const factor = fraction <= 1 ? 1 : fraction <= 2 ? 2 : fraction <= 2.5 ? 2.5 : fraction <= 5 ? 5 : 10
  return factor * power
}
const scale = computed(() => {
  const leftValues = props.points.flatMap(point => series.value.filter(item => item.axis === 'left').map(item => converted(point, item))).filter((v): v is number => v !== null)
  const rightValues = props.points.flatMap(point => series.value.filter(item => item.axis === 'right').map(item => converted(point, item))).filter((v): v is number => v !== null)
  if (mode.value === 'resource') return { leftMin: 0, leftMax: 100, rightMin: 0, rightMax: 1 }
  if (mode.value === 'temperature') {
    const min = leftValues.length ? Math.floor(Math.min(...leftValues) / 10) * 10 - 10 : 30
    const max = leftValues.length ? Math.max(min + 20, Math.ceil(Math.max(...leftValues) / 10) * 10 + 10) : 70
    return { leftMin: min, leftMax: max, rightMin: 0, rightMax: 1 }
  }
  if (mode.value === 'hardware') return {
    leftMin: 0,
    leftMax: Math.max(0.1, Math.ceil(Math.max(0, ...leftValues) * 10) / 10),
    rightMin: 0,
    rightMax: niceCeiling(Math.max(0, ...rightValues))
  }
  return { leftMin: 0, leftMax: niceCeiling(Math.max(0, ...leftValues)), rightMin: 0, rightMax: 1 }
})
const x = (at: number) => left.value + Math.max(0, Math.min(1, (at - props.start) / Math.max(1, props.end - props.start))) * plotWidth.value
const y = (value: number, axis: 'left' | 'right' = 'left') => {
  const min = axis === 'left' ? scale.value.leftMin : scale.value.rightMin
  const max = axis === 'left' ? scale.value.leftMax : scale.value.rightMax
  return plotBottom.value - Math.max(0, Math.min(1, (value - min) / Math.max(0.000001, max - min))) * plotHeight.value
}
function shape(item: Series) {
  let path = '', previous = 0, pen = false
  const dots: { x: number; y: number; isolated: boolean }[] = []
  for (const point of props.points) {
    const value = converted(point, item)
    if (value === null) { pen = false; continue }
    const px = x(point.at), py = y(value, item.axis)
    const connected = pen && point.at - previous <= props.step * 1.5
    path += (connected ? 'L' : 'M') + px.toFixed(2) + ' ' + py.toFixed(2) + ' '
    if (connected && dots.length) dots[dots.length - 1].isolated = false
    dots.push({ x: px, y: py, isolated: !connected })
    pen = true
    previous = point.at
  }
  return { path, dots }
}
const plots = computed(() => series.value.map(item => ({ ...item, ...shape(item) })))
const hasData = computed(() => plots.value.some(plot => plot.dots.length))
const timeLabel = (at: number) => !at ? '—' : new Date(at).toLocaleString(undefined,
  props.end - props.start > 2 * 86400000 ? { month: 'short', day: 'numeric' } : { hour: '2-digit', minute: '2-digit', hour12: false })
function unit(item: Series) {
  if (item.key === 'rx' || item.key === 'tx') return ' Mb/s'
  if (item.key === 'temp' || item.key.startsWith('temp:')) return ' °C'
  if (item.key === 'cpu_freq_hz') return ' GHz'
  if (item.key === 'disk_read_bps' || item.key === 'disk_write_bps') return ' MiB/s'
  return '%'
}
function format(point: Point, item: Series) {
  const value = converted(point, item)
  return value === null ? '—' : value.toFixed(item.key === 'cpu_freq_hz' ? 2 : 1) + unit(item)
}
const chartLabel = computed(() => ({
  resource: 'CPU and memory usage over selected time range',
  network: 'Network traffic history',
  temperature: 'Temperature by node history',
  hardware: 'CPU frequency and disk I/O history'
}[mode.value]))
const leftAxisLabel = computed(() => mode.value === 'temperature' ? '°C' : mode.value === 'hardware' ? 'GHz' : mode.value === 'network' ? 'Mb/s' : '%')
const rightAxisLabel = computed(() => mode.value === 'hardware' ? 'MiB/s' : '')
function hover(event: PointerEvent) {
  const svg = event.currentTarget as SVGSVGElement
  const rect = svg.getBoundingClientRect()
  const position = (event.clientX - rect.left) * width.value / rect.width
  const at = props.start + Math.max(0, Math.min(1, (position - left.value) / plotWidth.value)) * (props.end - props.start)
  let nearest = -1, distance = Infinity
  props.points.forEach((point, index) => {
    const diff = Math.abs(point.at - at)
    if (diff < distance) { nearest = index; distance = diff }
  })
  hovered.value = nearest < 0 ? null : nearest
}
function move(by: number) {
  if (!props.points.length) return
  hovered.value = Math.max(0, Math.min(props.points.length - 1, (hovered.value ?? props.points.length - 1) + by))
}
function axisLabel(value: number, axis: 'left' | 'right') {
  if (mode.value === 'hardware') return value.toFixed(1)
  if (mode.value === 'temperature') return value.toFixed(0)
  if (mode.value === 'network') return value.toFixed(1)
  return value.toFixed(0)
}
</script>

<template>
<div class="history-chart">
 <div class="chart-legend">
  <span v-for="item in series" :key="item.key"><i :style="{background:item.color}"></i>{{item.label}}</span>
  <span class="chart-unit">{{leftAxisLabel}}{{rightAxisLabel ? ' left · '+rightAxisLabel+' right' : ''}}</span>
 </div>
 <div v-if="!hasData" class="chart-empty" role="status">{{loading ? 'Loading history…' : 'No measurements in this time range'}}</div>
 <template v-else>
  <svg ref="svgEl" class="chart" :viewBox="'0 0 '+width+' '+chartHeight" role="img" :aria-label="chartLabel" @pointermove="hover" @pointerleave="hovered=null">
   <g v-for="i in 5" :key="'left-'+i">
    <line :x1="left" :x2="right" :y1="plotTop+(i-1)*plotHeight/4" :y2="plotTop+(i-1)*plotHeight/4" class="chart-grid"/>
    <text :x="left-8" :y="plotTop+4+(i-1)*plotHeight/4" text-anchor="end">{{axisLabel(scale.leftMax-(i-1)*(scale.leftMax-scale.leftMin)/4,'left')}}</text>
   </g>
   <g v-if="mode==='hardware'">
    <text v-for="i in 5" :key="'right-'+i" :x="right+8" :y="plotTop+4+(i-1)*plotHeight/4" text-anchor="start">{{axisLabel(scale.rightMax-(i-1)*(scale.rightMax-scale.rightMin)/4,'right')}}</text>
   </g>
   <g v-for="i in ticks" :key="'time-'+i">
    <line :x1="left+(i-1)*plotWidth/(ticks-1)" :x2="left+(i-1)*plotWidth/(ticks-1)" :y1="plotTop" :y2="plotBottom" class="chart-grid vertical"/>
    <text :x="left+(i-1)*plotWidth/(ticks-1)" :y="timeY" :text-anchor="i===1?'start':i===ticks?'end':'middle'">{{timeLabel(start+(i-1)*(end-start)/(ticks-1))}}</text>
   </g>
   <g v-for="plot in plots" :key="plot.key">
    <path :d="plot.path" :stroke="plot.color" fill="none" stroke-width="2" vector-effect="non-scaling-stroke" stroke-linecap="round"/>
    <circle v-for="(dot,index) in plot.dots.filter(item=>item.isolated)" :key="index" :cx="dot.x" :cy="dot.y" r="2.5" :fill="plot.color"/>
   </g>
   <g v-if="active">
    <line :x1="x(active.at)" :x2="x(active.at)" :y1="plotTop" :y2="plotBottom" stroke="var(--chart-crosshair)" stroke-dasharray="3 4"/>
    <template v-for="item in series" :key="item.key">
     <circle v-if="converted(active,item)!==null" :cx="x(active.at)" :cy="y(converted(active,item)!,item.axis)" r="3" :fill="item.color" stroke="#fff" stroke-width="1.5"/>
    </template>
   </g>
  </svg>
  <div class="chart-readout">
   <div><small>{{hovered===null?'Latest bucket':'Selected bucket'}}</small><strong>{{active?new Date(active.at).toLocaleString():'—'}}</strong></div>
   <div v-for="item in series" :key="item.key"><small>{{item.label}}</small><strong>{{active?format(active,item):'—'}}</strong></div>
   <div><small>Samples</small><strong>{{active?.count??'—'}}</strong></div>
   <div class="chart-scrub"><label :for="scrubId" class="sr-only">Inspect history point</label><input :id="scrubId" type="range" :min="0" :max="Math.max(0,points.length-1)" :value="hovered??Math.max(0,points.length-1)" :disabled="points.length<2" @input="hovered=Number(($event.target as HTMLInputElement).value)" @keydown.left.prevent="move(-1)" @keydown.right.prevent="move(1)"></div>
  </div>
  <p v-if="points.length<2" class="chart-status">Only one bucket is available. Trend lines will build as additional samples arrive.</p>
 </template>
 <p v-if="!compact" class="chart-caption">Missing measurements remain as gaps; no synthetic values or interpolation. {{step>=60000?'Bucket averages':(step/1000)+'-second buckets'}}</p>
</div>
</template>
