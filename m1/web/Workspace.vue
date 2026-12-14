<script setup lang="ts">
import {computed,onMounted,onUnmounted,ref,nextTick,watch} from 'vue'
import {HeartPulse,Cpu,HardDrive,Wrench,FileText,RefreshCw,Shield,KeyRound,Unplug,Folder,File,ArrowUp,SquareTerminal,Maximize,Minimize,Trash2,RefreshCcw,Copy,LockKeyhole,ArrowRight,Link,ChevronRight,X,ArrowDown} from '@lucide/vue'
import {bridge,commands,bytes,date,type Host,type Tab,type Listing,type Entry} from './types'
import {Terminal} from '@xterm/xterm'
import {FitAddon} from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import Trend from './Trend.vue'
const p=defineProps<{host:Host,tab:Tab}>()
const emit=defineEmits<{error:[message:string],retry:[],disconnect:[]}>()
const id=p.host.ID,token=p.tab.Token
const view=ref('概览'),text=ref(''),label=ref('终端'),waiting=ref(false),period=ref(15),clock=ref(Date.now()),list=ref<Listing>(),filter=ref(''),preview=ref<Listing>(),showHidden=ref(false)
const modal=ref(''),container=ref<HTMLElement>(),nonce=ref(''),authenticating=ref(false),follow=ref(false)
const colors=[HeartPulse,Cpu,HardDrive,Wrench,FileText,RefreshCw]
const online=computed(()=>p.tab.Status==='在线')
const data=computed(()=>(p.tab.Samples||[]).filter(x=>x.At>=clock.value-period.value*60000))
const sample=computed(()=>p.tab.Samples?.at(-1))
const count=(ms:number)=>Math.max(0,Math.ceil((ms-clock.value)/1000))
const elapsed=computed(()=>{const v=count(p.tab.Until);return String(Math.floor(v/60)).padStart(2,'0')+':'+String(v%60).padStart(2,'0')})
const panes=['概览','终端','文件','服务','日志']
const metrics=computed(()=>{
 const s=sample.value
 if(!s)return []
 const pc=(n:number)=>n<0?'—':Math.round(n)+'%'
 return [
 {title:'CPU',num:pc(s.CPU),sub:s.System,key:'CPU' as const},
 {title:'内存',num:pc(s.Memory),sub:bytes(s.Total*1024*s.Memory/100)+' / '+bytes(s.Total*1024),key:'Memory' as const},
 {title:'磁盘',num:pc(s.Disk),sub:bytes(s.Size*1024*s.Disk/100)+' / '+bytes(s.Size*1024),key:'Disk' as const},
 {title:'网络',num:s.Down<0?'—':bytes(s.Down)+'/s',sub:s.Up<0?'采集中':'↑ '+bytes(s.Up)+'/s',key:'Down' as const}]
})
const entries=computed(()=>(list.value?.Rows||[]).filter(x=>(showHidden.value||!x.Name.startsWith('.'))&&x.Name.toLowerCase().includes(filter.value.toLowerCase())).sort((a,b)=>Number(b.Directory)-Number(a.Directory)||a.Name.localeCompare(b.Name)))
const filtered=computed(()=>filter.value?text.value.split('\n').filter(s=>s.toLowerCase().includes(filter.value.toLowerCase())).join('\n'):text.value)
const crumbs=computed(()=>(list.value?.Path||'').split('/').filter(Boolean))
let alive=true,term:Terminal|undefined,fit:FitAddon|undefined,resize:ResizeObserver|undefined,reading=false,timer=0,ticks=0
function fail(e:unknown){if(alive)emit('error',String(e))}
const watching=ref(false)
function pause(){
 if(watching.value){watching.value=false;void bridge().PauseView(id,token)}
}
async function run(key:string){
 if(!online.value||waiting.value)return
 if(nonce.value){emit('error','请先结束临时管理，再运行只读查询');return}
 if(key!=='tmux')pause()
 if(key!=='logs')follow.value=false
 waiting.value=true;label.value=commands.find(q=>q[0]===key)?.[1]||'查询'
 if(view.value!=='概览')view.value=key==='services'?'服务':key==='logs'?'日志':'终端'
 if(!watching.value)text.value=''
 try{const result=await bridge().Query(id,token,key);if(alive){watching.value=key==='tmux';text.value=result||'查询完成，无输出'}}catch(e){watching.value=false;text.value='';fail(e)}finally{waiting.value=false}
}
defineExpose({run})
function change(pane:string){
 if(nonce.value&&pane!=='终端'){emit('error','切换前请先结束临时管理');return}
 if(waiting.value)return
 if(pane==='文件')pause()
 view.value=pane;filter.value='';preview.value=undefined;follow.value=false
 if(pane==='文件'&&!list.value)browse('')
 if(pane==='服务'||pane==='日志')run(pane==='服务'?'services':'logs')
}
async function browse(path:string,file=false){
 if(waiting.value||!online.value)return
 waiting.value=true
 try{
  const out:Listing=await bridge().Browse(id,token,path,file)
  if(!alive)return
  if(file)preview.value=out
  else{list.value=out;filter.value='';preview.value=undefined}
 }catch(e){fail(e)}finally{waiting.value=false}
}
function go(entry:Entry){if(entry.Link)return;const path=(list.value?.Path==='/'?'':list.value?.Path)+'/'+entry.Name;browse(path,!entry.Directory)}
function up(){browse('/'+crumbs.value.slice(0,-1).join('/'))}
function clear(){text.value='';term?.clear()}
async function copy(){
 const value=term?.getSelection()||(!term?filtered.value:'')
 if(value&&!await (window as any).runtime.ClipboardSetText(value))emit('error','复制失败')
}
function end(){
 const n=nonce.value;nonce.value=''
 resize?.disconnect();term?.dispose();term=undefined;fit=undefined;modal.value=''
 if(n)void bridge().EndTerminal(id,n)
}
let queue=Promise.resolve()
function send(value:string){
 const n=nonce.value
 if(!n)return
 queue=queue.then(async()=>{if(alive&&nonce.value===n)await bridge().Send(id,n,value)}).catch(e=>{if(nonce.value===n){end();fail(e)}})
}
async function open(){
 pause();modal.value='';authenticating.value=true
 try{
  const n=await bridge().OpenTerminal(id,token,90,25)
  if(!alive){void bridge().EndTerminal(id,n);return}
  nonce.value=n;view.value='终端';text.value=''
  await nextTick()
  if(!alive||!container.value){end();return}
  const t=term=new Terminal({fontSize:13,fontFamily:'Consolas, monospace',scrollback:2000,allowProposedApi:false,theme:{background:'#0e1014',foreground:'#e3e6f3',cursor:'#94a0fc'}})
  for(const i of [0,1,2,7,8,9,50,52,1337])t.parser.registerOscHandler(i,()=>true)
  fit=new FitAddon();t.loadAddon(fit);t.open(container.value)
  t.onResize(({cols,rows})=>bridge().Resize(id,n,cols,rows))
  t.onData(send)
  t.attachCustomKeyEventHandler(e=>!(e.ctrlKey&&e.key.toLowerCase()==='v'||e.shiftKey&&e.key==='Insert'))
  resize=new ResizeObserver(()=>fit?.fit());resize.observe(container.value);fit.fit();t.focus()
 }catch(e){fail(e);end()}finally{authenticating.value=false}
}
async function read(){
 if(!nonce.value||reading||!term)return
 reading=true;const n=nonce.value
 try{
  const raw=await bridge().ReadTerminal(id,n)
  if(raw&&alive&&n===nonce.value)term?.write(Uint8Array.from(atob(raw),s=>s.charCodeAt(0)))
 }catch(e){if(nonce.value===n){end();fail(e)}}finally{reading=false}
}
watch(()=>p.tab.Status,()=>{
 if(!online.value){end();watching.value=false}
 else if(p.tab.Watching)run('tmux')
},{immediate:true})
onMounted(()=>{timer=window.setInterval(()=>{read();ticks++;if(ticks%20===0)clock.value=Date.now();if(ticks%100===0&&watching.value&&!waiting.value&&online.value)run('tmux');if(ticks%100===0&&view.value==='日志'&&follow.value&&!waiting.value)run('logs')},50)})
onUnmounted(()=>{alive=false;clearInterval(timer);end()})
</script>
<template>
<div class="connectbar">
 <span class="tag" :class="{good:online}"><i class="dot" :class="online?'green':'gold'"/>{{tab.Status}}</span>
 <span class="sub ellipsis">{{host.User}}@{{host.Address}}</span><span class="tag">SSH</span>
 <span class="grow"/>
 <span v-if="!nonce" class="muted"><Shield/> 仅客户端只读</span>
 <button class="line" v-if="!online&&tab.Status==='已停止'" @click="emit('retry')"><RefreshCcw/>重新连接</button>
 <button class="line" v-if="online&&!nonce" :disabled="authenticating||waiting" @click="modal='admin'"><KeyRound/>{{authenticating?'验证中…':'临时授权'}}</button>
 <button v-if="nonce" class="danger" @click="end"><LockKeyhole/>结束管理 {{elapsed}}</button>
 <button class="danger" @click="emit('disconnect')"><Unplug/>{{tab.Next?'取消重连':'断开连接'}}</button>
</div>
<div class="subtabs"><button v-for="pane in panes" :key="pane" @click="change(pane)" :class="{active:view===pane}">{{pane}}</button></div>
<div v-if="!online" class="statusnote">{{tab.Message||'正在建立加密通道…'}} {{tab.Next?'· '+count(tab.Next)+' 秒后重试':''}} {{sample?'· 最后更新 '+date(sample.At):''}}</div>
<div v-if="online||sample" class="desktop" :class="{wide:view!=='概览'}">
 <div class="center">
  <template v-if="view==='概览'">
   <div class="cards">
    <section v-for="m in metrics" :key="m.key"><span>{{m.title}}</span><strong>{{m.num}}</strong><small class="ellipsis">{{m.sub}}</small>
     <Trend :mini="true" :values="data.slice(-35)" :fields="[m.key]"/></section>
   </div>
   <section class="performance">
    <div class="row">性能监控<span class="grow"/><small class="legend">● CPU</small><small style="color:#4ec6a3">● 内存</small>
     <select v-model.number="period" aria-label="时间范围"><option v-for="v in [1,5,15,60]" :value="v">{{v}} 分钟</option></select></div>
    <Trend :values="data" :fields="['CPU','Memory']"/>
    <div class="row"><small>{{data[0]?new Date(data[0].At).toLocaleTimeString():'采集中'}}</small><span class="grow"/><small>{{data.length}} 个采样点</small><span class="grow"/><small>{{sample?new Date(sample.At).toLocaleTimeString():''}}</small></div>
   </section>
  </template>
  <section class="remote" v-if="view==='文件'">
   <div class="bar"><button class="icon" title="上级目录" @click="up"><ArrowUp/></button><button @click="browse('/')">/</button>
    <div class="crumbs"><button v-for="(part,i) in crumbs" @click="browse('/'+crumbs.slice(0,i+1).join('/'))">{{part}} <ChevronRight/></button></div>
    <span class="grow"/><label><input type="checkbox" v-model="showHidden"> 隐藏项</label><button class="icon" @click="browse(list?.Path||'')"><RefreshCw/></button></div>
   <div class="bar"><input placeholder="在当前目录查找" v-model="filter"><span class="grow"/>{{waiting?'正在读取…':entries.length+' 项'}}{{list?.Truncated?' · 部分项已省略':''}}</div>
   <div class="scroll"><table><thead><tr><th>名称</th><th>大小</th><th>权限</th><th>修改时间</th></tr></thead>
   <tbody><tr v-for="entry in entries" :key="entry.Name" @dblclick="go(entry)">
    <td><button @click="go(entry)" :disabled="entry.Link||!online" :title="entry.Name"><Folder v-if="entry.Directory" color="#ebbe70"/><Link v-else-if="entry.Link"/><File v-else/>{{entry.Name}}</button></td>
    <td>{{entry.Directory?'—':bytes(entry.Bytes)}}</td><td>{{entry.Mode}}</td><td>{{date(entry.Modified)}}</td>
   </tr></tbody></table></div>
   <div class="preview" v-if="preview"><div class="bar">{{preview.Path}}<span class="grow"/><button @click="preview=undefined"><X/></button></div><pre>{{preview.Text}}</pre></div>
  </section>
  <section v-else class="output">
   <div class="bar"><SquareTerminal/>{{nonce?'交互终端 · '+host.Admin:label}}
    <span v-if="nonce" class="admin">实际账户权限 · {{host.Name}}</span>
    <span class="grow"/>
    <template v-if="view==='服务'||view==='日志'"><input v-model="filter" placeholder="筛选结果"><button v-if="view==='日志'" @click="follow=!follow">{{follow?'暂停':'每 5 秒刷新'}}</button><button @click="run(view==='服务'?'services':'logs')"><RefreshCw/></button></template>
    <button v-if="watching" @click="pause" :disabled="waiting">暂停跟随</button>
    <button @click="copy"><Copy/>复制</button><button @click="clear"><Trash2/>清屏</button>
    <button v-if="!nonce" @click="change(view==='概览'?'终端':'概览')"><Maximize v-if="view==='概览'"/><Minimize v-else/>{{view==='概览'?'展开':'概览'}}</button>
   </div>
   <div class="pty" v-if="nonce" ref="container" @paste.capture.prevent.stop @drop.capture.prevent.stop></div>
   <pre v-else-if="text||waiting">{{waiting&&!watching?'查询中…':filtered||'无匹配内容'}}</pre>
   <div v-else class="prompt"><p><b>{{host.User}}@{{host.Name}}</b>　只读会话</p>
    <p>使用预设查询查看主机状态。交互输入需要独立管理身份。</p>
    <button class="line" :disabled="!online" @click="run('health')"><HeartPulse/>运行系统巡检</button>
   </div>
  </section>
 </div>
 <div class="tools" v-if="view==='概览'">
  <h3>快捷工具</h3>
  <button v-for="(q,i) in commands.slice(0,6)" :key="q[0]" :disabled="!online||waiting" @click="run(q[0])">
   <span class="toolicon"><component :is="colors[i]"/></span><span class="grow">{{q[1]}}<small>{{q[2]}}</small></span><ArrowRight/>
  </button>
 </div>
</div>
<div class="backdrop" v-if="modal"><section class="dialog">
 <div class="dialoghead">临时管理授权<button class="icon" @click="modal=''"><X/></button></div>
 <div class="dialogbody">
  <div class="details">{{host.Name}} · {{host.Address}}:{{host.Port}}<small>{{host.Admin||'尚未设置管理账户'}}</small></div>
  <p v-if="!host.Admin">请在服务器选项中编辑档案，配置独立管理账户与密钥。日常只读账户不会自动提权。</p>
  <template v-else><p class="warn">即将开启可写终端。{{host.Admin==='root'?'当前为 root，具有系统最高权限。':''}}手动输入会直接在目标主机执行，无法自动撤销。</p>
  <p>验证后最长开放 10 分钟。切换主机、断开或锁定会关闭终端，已启动的任务可能继续运行。此终端使用直接 SSH，断线可能中断任务。</p></template>
  <div class="actions"><button @click="modal=''">取消</button><button class="danger" v-if="host.Admin" @click="open"><KeyRound/>验证并打开终端</button></div>
 </div>
</section></div>
</template>
