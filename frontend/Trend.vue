<script setup lang="ts">
import type {Sample} from './types'
const p=defineProps<{values:Sample[], fields:('CPU'|'Memory'|'Disk'|'Down')[],mini?:boolean}>()
const color={CPU:'#919afe',Memory:'#4ec6a3',Disk:'#57b8d0',Down:'#be8fea'}
function coords(key:keyof typeof color){
 const data=p.values,scale=key==='Down'?Math.max(1,...data.map(x=>x[key])):100
 return data.map((s,i)=>{
  if(s[key]<0)return ''
  const x=100*i/Math.max(1,data.length-1)
  const y=94-88*s[key]/scale
  return (i===0||data[i-1][key]<0||s.At-data[i-1].At>10000?'M':'L')+x+','+y
 }).join(' ')
}
</script>
<template>
<svg viewBox="0 0 100 100" :class="mini?'mini':'trend'" preserveAspectRatio="none">
 <path v-if="!mini" v-for="n in 5" :key="n" :d="'M0 '+(n-1)*25+'H100'" stroke="#2b303a" vector-effect="non-scaling-stroke"/>
 <path v-if="!mini" v-for="n in 9" :key="'x'+n" :d="'M'+(n-1)*12.5+' 0V100'" stroke="#262b35" vector-effect="non-scaling-stroke"/>
 <path v-for="k in fields" :key="k" :d="coords(k)" :stroke="color[k]" stroke-width="1.6" fill="none" vector-effect="non-scaling-stroke"/>
</svg>
</template>
