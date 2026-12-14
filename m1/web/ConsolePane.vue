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
let queue=Promise.resolve(),pending=0
const {id,nonce}=p
function fail(e:unknown){if(alive){alive=false;emit('failed',String(e))}}
function send(s:string){
 if(!alive)return
 if(pending+s.length>8192){fail('输入积压，已关闭此终端');return}
 pending+=s.length
 queue=queue.then(async()=>{if(alive)await bridge().Send(id,nonce,s)}).catch(fail).finally(()=>pending-=s.length)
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
 term.attachCustomKeyEventHandler(e=>!(e.ctrlKey&&e.key.toLowerCase()==='v'||e.shiftKey&&e.key==='Insert'))
 observer=new ResizeObserver(()=>{if(alive)fit.fit()});observer.observe(el.value!);fit.fit();term.focus()
 timer=window.setInterval(read,50)
 }catch(e){fail(e)}
})
watch(()=>[p.settings.Font,p.settings.Scrollback],()=>{if(alive){term.options.fontSize=p.settings.Font;term.options.scrollback=p.settings.Scrollback;fit.fit()}})
onBeforeUnmount(()=>{alive=false;clearInterval(timer);observer?.disconnect();term?.dispose()})
defineExpose({clear:()=>term.clear(),selection:()=>term.getSelection(),focus:()=>term.focus()})
</script>
<template><div class="pty" ref="el" @focusin="emit('active')" @pointerdown="emit('active')" @paste.capture.prevent.stop @drop.capture.prevent.stop></div></template>
