<script setup lang="ts">
defineProps<{name:string}>()
const paths:Record<string,string[]>={
 folder:['M3 6h7l2 2h9v11H3z'],
 disk:['M4 5h16v14H4z','M7 8h10 M7 12h10 M7 16h4'],
 temperature:['M10 14.5V5a2 2 0 0 1 4 0v9.5a4 4 0 1 1-4 0z','M12 11v6'],
 sun:['M12 3v2 M12 19v2 M3 12h2 M19 12h2 M5.64 5.64l1.42 1.42 M16.94 16.94l1.42 1.42 M18.36 5.64l-1.42 1.42 M7.06 16.94l-1.42 1.42','M16 12a4 4 0 1 1-8 0 4 4 0 0 1 8 0z'],
 moon:['M20.5 14.5A8.5 8.5 0 0 1 9.5 3.5 8.5 8.5 0 1 0 20.5 14.5z'],
 activity:['M3 12h4l3-8 4 16 3-8h4'],
 server:['M4 4h16v6H4z M4 14h16v6H4z','M7 7h.01 M7 17h.01 M11 7h6 M11 17h6'],
 dashboard:['M4 19a8 8 0 1 1 16 0','M12 12l4-4 M12 19v-1'],
 info:['M12 11v6 M12 7h.01','M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0z'],
 cluster:['M3 4h18v7H3z M3 13h18v7H3z','M7 7.5h.01 M7 16.5h.01 M11 7.5h6 M11 16.5h6'],
 node:['M4 6h16v12H4z','M7 9h.01 M7 15h.01 M10 9h7 M10 15h7 M10 18v3 M14 18v3'],
 search:['M10.5 4a6.5 6.5 0 1 0 0 13 6.5 6.5 0 0 0 0-13z','m15.5 15.5 5 5'],
 summary:['M3 4h8v7H3z M14 4h7v7h-7z M3 14h8v6H3z M14 14h7v6h-7z'],
 console:['M3 5h18v14H3z','m7 9 4 3-4 3 M13 15h4'],
 system:['M6 6h12v12H6z M9 9h6v6H9z','M9 3v3 M15 3v3 M9 18v3 M15 18v3 M3 9h3 M3 15h3 M18 9h3 M18 15h3'],
 network:['M9 3h6v5H9z M3 16h6v5H3z M15 16h6v5h-6z','M12 8v5 M6 16v-3h12v3'],
 storage:['M4 5h16v14H4z','M4 13h16 M7 16h.01 M10 16h.01'],
 services:['M4 5h16 M4 12h16 M4 19h16','M8 3v4 M16 10v4 M10 17v4'],
 agent:['M12 3 20 7v5c0 4-4 7-8 9-4-2-8-5-8-9V7z','m8 12 3 3 5-6'],
 alerts:['M12 3 2 20h20z','M12 9v5 M12 17h.01'],
 tasks:['M5 4h14v16H5z','M9 8h6 M9 12h6 M9 16h4'],
 down:['m6 9 6 6 6-6'], right:['m9 6 6 6-6 6'], up:['m6 15 6-6 6 6'],
 menu:['M4 6h16 M4 12h16 M4 18h16'],
 logout:['M11 4H4v16h7 M9 12h12 m-4-4 4 4-4 4'],
 refresh:['M20 7a9 9 0 1 0 1 8 M20 3v6h-6'],
 check:['m5 12 4 4L19 6']
}
</script>
<template><svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path v-for="(d,i) in paths[name]||paths.node" :key="i" :d="d"/></svg></template>
