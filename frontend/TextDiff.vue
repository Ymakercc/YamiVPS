<script setup lang="ts">
import {computed} from 'vue'
const props=defineProps<{old:string,next:string}>()
const diff=computed(()=>{
 const a=props.old.split('\n'),b=props.next.split('\n')
 let start=0,end=0
 while(start<a.length&&start<b.length&&a[start]===b[start])start++
 while(end<a.length-start&&end<b.length-start&&a[a.length-1-end]===b[b.length-1-end])end++
 return {line:start+1,previous:a.slice(start,a.length-end).join('\n'),next:b.slice(start,b.length-end).join('\n')}
})
</script>
<template>
 <small>从第 {{diff.line}} 行起的差异范围</small>
 <div class="compare"><section><b>当前内容</b><pre>{{diff.previous||'（空）'}}</pre></section><section><b>保存后</b><pre>{{diff.next||'（空）'}}</pre></section></div>
</template>
<style scoped>
.compare{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px;margin:8px 0}
pre{font:12px/1.6 Consolas,monospace;white-space:pre-wrap;overflow-wrap:anywhere;max-height:300px;overflow:auto;background:#12151b;padding:10px;border-radius:5px;margin:6px 0;user-select:text}
.compare>:first-child pre{color:#ffc19d}.compare>:last-child pre{color:#84dfbd}
@media(max-width:940px){.compare{grid-template-columns:minmax(0,1fr)}}
</style>
