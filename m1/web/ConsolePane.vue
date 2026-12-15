<script setup lang="ts">
import {onMounted,onBeforeUnmount,ref,watch} from 'vue'
import {Terminal} from '@xterm/xterm'
import {FitAddon} from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import {bridge,type Prefs} from './types'
const p=defineProps<{id:string,nonce:string,settings:Prefs}>()
const emit=defineEmits<{failed:[msg:string],active:[]}>()
const el=ref<HTMLElement>()
let term:Terminal,fit:FitAddon,observer:ResizeObserver,alive=true,reading=false,timer=0
// A pane owns one in-flight write and one bounded UTF-8 buffer. Never retry a write.
const {id,nonce}=p,encoder=new TextEncoder()
let buffered='',pendingBytes=0,sending=false
function stop(){
 alive=false
 buffered='';pendingBytes=0
 clearInterval(timer)
 observer?.disconnect()
}
function fail(e:unknown){if(alive){stop();emit('failed',String(e))}}
async function flush(){
 if(sending||!alive)return
 sending=true
 try{
  while(alive&&buffered){
   const batch=buffered
   buffered=''
   await bridge().Send(id,nonce,batch)
   if(alive)pendingBytes-=encoder.encode(batch).length
  }
 }catch{
  fail('输入结果未知，已关闭此终端并丢弃待发送内容。请先核实远端状态，避免重复执行。')
 }finally{sending=false}
}
function send(s:string){
 if(!alive||!s)return
 if(s.length>8192){fail('单次输入过长，已关闭此终端');return}
 const bytes=encoder.encode(s).length
 if(pendingBytes+bytes>8192){fail('输入积压，已关闭此终端并丢弃待发送内容。请核实远端状态。');return}
 pendingBytes+=bytes
 buffered+=s
 void flush()
}
async function read(){
 if(!alive||reading)return
 reading=true
 try{
  const raw=await bridge().ReadTerminal(id,nonce)
  if(alive&&raw){term.write(Uint8Array.from(atob(raw),s=>s.charCodeAt(0)),()=>reading=false);return}
 }catch(e){fail(e)}
 reading=false
}
onMounted(()=>{
 try{
 term=new Terminal({fontSize:p.settings.Font,fontFamily:'Consolas, monospace',scrollback:p.settings.Scrollback,allowProposedApi:false,theme:{background:'#0e1014',foreground:'#e3e6f3',cursor:'#94a0fc'}})
 for(const i of [0,1,2,7,8,9,50,52,1337])term.parser.registerOscHandler(i,()=>true)
 fit=new FitAddon();term.loadAddon(fit);term.open(el.value!)
 term.onResize(({cols,rows})=>bridge().Resize(id,nonce,cols,rows))
 term.onData(send)
 term.attachCustomKeyEventHandler(e=>!(e.ctrlKey&&['v','k'].includes(e.key.toLowerCase())||e.shiftKey&&e.key==='Insert'))
 observer=new ResizeObserver(()=>{if(alive)fit.fit()});observer.observe(el.value!);fit.fit();term.focus()
 timer=window.setInterval(read,50)
 }catch(e){fail(e)}
})
watch(()=>[p.settings.Font,p.settings.Scrollback],()=>{if(alive){term.options.fontSize=p.settings.Font;term.options.scrollback=p.settings.Scrollback;fit.fit()}})
onBeforeUnmount(()=>{stop();term?.dispose()})
defineExpose({stop,clear:()=>term.clear(),selection:()=>term.getSelection(),focus:()=>term.focus()})
</script>
<template><div class="pty" ref="el" @focusin="emit('active')" @pointerdown="emit('active')" @paste.capture.prevent.stop @drop.capture.prevent.stop></div></template>
