<script setup lang="ts">
import {ref} from 'vue'
const p=defineProps<{label:string,value:number,min:number,max:number,row?:boolean,reverse?:boolean,percent?:boolean}>()
const emit=defineEmits<{move:[value:number],save:[]}>()
const held=ref(false)
let start=0,initial=0,scale=1
function begin(e:PointerEvent){
 if(e.button!==0)return
 const el=e.currentTarget as HTMLElement
 start=p.row?e.clientY:e.clientX;initial=p.value
 scale=(p.reverse?-1:1)*(p.percent?100/(el.parentElement!.clientWidth||1):1)
 el.setPointerCapture(e.pointerId);held.value=true
}
function change(n:number){emit('move',Math.round(Math.min(p.max,Math.max(p.min,n))))}
function move(e:PointerEvent){if(held.value)change(initial+((p.row?e.clientY:e.clientX)-start)*scale)}
function finish(){if(held.value){held.value=false;emit('save')}}
function key(e:KeyboardEvent){
 if(!(p.row?['ArrowUp','ArrowDown']:['ArrowLeft','ArrowRight']).includes(e.key))return
 e.preventDefault();change(p.value+(p.reverse?-1:1)*(e.key==='ArrowLeft'||e.key==='ArrowUp'?-1:1)*(p.percent?2:10));emit('save')
}
</script>
<template><div class="grip" :class="{horizontal:row,held}" :aria-label="label" :title="label" role="separator" :aria-orientation="row?'horizontal':'vertical'" :aria-valuenow="value" :aria-valuemin="min" :aria-valuemax="max" tabindex="0" @pointerdown.prevent="begin" @pointermove="move" @lostpointercapture="finish" @keydown="key"/></template>
