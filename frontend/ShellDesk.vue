<script setup lang="ts">
import {onMounted,onBeforeUnmount,nextTick,ref,watch,shallowRef} from 'vue'
import {Terminal} from '@xterm/xterm'
import {FitAddon} from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import {TerminalSquare,Columns2,X,ShieldCheck} from '@lucide/vue'

type Frame={Sequence:number,Data:string,End:boolean,Failed:boolean,Dropped?:boolean}
type Kept={Key:string,Name:string,Sent:number,Received:number,Layout:number}
interface API{
 Page(id:string,token:string,revision:number,show:boolean):Promise<string>
 Attach(id:string,token:string,view:string):Promise<Kept[]|null>
 Focus(id:string,token:string,view:string,key:string,revision:number):Promise<string>
 Open(id:string,token:string,view:string,parent:string,cols:number,rows:number):Promise<string>
 Close(id:string,token:string,key:string):Promise<void>
 Next(id:string,token:string,view:string,key:string):Promise<Frame>
 Send(id:string,token:string,view:string,key:string,focus:string,seq:number,text:string,paste:boolean):Promise<void>
 Resize(id:string,token:string,view:string,key:string,seq:number,cols:number,rows:number):Promise<void>
}
const api=():API=>(window as any).go.main.ShellDesk
const props=defineProps<{relaxed?:boolean,id:string,token:string,visible:boolean}>()
const emit=defineEmits<{count:[number]}>()
const {id}=props
type Pane={key:string,num:number,term:Terminal,fit:FitAddon,watcher?:ResizeObserver,root?:HTMLElement,
 sent:number,received:number,layout:number,reading:boolean,sending:boolean,sizing:boolean,resizeAgain:boolean}
const panes=shallowRef<Pane[]>([])
const view=ref(''),selected=ref(''),notice=ref(''),opening=ref(false),pasting=ref(false)
let composing='',alive=true,revision=0,focusSeq=0,timer=0,lease='',target='',queue:string[]=[]
const encoder=new TextEncoder()
const has=(p:Pane)=>alive&&panes.value.includes(p)
const shown=()=>alive&&props.visible&&!document.hidden
const usable=(p:Pane)=>shown()&&has(p)&&!!view.value&&!opening.value&&!pasting.value&&document.hasFocus()&&document.activeElement===p.term.textarea
const explain=(s:string)=>{if(alive)notice.value=s}
function windowBlur(){
 if(pasting.value&&target&&view.value){
  // The preview is a native modal. Only the backend knows if it is still open.
  void api().Focus(id,props.token,view.value,'@window',++focusSeq).catch(()=>{})
  return
 }
 release()
}
function release(){
 composing=''
 const old=target
 selected.value='';lease='';target='';queue=[]
 if(old&&view.value)void api().Focus(id,props.token,view.value,'',++focusSeq).catch(()=>{})
}
async function activate(p:Pane){
 if(!usable(p)||target===p.key||p.sending)return
 release()
 target=p.key
 const n=++focusSeq,owner=view.value
 try{
  const grant=await api().Focus(id,props.token,owner,p.key,n)
  if(n!==focusSeq||owner!==view.value||!usable(p)||!grant)return
  lease=grant;selected.value=p.key;notice.value=''
 }catch{if(n===focusSeq){release();explain('输入已暂停，请重新点击目标终端。')}}
}
function requestFocus(p:Pane){
 if(!shown()||!has(p)||opening.value||pasting.value)return
 p.term.focus()
 void activate(p)
}
async function page(){
 release()
 const n=++revision,show=shown()
 view.value=''
 try{
  const v=await api().Page(id,props.token,n,show)
  if(!alive||revision!==n||!shown()||!show)return
  if(props.relaxed&&!panes.value.length)await restore(v)
  if(!alive||revision!==n||!shown())return
  view.value=v
  resume()
  await nextTick()
  for(const p of panes.value)resize(p)
 }catch{
  if(!alive||revision!==n||!show)return
  // A sample may still be running. Try again once before asking for a click.
  if(props.relaxed&&!retried){retried=true;window.setTimeout(()=>{if(alive&&revision===n&&shown()&&!view.value)void page()},900)}
  else explain('终端页面未激活，请点击重新激活。')
  return
 }
 if(show)retried=false
}
let retried=false
function build(key:string,num:number,kept?:Kept):Pane{
 const term=new Terminal({cols:92,rows:24,scrollback:props.relaxed?5000:1000,fontSize:14,fontFamily:'Consolas, "Microsoft YaHei UI", monospace',
  allowProposedApi:false,linkHandler:{activate:()=>{}},theme:{background:'#101319',foreground:'#dae0ef',cursor:'#a8b5ff'}})
 return {key,num,term,fit:new FitAddon(),sent:kept?.Sent??0,received:kept?.Received??0,layout:kept?.Layout??0,reading:false,sending:false,sizing:false,resizeAgain:false}
}
// Terminals belong to the connection. This page only shows them again.
async function restore(v:string){
 const list=await api().Attach(id,props.token,v)??[]
 if(!alive||panes.value.length)return
 panes.value=list.map(k=>build(k.Key,Number(k.Name.slice(-1))||1,k))
 emit('count',panes.value.length)
}
// The page lost its place, the terminal did not. Forget the local copy without
// closing anything, then ask for the terminals that are still running.
function detach(reason:string){
 release();view.value=''
 for(const p of panes.value){p.watcher?.disconnect();p.term.dispose()}
 panes.value=[]
 explain(reason)
 window.setTimeout(()=>{if(alive&&shown()&&!view.value)void page()},900)
}
function drop(p:Pane,reason:string,closed=false){
 if(!has(p))return
 if(target===p.key)release()
 p.watcher?.disconnect();p.term.dispose()
 panes.value=panes.value.filter(q=>q!==p)
 emit('count',panes.value.length)
 if(!closed)void api().Close(id,props.token,p.key).catch(()=>explain('未确认关闭，请断开管理连接。'))
 explain(reason)
}
async function flush(p:Pane){
 if(p.sending||!usable(p)||selected.value!==p.key||!lease)return
 const approved=lease,owner=view.value
 p.sending=true
 try{
  while(queue.length&&usable(p)&&lease===approved&&owner===view.value&&selected.value===p.key){
   const key=queue.shift()!
   await api().Send(id,props.token,owner,p.key,approved,++p.sent,key,false)
  }
 }catch{
  if(has(p)&&props.relaxed)detach('输入可能没有送达，请先核对终端内容。未重发按键。')
  else if(has(p))drop(p,'无法核实输入结果，已关闭该终端。请先核对远端状态，未重发按键。')
 }finally{p.sending=false}
}
function type(p:Pane,text:string){
 if(!usable(p)||!text)return
 if(selected.value!==p.key||!lease){
  release();explain('焦点尚未就绪，输入已停止。请点击目标终端，看到“输入中”后再键入。');return
 }
 if(queue.length>=128||encoder.encode(text).length>256){
  release();explain('输入过长或网络积压，已停止输入。请核对远端状态。');return
 }
 queue.push(text);void flush(p)
}
async function paste(p:Pane,event:ClipboardEvent){
 event.preventDefault();event.stopImmediatePropagation()
 if(!event.isTrusted||!usable(p)||selected.value!==p.key||!lease||composing)return
 if(p.sending||queue.length){explain('请等待上一段输入完成，再粘贴。');return}
 const text=(event.clipboardData?.getData('text/plain')??'').replace(/\r\n/g,'\n')
 if(!text||encoder.encode(text).length>4096||text.split('\n').length>32||/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\ufffd]/u.test(text.replaceAll('\n',''))){
  explain('仅允许粘贴纯文本，最多 32 行和 4096 字节，请去除控制字符。');return
 }
 const approval=lease
 if(props.relaxed&&!text.includes('\n')){
  // One line only reaches the prompt. It keeps the focus and runs on Enter.
  p.sending=true
  try{await api().Send(id,props.token,view.value,p.key,approval,++p.sent,text,true)}
  catch{if(has(p))detach('粘贴内容可能没有送达，请先核对终端内容。未自动重发。')}
  finally{p.sending=false;void flush(p)}
  return
 }
 pasting.value=true;selected.value='';lease='';queue=[]
 try{
  await api().Send(id,props.token,view.value,p.key,approval,++p.sent,text,true)
  explain('已发送到终端 '+p.num+'。继续输入前请点击目标终端。')
 }catch(e){explain(String(e)+'。未自动重发，请先核对远端状态。')}
 finally{target='';pasting.value=false}
}
// One request per terminal is open at a time. The backend answers when there is
// output, or after a second without any, so an idle terminal costs almost nothing.
async function poll(p:Pane){
 if(p.reading)return
 p.reading=true
 try{while(has(p)&&view.value&&shown())await next(p)}
 finally{p.reading=false}
}
async function next(p:Pane){
 const owner=view.value,asked=performance.now()
 try{
  const r=await api().Next(id,props.token,owner,p.key)
  if(!has(p))return
  if(r.End){
   drop(p,'终端 '+p.num+(r.Failed?' 连接异常结束。':' 已退出。')+'远端任务可能继续运行。',true)
   return
  }
  if(r.Dropped)explain('终端 '+p.num+' 输出过多，较早的内容已省略。')
  if(r.Data){
   if(r.Sequence!==p.received+1){if(props.relaxed)detach('终端内容不连续，正在重新读取。');else drop(p,'输出序号异常，已关闭此终端。');return}
   p.received=r.Sequence
   await new Promise<void>(done=>p.term.write(Uint8Array.from(atob(r.Data),x=>x.charCodeAt(0)),done))
  }else if(performance.now()-asked<20)await new Promise(r=>setTimeout(r,20)) // never spin
 }catch{if(view.value===owner&&has(p)&&props.relaxed)detach('终端页面已更新，正在重新读取。');else if(view.value===owner&&has(p))drop(p,'无法读取此终端，已停止输入。远端任务可能继续运行。')}
}
const resume=()=>panes.value.forEach(p=>void poll(p))
async function resize(p:Pane){
 if(!has(p)||!shown()||!view.value||!p.root?.clientWidth)return
 if(p.sizing){p.resizeAgain=true;return}
 p.sizing=true
 const owner=view.value
 try{
  const v=p.fit.proposeDimensions()
  if(!v)return
  const cols=Math.min(400,Math.max(15,v.cols)),rows=Math.min(180,Math.max(4,v.rows))
  if(p.term.cols===cols&&p.term.rows===rows&&p.layout>0)return
  await api().Resize(id,props.token,owner,p.key,++p.layout,cols,rows)
  if(has(p))p.term.resize(cols,rows)
 }catch{if(has(p)&&owner===view.value)explain('尺寸同步失败，请调整窗口，或重新开启终端。')}
 finally{p.sizing=false;if(p.resizeAgain){p.resizeAgain=false;void resize(p)}}
}
function mount(p:Pane,root:HTMLElement){
 if(!root||p.root||!has(p))return
 p.root=root
 const term=p.term
 term.loadAddon(p.fit)
 for(const n of [0,1,2,7,8,9,50,52,1337])term.parser.registerOscHandler(n,()=>true)
 term.open(root)
 term.attachCustomKeyEventHandler(e=>!(e.ctrlKey&&['v','k'].includes(e.key.toLowerCase())||e.shiftKey&&e.key==='Insert'))
 // Never forward onData. It also carries automatic replies to terminal queries.
 term.onKey(({key,domEvent})=>{if(domEvent.isTrusted&&!domEvent.isComposing&&!composing)type(p,key)})
 root.addEventListener('compositionstart',e=>{
  composing=e.isTrusted&&usable(p)&&selected.value===p.key?lease:''
 },true)
 // Some input methods commit via a trusted non-composing input before
 // compositionend. Consume the original lease once across both paths.
 root.addEventListener('input',event=>{
  const e=event as InputEvent
  if(!e.isTrusted||e.isComposing||e.inputType!=='insertText'||!composing||selected.value!==p.key)return
  const approval=composing
  composing=''
  if(approval===lease&&e.data)type(p,e.data)
 },true)
 root.addEventListener('compositionend',e=>{
  const approved=composing
  composing=''
  if(e.isTrusted&&approved&&approved===lease&&selected.value===p.key)type(p,e.data)
 },true)
 root.addEventListener('paste',e=>void paste(p,e),true)
 root.addEventListener('focusin',()=>void activate(p))
 root.addEventListener('focusout',e=>{
  if(target!==p.key)return
  if(pasting.value&&!e.relatedTarget&&!document.hasFocus())return windowBlur()
  release()
 })
 root.addEventListener('click',e=>{if(e.isTrusted)requestFocus(p)})
 p.watcher=new ResizeObserver(()=>void resize(p))
 p.watcher.observe(root)
 void resize(p)
}
async function open(){
 if(!shown()||!view.value||opening.value||pasting.value||panes.value.length>=2)return
 const owner=view.value,first=panes.value[0]
 release();opening.value=true;notice.value=''
 let key=''
 try{
  key=await api().Open(id,props.token,owner,first?.key??'',92,24)
  if(!shown()||owner!==view.value||first!==panes.value[0]){void api().Close(id,props.token,key).catch(()=>{});return}
  const p=build(key,first?.num===1?2:1)
  panes.value=[...panes.value,p]
  emit('count',panes.value.length)
  void poll(p)
  await nextTick()
  opening.value=false
  if(view.value===owner)requestFocus(p)
 }catch(e){
  if(key)void api().Close(id,props.token,key).catch(()=>{})
  explain(String(e))
 }finally{opening.value=false}
}
function refocus(){
 if(shown()&&!view.value&&!opening.value)void page()
}
watch(()=>props.visible,page,{flush:'sync'})
// Administrator mode replaces the token while this page stays open.
watch(()=>props.token,t=>{if(props.relaxed&&t&&props.visible)void page()})
onMounted(()=>{
 if(props.visible)void page()
 window.addEventListener('blur',windowBlur)
 window.addEventListener('focus',refocus)
 document.addEventListener('visibilitychange',page)
 timer=window.setInterval(resume,500) // only restarts a reader that stopped
})
onBeforeUnmount(()=>{
 release();alive=false;clearInterval(timer)
 window.removeEventListener('blur',windowBlur)
 window.removeEventListener('focus',refocus)
 document.removeEventListener('visibilitychange',page)
 void api().Page(id,props.token,++revision,false).catch(()=>{})
 for(const p of panes.value){p.watcher?.disconnect();p.term.dispose();if(!props.relaxed)void api().Close(id,props.token,p.key).catch(()=>{})}
})
</script>

<template>
 <div class="shell-desk" @drop.capture.prevent.stop @dragover.prevent @contextmenu.prevent>
  <div class="shell-bar">
   <span><ShieldCheck/> {{opening?'等待本人验证':pasting?'请核对粘贴预览':!panes.length?(relaxed?'每次连接首次开启时确认':'按需开启 · 每个终端单独验证'):selected?'输入已定位到选中终端':'输入已暂停 · 点击终端继续'}}</span>
   <button v-if="!view&&!opening" @click="page">重新激活</button>
   <button v-else-if="panes.length===1" :disabled="opening||pasting" @click="open"><Columns2/>添加分屏</button>
  </div>
  <p v-if="notice" role="status" class="feedback">{{notice}}</p>
  <div v-if="!panes.length" class="shell-empty">
   <TerminalSquare/>
   <h2>交互终端</h2>
   <p>可用当前账户执行任意命令。{{relaxed?'锁定界面时终端继续运行，断开连接时关闭。':'终端与管理连接同时到期。'}}<br>切换页面或主机时保留会话，返回后需重新点选终端才能输入。</p>
   <button :disabled="!view||opening" @click="open"><TerminalSquare/>核对并开启终端</button>
  </div>
  <div class="grid-shell" v-else :class="{split:panes.length===2}">
   <section v-for="p in panes" :key="p.key" :class="{receiving:selected===p.key}">
    <div class="shell-title">
     <button @click="requestFocus(p)">终端 {{p.num}}　{{selected===p.key?'输入中':'暂停输入'}}</button>
     <button :aria-label="'关闭终端 '+p.num" @click="drop(p,'已关闭终端 '+p.num+'。远端任务可能继续运行。')"><X/></button>
    </div>
    <div class="viewport" :ref="el=>mount(p,el as HTMLElement)"></div>
   </section>
  </div>
  <footer v-if="panes.length">{{relaxed?'单行粘贴直接写入，多行粘贴先核对':'Ctrl + V 粘贴前须核对'}}　·　不保存本机终端历史　·　关闭后远端任务可能继续运行</footer>
 </div>
</template>
<style scoped>
.shell-desk{font-size:13px;min-width:0}
.shell-bar,.shell-title,.shell-bar span,button{display:flex;align-items:center;gap:7px}
.shell-bar,.shell-title{justify-content:space-between}
.shell-bar{color:#b7c1d7;min-height:34px;margin-bottom:8px;flex-wrap:wrap}
svg{width:16px;height:16px}
.shell-bar button,.shell-empty button{padding:7px 12px;background:#303959;border:1px solid #495987;color:#d2daff}
.shell-empty{display:flex;flex-direction:column;align-items:center;justify-content:center;text-align:center;min-height:230px;height:43vh;background:#14171e;border:1px solid #303746;border-radius:9px}
.shell-empty>svg{color:#aeb9fc;width:33px;height:33px}
h2{font-size:18px;margin:12px 0 0}
.shell-empty p{line-height:1.8;color:#b1bbcf}
.shell-empty button{background:#a2adff;color:#121623;font-weight:600}
.feedback{overflow-wrap:anywhere;background:#2b2930;color:#f9d9b8;border-radius:6px;padding:8px 12px}
.grid-shell{display:grid;grid-template-columns:minmax(0,1fr);gap:10px;min-height:178px;height:clamp(178px,calc(100vh - 368px),980px)}
.grid-shell.split{grid-template-columns:repeat(2,minmax(0,1fr))}
.grid-shell section{min-width:0;min-height:0;border-radius:7px;overflow:hidden;border:1px solid #353d4b;display:grid;grid-template-rows:auto minmax(0,1fr);background:#101319}
.shell-title{background:#1e232e;color:#bcc6da;padding:0 4px}
.shell-title button{padding:6px 8px}
.receiving .shell-title{background:#2b3450;color:#dce2ff}
.grid-shell section.receiving{border-color:#94a6fa}
.viewport{min-width:0;min-height:0;padding:8px;overflow:hidden;user-select:text}
.viewport :deep(.xterm){height:100%}
footer{font-size:12px;color:#aeb9cf;padding-top:10px;line-height:1.6}
@media(max-width:1050px){.grid-shell.split{grid-template-columns:minmax(0,1fr);grid-template-rows:repeat(2,minmax(136px,1fr));min-height:286px}}
@media(forced-colors:active){.receiving{outline:2px solid Highlight}}
</style>
