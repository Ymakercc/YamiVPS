<script setup lang="ts">
import {computed,onMounted,onBeforeUnmount,ref,nextTick,watch} from 'vue'
import {HeartPulse,Cpu,HardDrive,Wrench,FileText,RefreshCw,Shield,KeyRound,Unplug,Folder,File,ArrowUp,SquareTerminal,Maximize,Minimize,Trash2,RefreshCcw,Copy,LockKeyhole,ArrowRight,Link,ChevronRight,X,ArrowDown} from '@lucide/vue'
import {canManage,legacyRootNotice,bridge,commands,bytes,date,type Host,type Tab,type Listing,type Entry} from './types'
import Grip from './Grip.vue'
import ConsolePane from './ConsolePane.vue'
import type {Prefs,ViewCache} from './types'
import Trend from './Trend.vue'
import MemoryHealth from './MemoryHealth.vue'
import {MemoryStick} from '@lucide/vue'
import Approval from './Approval.vue'
import Resources from './Resources.vue'
import FileAction from './FileAction.vue'
import './management.css'
import type {Action,Shortcut,Transfer,Change} from './types'
const p=defineProps<{host:Host,tab:Tab,transfers:Transfer[],changes:Change[],settings:Prefs,cached?:ViewCache}>()
const emit=defineEmits<{error:[message:string],retry:[],disconnect:[],adjust:[key:keyof Prefs,n:number],persist:[],consumed:[id:string],remember:[id:string,cache:ViewCache]}>()
const id=p.host.ID,token=p.tab.Token
const view=ref('概览'),text=ref(''),label=ref('终端'),waiting=ref(false),period=ref(15),clock=ref(Date.now()),list=ref<Listing>(),filter=ref(''),preview=ref<Listing>(),showHidden=ref(false)
const modal=ref(''),nonce=ref(''),authenticating=ref(false),follow=ref(false)
if(p.cached){view.value=p.cached.view;label.value=p.cached.label;text.value=p.cached.text;list.value=p.cached.list;filter.value=p.cached.filter}
const colors=[HeartPulse,Cpu,HardDrive,Wrench,FileText,RefreshCw]
const online=computed(()=>p.tab.Status==='在线')
const data=computed(()=>(p.tab.Samples||[]).filter(x=>x.At>=clock.value-period.value*60000))
const sample=computed(()=>p.tab.Samples?.at(-1))
const count=(ms:number)=>Math.max(0,Math.ceil((ms-clock.value)/1000))
const elapsed=computed(()=>{const v=count(p.tab.Until);return String(Math.floor(v/60)).padStart(2,'0')+':'+String(v%60).padStart(2,'0')})
const panes=['概览','终端','文件','服务','Docker','日志','内存诊断']
const request=ref<Action>(),draft=ref<Action>(),initial=ref<Shortcut>(),resources=ref<InstanceType<typeof Resources>>()
const editError=ref(''),privateView=ref(false),readTarget=ref<string>()
async function reloadOriginal(){
 const file=draft.value
 if(!file||file.Action!=='edit'||waiting.value)return
 waiting.value=true
 try{
  const result:Listing=await bridge().ReviewFiles(id,token,file.Target.split('/').pop())
  if(!alive||draft.value!==file||result.Path!==file.Target)return
  preview.value=result
  editError.value='已读取最新原稿，草稿已保留。请重新检查差异。'
 }catch(e){editError.value=String(e)}finally{waiting.value=false}
}
async function readWork(){
 const name=readTarget.value
 if(name===undefined||waiting.value)return
 waiting.value=true;readTarget.value=undefined
 try{
  const result=await bridge().ReviewFiles(id,token,name)
  if(!alive)return
  privateView.value=true
  if(name)preview.value=result
  else{preview.value=undefined;list.value=result;filter.value=''}
 }catch(e){fail(e)}finally{waiting.value=false}
}
const download=ref<Entry>(),downloading=ref(false),instance=ref(0),notice=ref('')
const taskListOpen=ref(false),forget=ref('')
const tasks=computed(()=>p.transfers.filter(t=>t.Host===id))
const backup=computed(()=>p.changes.find(r=>r.Host===id&&r.Target===preview.value?.Path&&r.WrittenRevision&&r.WrittenRevision===preview.value?.Revision&&r.Status==='已核实'))
function resume(task:Transfer){
 taskListOpen.value=false;forget.value=''
 request.value={Kind:'file',Action:task.Upload?'resumeUpload':'resumeDownload',Ref:task.ID,Target:task.Name}
}
async function removeTask(task:Transfer){
 if(forget.value!==task.ID){forget.value=task.ID;return}
 try{await bridge().ForgetTransfer(id,token,task.ID);notice.value='记录已移除，临时文件仍保留在原目录。'}
 catch(e){notice.value=String(e)}
 finally{forget.value='';taskListOpen.value=false}
}
const writable=computed(()=>privateView.value&&canManage(p.host)&&list.value?.Path==='/home/'+p.host.Admin+'/YamiVPS')
function edit(action:string,entry?:Entry){
 if(!list.value)return
 editError.value=''
 const Target=entry?pathOf(entry):action==='edit'?preview.value!.Path:list.value.Path
 const Name=action==='edit'?'副本-'+Target.split('/').pop():action==='rename'?entry?.Name:''
 const r={Kind:'file',Action:action,Target,Name}
 if(action==='restore'||action==='trash')request.value=r
 else draft.value=r
}
function pathOf(x:Entry){return (list.value?.Path==='/'?'':list.value?.Path)+'/'+x.Name}
function complete(done:boolean,msg:string){
 request.value=undefined
 if(done){draft.value=undefined;if(view.value==='文件'){if(privateView.value){list.value=undefined;preview.value=undefined;privateView.value=false}else browse(list.value?.Path||'')}else resources.value?.reload()}
 if(msg){notice.value=msg;if(!done&&draft.value)editError.value=msg}
}
async function transfer(){
 const x=download.value
 if(!x||downloading.value)return
 downloading.value=true
 try{await bridge().Download(id,token,pathOf(x),x.Bytes,x.Modified);notice.value='下载完成，已核对文件摘要'}
 catch(e){notice.value=String(e)}
 finally{downloading.value=false;download.value=undefined}
}
function jump(q:Shortcut){
 if(q.Host!==id||nonce.value||!online.value||waiting.value||request.value||draft.value)return
 pause();initial.value={...q};view.value='日志';instance.value++
}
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
let alive=true,timer=0,ticks=0
function fail(e:unknown){if(alive)emit('error',String(e))}
const watching=ref(false)
function pause(){
 if(watching.value){watching.value=false;void bridge().PauseView(id,token)}
}
async function run(key:string){
 if(!online.value||waiting.value)return
 if(nonce.value){emit('error','请先结束临时管理，再运行只读查询');return}
 if(draft.value||request.value||download.value)return
 if(key==='memory-health'){change('内存诊断');return}
 if(key!=='tmux')pause()
 if(key!=='logs')follow.value=false
 waiting.value=true;label.value=commands.find(q=>q[0]===key)?.[1]||'查询'
 if(view.value!=='概览')view.value='终端'
 if(!watching.value)text.value=''
 try{const result=await bridge().Query(id,token,key);if(alive){watching.value=key==='tmux';text.value=result||'查询完成，无输出'}}catch(e){watching.value=false;text.value='';fail(e)}finally{waiting.value=false}
}
defineExpose({run,jump,leaveTerminal:end,hasPending:()=>!!(draft.value||request.value||download.value||nonce.value||authenticating.value)})
function change(pane:string){
 if(nonce.value&&pane!=='终端'){emit('error','切换前请先结束临时管理');return}
 if(waiting.value||authenticating.value||pane==='内存诊断'&&(!online.value||view.value===pane))return
 if(['文件','服务','Docker','日志','内存诊断'].includes(pane))pause()
 initial.value=undefined;instance.value++;notice.value=''
 view.value=pane;filter.value='';preview.value=undefined;follow.value=false
 if(pane==='文件'&&!list.value)browse('')

}
async function browse(path:string,file=false){
 if(waiting.value||!online.value)return
 waiting.value=true
 try{
  const out:Listing=await bridge().Browse(id,token,path,file)
  if(!alive)return
  privateView.value=false
  if(file)preview.value=out
  else{list.value=out;filter.value='';preview.value=undefined}
 }catch(e){fail(e)}finally{waiting.value=false}
}
function go(entry:Entry){if(entry.Link)return;if(privateView.value){if(!entry.Directory)readTarget.value=entry.Name;else notice.value='仅允许管理目录顶层的普通文件';return}const path=(list.value?.Path==='/'?'':list.value?.Path)+'/'+entry.Name;browse(path,!entry.Directory)}
function up(){browse('/'+crumbs.value.slice(0,-1).join('/'))}
const secondary=ref(''),focus=ref(0)
const firstPane=ref<InstanceType<typeof ConsolePane>>(),secondPane=ref<InstanceType<typeof ConsolePane>>()
const focused=computed(()=>focus.value===1?secondPane.value:firstPane.value)
function clear(){text.value='';focused.value?.clear()}
async function copy(){
 const value=focused.value?.selection()||(!nonce.value?filtered.value:'')
 if(value&&!await (window as any).runtime.ClipboardSetText(value))emit('error','复制失败')
}
let paneGeneration=0
function endSplit(){
 secondPane.value?.stop()
 const n=secondary.value;secondary.value='';focus.value=0
 if(n)void bridge().EndTerminal(id,n)
 firstPane.value?.focus()
}
function end(){
 paneGeneration++
 firstPane.value?.stop()
 secondPane.value?.stop()
 const n=nonce.value;nonce.value='';secondary.value='';focus.value=0;modal.value=''
 if(n)void bridge().EndTerminal(id,n)
}
async function open(){
 if(!canManage(p.host))return
 const generation=paneGeneration,parent=nonce.value,split=modal.value==='split'
 if(split&&!parent)return
 pause();modal.value='';authenticating.value=true
 try{
  const n=split?await bridge().SplitTerminal(id,token,parent,60,24):await bridge().OpenTerminal(id,token,90,25)
  if(!alive||generation!==paneGeneration||!online.value||nonce.value!==parent){void bridge().EndTerminal(id,n);return}
  if(split){secondary.value=n;focus.value=1}
  else{nonce.value=n;view.value='终端';text.value=''}
 }catch(e){fail(e)}finally{authenticating.value=false}
}
watch(()=>p.tab.Status,()=>{
 if(!online.value){end();watching.value=false}
 else if(!p.tab.Recovery?.Cause && p.tab.Watching)run('tmux')
},{immediate:true})
onMounted(()=>{emit('consumed',id);timer=window.setInterval(()=>{ticks++;if(ticks%20===0)clock.value=Date.now();if(ticks%100===0&&watching.value&&!waiting.value&&online.value)run('tmux');if(ticks%100===0&&view.value==='日志'&&follow.value&&!waiting.value)run('logs')},50)})
onBeforeUnmount(()=>{
 if(!nonce.value&&!privateView.value&&!draft.value&&!waiting.value&&!request.value&&!watching.value&&['概览','终端','文件'].includes(view.value)){
 emit('remember',id,{view:view.value,label:label.value,text:text.value,list:list.value,filter:filter.value})
 }
 alive=false;clearInterval(timer);end()
})
</script>
<template>
<div class="connectbar">
 <span class="tag" :class="{good:online}"><i class="dot" :class="online?'green':'gold'"/>{{tab.Status}}</span>
 <span class="sub ellipsis">{{host.User}}@{{host.Address}}</span><span class="tag" :title="host.SOCKS?'本机代理 127.0.0.1:'+host.ProxyPort:'直连'">{{host.SOCKS?'SSH · SOCKS5':'SSH'}}</span>
 <span class="grow"/>
 <span v-if="!nonce" class="muted"><Shield/> 仅客户端只读</span>
 <button class="line" v-if="!online&&tab.Status==='已停止'" @click="emit('retry')"><RefreshCcw/>重新连接</button>
 <span v-if="host.Admin==='root'" class="warn ellipsis" :title="legacyRootNotice">root 管理已停用，请更换账户</span>
 <button class="line" v-else-if="online&&!nonce" :disabled="authenticating||waiting" @click="modal='admin'"><KeyRound/>{{authenticating?'验证中…':'临时授权'}}</button>
 <button v-if="nonce" class="danger" @click="end"><LockKeyhole/>结束管理 {{elapsed}}</button>
 <button class="danger" @click="emit('disconnect')"><Unplug/>{{tab.Next?'取消重连':'断开连接'}}</button>
</div>
<div class="subtabs"><button v-for="pane in panes" :key="pane" @click="change(pane)" :disabled="pane==='内存诊断'&&(!online||waiting||authenticating||!!nonce)" :class="{active:view===pane}">{{pane}}</button></div>
<div v-if="!online" class="statusnote recovery-note">
 <strong v-if="tab.Next || tab.Status==='重连中'">{{tab.SlowRetry?'低频重试':'快速重试'}}<template v-if="tab.RetryNumber"> {{tab.RetryNumber}} / {{tab.RetryLimit}}</template> · {{tab.Next&&count(tab.Next)>0?count(tab.Next)+' 秒后重试':'正在重连'}}</strong>
 <span>{{tab.Message||'正在建立加密通道…'}}</span>
 <span v-if="sample">最后更新 {{date(sample.At)}}</span>
</div>
<div class="notice" v-if="notice">{{notice}}<button @click="notice=''"><X/></button></div>
<div v-if="online||sample" class="desktop" :style="{'--tools':settings.Tools+'px','--term':settings.Font+'px'}" :class="{wide:view!=='概览'}">
 <div class="center">
  <template v-if="view==='概览'">
   <div class="cards">
    <section v-for="m in metrics" :key="m.key"><span>{{m.title}}</span><button v-if="m.key==='Memory'" class="memOpen" aria-label="内存健康诊断" title="查看内存健康诊断" :disabled="!online||waiting||authenticating" @click="run('memory-health')"><ArrowRight/></button><strong>{{m.num}}</strong><small class="ellipsis">{{m.sub}}</small>
     <Trend :mini="true" :values="data.slice(-35)" :fields="[m.key]"/></section>
   </div>
   <section class="performance" :style="{'--graph':settings.Graph+'px'}">
    <div class="row">性能监控<span class="grow"/><small class="legend">● CPU</small><small style="color:#4ec6a3">● 内存</small>
     <select v-model.number="period" aria-label="时间范围"><option v-for="v in [1,5,15,60]" :value="v">{{v}} 分钟</option></select></div>
    <Trend :values="data" :fields="['CPU','Memory']"/>
    <div class="row"><small>{{data[0]?new Date(data[0].At).toLocaleTimeString():'采集中'}}</small><span class="grow"/><small>{{data.length}} 个采样点</small><span class="grow"/><small>{{sample?new Date(sample.At).toLocaleTimeString():''}}</small></div>
   </section>
   <Grip row label="调整监控高度" :min="45" :max="230" :value="settings.Graph" @move="emit('adjust','Graph',$event)" @save="emit('persist')"/>
  </template>
  <MemoryHealth v-if="view==='内存诊断'&&online" :id="id" :token="token"/>
  <div v-else-if="view==='内存诊断'" class="muted">连接已断开，诊断结果已清除。</div>
  <Resources v-else-if="online&&['服务','Docker','日志'].includes(view)" :key="instance" ref="resources" :host="host" :tab="tab" :pane="view" :initial="initial" @ask="v=>request=v" @error="m=>notice=m"/>
  <section class="remote" v-else-if="view==='文件'">
   <div class="bar"><button v-if="canManage(host)" @click="readTarget=''" :disabled="!online||waiting"><KeyRound/>管理目录</button>
   <template v-if="privateView"><span class="ellipsis">{{host.Admin}} · {{list?.Path}}</span><button @click="browse('')">返回日常目录</button></template>
   <template v-else><button class="icon" title="上级目录" @click="up"><ArrowUp/></button><button @click="browse('/')">/</button>
    <div class="crumbs"><button v-for="(part,i) in crumbs" @click="browse('/'+crumbs.slice(0,i+1).join('/'))">{{part}} <ChevronRight/></button></div>
    </template><span class="grow"/><label><input type="checkbox" v-model="showHidden"> 隐藏项</label><button class="icon" @click="privateView?readTarget='':browse(list?.Path||'')"><RefreshCw/></button></div>
   <div class="bar"><input placeholder="在当前目录查找" v-model="filter"><button class="transfers" @click="taskListOpen=true;forget=''" :disabled="waiting||downloading||!online"><RefreshCcw/>传输任务 ({{tasks.length}})</button><button @click="edit('upload')" :disabled="!writable||waiting||!online" class="line"><ArrowUp/>上传</button><button :disabled="!writable||waiting||!online" @click="edit('new')"><FileText/>新建文本</button><small class="ellipsis" v-if="!writable">{{canManage(host)?'点击管理目录进入 /home/'+host.Admin+'/YamiVPS':'需独立非 root 管理账户'}}</small><span class="grow"/>{{waiting?'正在读取…':entries.length+' 项'}}{{list?.Truncated?' · 部分项已省略':''}}</div>
   <div class="scroll"><table><thead><tr><th>名称</th><th>大小</th><th>权限</th><th>修改时间</th><th>操作</th></tr></thead>
   <tbody><tr v-for="entry in entries" :key="entry.Name" @dblclick="go(entry)">
    <td><button @click="go(entry)" :disabled="entry.Link||!online" :title="entry.Name"><Folder v-if="entry.Directory" color="#ebbe70"/><Link v-else-if="entry.Link"/><File v-else/>{{entry.Name}}</button></td>
    <td>{{entry.Directory?'—':bytes(entry.Bytes)}}</td><td>{{entry.Mode}}</td><td>{{date(entry.Modified)}}</td>
    <td @dblclick.stop><div class="file-tools" v-if="!entry.Directory&&!entry.Link&&online&&!waiting">
     <button v-if="entry.Name.startsWith('.yv-trash-')&&writable" @click="edit('restore',entry)">恢复</button>
     <template v-else><button v-if="!privateView" @click="download=entry">下载</button><template v-if="writable&&!entry.Name.startsWith('.')"><button @click="edit('rename',entry)">改名</button><button @click="edit('trash',entry)">回收</button></template></template>
    </div></td>
   </tr></tbody></table></div>
   <div class="preview" v-if="preview"><div class="bar">{{preview.Path}}<span class="grow"/><button v-if="writable" @click="edit('edit')">编辑与对比</button><button @click="preview=undefined"><X/></button></div><pre>{{preview.Text}}</pre></div>
  </section>
  <section v-else class="output">
   <div class="bar"><SquareTerminal/>{{nonce?'交互终端 · '+host.Admin:label}}
    <span v-if="nonce" class="admin">实际账户权限 · {{host.Name}}</span>
    <span class="grow"/>
    <template v-if="view==='服务'||view==='日志'"><input v-model="filter" placeholder="筛选结果"><button v-if="view==='日志'" @click="follow=!follow">{{follow?'暂停':'每 5 秒刷新'}}</button><button @click="run(view==='服务'?'services':'logs')"><RefreshCw/></button></template>
    <button v-if="watching" @click="pause" :disabled="waiting">暂停跟随</button>
    <button v-if="nonce&&!secondary" @click="modal='split'" :disabled="authenticating"><SquareTerminal/>分屏</button>
    <button v-if="secondary" @click="endSplit"><X/>关闭右侧</button>
    <button @click="copy"><Copy/>复制</button><button @click="clear"><Trash2/>清屏</button>
    <button v-if="!nonce" @click="change(view==='概览'?'终端':'概览')"><Maximize v-if="view==='概览'"/><Minimize v-else/>{{view==='概览'?'展开':'概览'}}</button>
   </div>
   <div v-if="nonce" class="consoles" :class="{pair:secondary}" :style="{'--split':settings.Split+'%'}">
    <ConsolePane ref="firstPane" :class="{chosen:focus===0}" :id="id" :nonce="nonce" :settings="settings" @active="focus=0" @failed="end();fail($event)"/>
    <template v-if="secondary">
     <Grip percent label="调整分屏比例" :min="25" :max="75" :value="settings.Split" @move="emit('adjust','Split',$event)" @save="emit('persist')"/>
     <ConsolePane ref="secondPane" :class="{chosen:focus===1}" :id="id" :nonce="secondary" :settings="settings" @active="focus=1" @failed="endSplit();fail($event)"/>
    </template>
   </div>
   <pre v-else-if="text||waiting">{{waiting&&!watching?'查询中…':filtered||'无匹配内容'}}</pre>
   <div v-else class="prompt"><p><b>{{host.User}}@{{host.Name}}</b>　只读会话</p>
    <p>使用预设查询查看主机状态。交互输入需要独立管理身份。</p>
    <button class="line" :disabled="!online" @click="run('health')"><HeartPulse/>运行系统巡检</button>
   </div>
  </section>
 </div>
 <Grip v-if="view==='概览'" class="toolGrip" reverse label="调整快捷工具宽度" :min="190" :max="320" :value="settings.Tools" @move="emit('adjust','Tools',$event)" @save="emit('persist')"/>
 <div class="tools" v-if="view==='概览'">
  <h3>快捷工具</h3>
  <button :disabled="!online||waiting||authenticating" @click="run('memory-health')"><span class="toolicon"><MemoryStick/></span><span class="grow">内存健康诊断<small>Swap、内存压力与 OOM</small></span><ArrowRight/></button>
  <button v-for="(q,i) in commands.slice(0,6)" :key="q[0]" :disabled="!online||waiting" @click="run(q[0])">
   <span class="toolicon"><component :is="colors[i]"/></span><span class="grow">{{q[1]}}<small>{{q[2]}}</small></span><ArrowRight/>
  </button>
 </div>
</div>
<div class="backdrop" v-if="readTarget!==undefined"><section class="dialog"><div class="dialoghead">单次读取管理目录</div><div class="dialogbody">
<div class="target-card">{{host.Name}} · {{host.Admin}}@{{host.Address}}:{{host.Port}}</div>
<code>/home/{{host.Admin}}/YamiVPS/{{readTarget}}</code>
<p>仅列出该目录或预览指定文本。每次读取均需 Windows Hello，文件变更需再次验证并确认。目录须已存在，客户端不会创建或修改权限。</p>
<div class="actions"><button @click="readTarget=undefined">取消</button><button class="primary" @click="readWork">验证并读取</button></div></div></section></div>
<div class="backdrop" v-if="taskListOpen" @keydown.esc.stop="taskListOpen=false"><section class="dialog transfer-list" role="dialog" aria-label="传输任务">
<div class="dialoghead"><span>传输任务 · {{host.Name}}</span><button class="icon" aria-label="关闭任务" @click="taskListOpen=false"><X/></button></div>
<div class="dialogbody"><p v-if="!tasks.length">当前服务器没有待续传的任务。</p>
<p v-else>续传前会核对源文件、已传部分和目标位置。若上次结果未知，请先检查目标是否已生成。</p>
<div class="task" v-for="t in tasks" :key="t.ID">
<ArrowUp v-if="t.Upload"/><ArrowDown v-else/>
<div class="grow ellipsis" :title="t.Name">{{t.Name}}<small>{{t.Upload?'上传':'下载'}} · {{bytes(t.Size)}} · {{date(t.At)}}</small></div>
<template v-if="forget===t.ID"><button @click="forget=''">取消</button><button class="danger" @click="removeTask(t)">确认移除记录</button></template>
<template v-else><button @click="removeTask(t)">移除记录</button><button class="primary" :disabled="t.Upload&&!canManage(host)" @click="resume(t)">续传</button></template>
</div><p v-if="forget" class="warn">移除后无法继续此任务。已传的临时文件仍保留，需自行检查和清理。</p></div>
</section></div>
<FileAction v-if="draft" :reading="waiting" @reload="reloadOriginal" :backup="backup" :host="host" :initial="draft" :source="preview" :error="editError" @ask="v=>request=v" @close="draft=undefined"/>
<Approval v-if="request" :host="host" :tab="tab" :request="request" @closed="complete"/>
<div class="backdrop" v-if="download"><section class="dialog">
 <div class="dialoghead">下载文件</div>
 <div class="dialogbody"><p>{{host.Name}} · {{bytes(download.Bytes)}}</p><code>{{pathOf(download)}}</code>
 <p>{{downloading?(tab.Progress||'正在准备传输…'):'请选择新的本地路径。保留同名原件，文件仅在摘要核对通过后发布。'}}</p>
 <div class="actions"><button @click="downloading?bridge().CancelAction(id,token):download=undefined">取消</button><button class="primary" @click="transfer" :disabled="downloading">选择保存位置</button></div>
 </div></section></div>
<div class="backdrop" v-if="modal"><section class="dialog">
 <div class="dialoghead">{{modal==='split'?'独立分屏授权':'临时管理授权'}}<button class="icon" @click="modal=''"><X/></button></div>
 <div class="dialogbody">
  <div class="details">{{host.Name}} · {{host.Address}}:{{host.Port}}<small>{{host.Admin||'尚未设置管理账户'}}</small></div>
  <p v-if="host.Admin==='root'" class="warn">{{legacyRootNotice}}</p>
  <p v-else-if="!host.Admin">请在服务器选项中编辑档案，配置独立管理账户与密钥。日常只读账户不会自动提权。</p>
  <template v-else><p class="warn">即将开启可写终端。手动输入会直接在目标主机执行，无法自动撤销。</p>
  <p v-if="modal==='split'">右侧将单独连接同一主机，不转发左侧输入。两个终端一起到期，剩余 {{elapsed}}。</p><p v-else>验证后最长开放 10 分钟。切换主机、断开或锁定会关闭终端，已启动的任务可能继续运行。SSH 断线可能中断任务。</p></template>
  <div class="actions"><button @click="modal=''">取消</button><button class="danger" v-if="canManage(host)" @click="open"><KeyRound/>{{modal==='split'?'验证并分屏':'验证并打开终端'}}</button></div>
 </div>
</section></div>
</template>
