<script setup lang="ts">
import {computed,ref,onMounted,onBeforeUnmount,nextTick} from 'vue'
import {Copy as CopyIcon,FolderInput,FolderUp,Link2,PenLine,Archive,ArchiveRestore,ArrowUp,ChevronRight,File,Folder,FolderPlus,FolderOpen,House,RefreshCw,Search,Upload,Download,RotateCcw,Square,LockKeyhole,History,FileText} from '@lucide/vue'
type Row={Restriction?:string,Sensitive?:boolean,Name:string,Directory:boolean,Link:boolean,Mode:string,Bytes:number,Modified:number}
type Listing={Path:string,Rows:Row[]|null,Truncated:boolean}
type Stored={RecoveryID:string,Name:string,Slot:string,Size:number,At:number}
type Copy={Slot:string,Size:number,At:number}
type Review={Locked?:string,Copies?:Copy[]|null,Real?:string,Folder?:boolean,Files?:number,Overwrites?:number,Names?:string[]|null,Binary?:boolean,Destination?:string,RecoveryID?:string,Truncated?:boolean,Skipped?:number,Quarantine?:string,Trash?:Stored[],Ticket:string,Op:string,Path:string,Old:string,New:string,Version:string,Hash:string,Size:number,Offset:number,Until:number,Verify:boolean,Confirm?:boolean}
type Receipt={Detail?:string,RecoveryID?:string,ID:string,Op:string,At:number,State:string}
type Ops=Arrange|'copies'|'resolve'|'folder'|'batch'|'quarantine'|'restore'|'mkdir'|'preview'|'upload'|'resume'|'replace'|'rollback'|'download'
const titles={copy:"复制文件",move:"移动文件",rename:"重命名文件",quarantine:'移入隔离区',restore:'恢复至原位置',mkdir:'新建目录',preview:'文本预览',upload:'上传文件',folder:'上传文件夹',batch:'上传多个文件',copies:'历史版本',resolve:'查看实际位置',resume:'继续上传',replace:'备份并替换',rollback:'恢复历史版本',download:'下载副本'}
const props=defineProps<{relaxed?:boolean,principal:string,host:string,token:string,admin?:boolean,remote?:boolean}>()
const api=()=>(window as any).go.main.FileDesk
const args=()=>[props.host,props.token]
const active=ref<Row>(),listing=ref<Listing>(),home=ref(''),query=ref(''),view=ref<Review>(),plan=ref<Review>()
const stored=ref<Stored[]>([]),skipped=ref(0),incomplete=ref(false)
const mode=ref<'bin'|'browse'|'copies'|'mkdir'|'history'|'edit'>('browse')
const draft=ref(''),name=ref(''),error=ref(''),notice=ref(''),doing=ref(''),now=ref(Date.now()),records=ref<Receipt[]>([])
const folderInput=ref<HTMLInputElement>(),editor=ref<HTMLTextAreaElement>(),heading=ref<HTMLElement>()
let serial=0,disposed=false
const timer=window.setInterval(()=>{now.value=Date.now();void poll()},500)
const path=computed(()=>listing.value?.Path??'')
const crumbs=computed(()=>path.value.split('/').filter(Boolean))
const rows=computed(()=>(listing.value?.Rows??[]).filter(r=>r.Name.toLowerCase().includes(query.value.toLowerCase())).sort((a,b)=>Number(!!b.Directory)-Number(!!a.Directory)||a.Name.localeCompare(b.Name,'zh-CN')))
const directories=computed(()=>rows.value.filter(r=>r.Directory&&!r.Link))
const known=ref<string[]>([])
const tree=computed(()=>[...new Set([home.value,...crumbs.value.map((_,i)=>'/'+crumbs.value.slice(0,i+1).join('/')),...known.value])].filter(Boolean).sort())
const safeName=computed(()=>!!name.value&&name.value===name.value.trim()&&!['.','..'].includes(name.value)&&(mode.value==='mkdir'||!name.value.startsWith('.'))&&!/[\/\\\u0000-\u001f]/.test(name.value))
// The private folder has its own tools: quarantine, copy, move and rename.
const zoned=computed(()=>!!home.value&&home.value!=='/'&&(path.value+'/').startsWith(home.value+'/YamiVPS/'))
const inHome=computed(()=>!!home.value&&(path.value===home.value||path.value.startsWith(home.value+'/')))
const writeBlock=computed(()=>props.remote?'临时远程查看仅限只读':!path.value?'请先进入目录':'')
const scope=computed(()=>props.remote?'远程只读':zoned.value?'私有目录':props.admin?'管理员权限':'当前账户权限')
const textLimit=computed(()=>props.remote?65536:1048576)
const tooLong=computed(()=>(active.value?.Bytes??0)>textLimit.value?'文本预览上限为 '+(props.remote?'64 KiB':'1 MiB'):'')
const restriction=computed(()=>active.value?.Restriction||(!props.remote?'':props.admin?'临时远程管理员仅显示文件属性。':!inHome.value?'家目录外仅浏览目录和属性。':''))
const previewBlock=computed(()=>restriction.value||tooLong.value)
const downloadBlock=computed(()=>restriction.value||(props.remote?'临时远程查看不允许下载':(active.value?.Bytes??0)>1073741824?'下载上限为 1 GiB':''))
const risk=computed(()=>plan.value?.Op==='quarantine'||plan.value?.Op==='restore')
const hiddenBlock=computed(()=>active.value?.Sensitive?'隐藏或敏感文件不支持整理':'')
const moveBlock=computed(()=>restriction.value||hiddenBlock.value||(!zoned.value?'仅可移入私有目录内的文件':(active.value?.Bytes??0)>16777216?'文件超过 16 MiB':''))
type Arrange='copy'|'move'|'rename'
const arrange=ref<Arrange>(),destination=ref(''),choices=ref<Row[]>([]),progress=ref(-1)
const privateRoot=computed(()=>home.value+'/YamiVPS')
const pairBlock=computed(()=>restriction.value||hiddenBlock.value||(props.remote||!zoned.value?'仅限本机私有目录':(active.value?.Bytes??0)>1073741824?'单个文件上限为 1 GiB':''))
const target=computed(()=>destination.value+'/'+name.value)
const conflict=computed(()=>target.value===pathFor(active.value?.Name||'')?'请选择不同的名称或目录':choices.value.some(r=>r.Name===name.value)?'目标已存在，请更换名称或目录':'')
// Balanced mode keeps one page: the differences before a text file is replaced.
const direct=computed(()=>!!props.relaxed&&!!plan.value&&!['replace','rollback'].includes(plan.value.Op))
const protectedPlan=computed(()=>risk.value||!!plan.value?.Destination||(plan.value?.Size??0)>16777216&&['upload','resume','download'].includes(plan.value?.Op??''))
function startArrange(op:Arrange){
 if(!active.value||pairBlock.value||!canLeave())return
 arrange.value=op;destination.value=path.value;choices.value=listing.value?.Rows??[]
 const file=active.value.Name, i=file.lastIndexOf('.')
 name.value=op!=='copy'?file:i>0?file.slice(0,i)+' - 副本'+file.slice(i):file+' - 副本'
 error.value='';notice.value=''
 void nextTick(()=>{folderInput.value?.focus();folderInput.value?.select()})
}
function browseTarget(next:string){
 if(!arrange.value||arrange.value==='rename'||plan.value||!(next+'/').startsWith(privateRoot.value+'/'))return
 void run('读取目标目录',async c=>{
  const data=await (window as any).go.main.Management.Read(...args(),'files',next)
  if(!c())return
  if(data?.Files?.Path!==next)throw Error('未能核对目标目录，请刷新。')
  destination.value=next;choices.value=data.Files.Rows??[]
 })
}
function previewPair(){
 if(!arrange.value||!safeName.value||conflict.value||pairBlock.value)return
 propose(arrange.value)
}
let polling=false
async function poll(){
 const p=plan.value
 if(polling||!doing.value||!p||p.Size<=16777216||!['upload','resume','download','batch'].includes(p.Op))return
 polling=true
 try{const n=await api().Progress(...args());if(!disposed&&plan.value===p&&n>=0)progress.value=Math.min(n,p.Size)}
 catch{/* Progress is advisory. Only Apply can certify a result. */}
 finally{polling=false}
}
const canEdit=computed(()=>!props.remote&&!!view.value&&!view.value.Locked)
const pathFor=(s:string)=>path.value.replace(/\/$/,'')+'/'+s
const size=(n:number)=>n<1024?n+' B':n<1048576?(n/1024).toFixed(1)+' KiB':(n/1048576).toFixed(1)+' MiB'
const seconds=computed(()=>Math.max(0,Math.ceil(((plan.value?.Until??0)-now.value)/1000)))
const dirty=computed(()=>mode.value==='edit'&&fileText.value!==view.value?.Old)
const fileText=computed(()=>draft.value.replace(/\r?\n/g,view.value?.Old.includes('\r\n')?'\r\n':'\n'))
const bytes=computed(()=>new TextEncoder().encode(fileText.value).length)
const diff=computed(()=>{
 const a=(plan.value?.Old||'').split('\n'),b=(plan.value?.New||'').split('\n')
 let start=0,end=0
 while(start<a.length&&start<b.length&&a[start]===b[start])start++
 while(end<a.length-start&&end<b.length-start&&a[a.length-1-end]===b[b.length-1-end])end++
 return {line:start+1,previous:a.slice(start,a.length-end).join('\n'),next:b.slice(start,b.length-end).join('\n')}
})
function canLeave(){
 if(doing.value){error.value='请等待当前操作结束，或先取消。';return false}
 if(dirty.value||plan.value||arrange.value){error.value='请先返回并放弃修改，或完成当前确认。';return false}
 return true
}
function clearDetails(){
 arrange.value=undefined;choices.value=[];progress.value=-1;mode.value='browse';stored.value=[];draft.value='';name.value='';active.value=undefined;view.value=undefined;plan.value=undefined;records.value=[]
}
function run(label:string,fn:(current:()=>boolean)=>Promise<void>){
 if(doing.value||disposed)return
 const n=++serial
 const current=()=>!disposed&&serial===n
 doing.value=label;error.value='';notice.value=''
 return fn(current).catch(e=>{if(current())error.value=String(e).replace(/^Error:\s*/,'')})
 .finally(()=>{if(current())doing.value=''})
}
async function list(current:()=>boolean,dest:string){
 const data=await (window as any).go.main.Management.Read(...args(),'files',dest)
 if(!current())return
 if(!data?.Files)throw Error('未获得目录信息')
 clearDetails();listing.value=data.Files;query.value=''
 if(!dest)home.value=data.Files.Path
 known.value=[...new Set([...known.value,data.Files.Path])].slice(-24)
}
function go(dest=''){
 if(!canLeave())return
 clearDetails()
 return run('正在读取目录',c=>list(c,dest))
}
function refresh(){return go(path.value)}
function select(row:Row){
 if(!canLeave())return
 if(row.Directory&&!row.Link){void go(pathFor(row.Name));return}
 clearDetails();active.value=row;error.value='';notice.value=''
}
function startFolder(){
 if(!canLeave())return
 clearDetails();mode.value='mkdir';error.value='';void nextTick(()=>folderInput.value?.focus())
}
function edit(){mode.value='edit';draft.value=view.value?.Old??'';void nextTick(()=>editor.value?.focus())}
async function stop(){
 if(!doing.value&&!plan.value)return
 ++serial;doing.value='正在取消'
 try{await api().Cancel(...args());notice.value='已请求停止。若已提交，请核对操作记录及目标，勿重复操作。'}
 catch{error.value='无法确认取消结果，请重新核对。'}
 finally{doing.value='';plan.value=undefined}
}
function history(){
 if(!canLeave())return
 clearDetails();mode.value='history'
 void run('读取记录',async c=>{const v=await api().Recent(...args());if(c())records.value=v??[]})
}
function showBin(){
 if(!canLeave()||!zoned.value||props.remote)return
 clearDetails()
 void run('正在核对隔离区',async c=>{
  const reply:Review=await api().Propose(...args(),{Op:'bin',Path:path.value})
  if(c()){stored.value=reply.Trash??[];skipped.value=reply.Skipped??0;incomplete.value=!!reply.Truncated;mode.value='bin'}
 })
}
function showCopies(){
 if(!active.value||restriction.value||props.remote||!canLeave())return
 void run('正在读取历史版本',async c=>{
  const v:Review=await api().Propose(...args(),{Op:'copies',Path:pathFor(active.value!.Name)})
  if(c()){view.value=v;mode.value='copies'}
 })
}
function follow(){
 if(!active.value?.Link||props.remote||!canLeave())return
 void run('正在查看实际位置',async c=>{
  const v:Review=await api().Propose(...args(),{Op:'resolve',Path:pathFor(active.value!.Name)})
  if(c())view.value=v
 })
}
// The person saw the real path and chose to open it.
function openReal(){
 const real=view.value?.Real
 if(!real)return
 if(view.value?.Folder){void go(real);return}
 const cut=real.lastIndexOf('/'),leaf=real.slice(cut+1)
 void Promise.resolve(go(real.slice(0,cut)||'/')).then(()=>{const row=rows.value.find(r=>r.Name===leaf);if(row&&!error.value)select(row)})
}
function propose(op:Ops,item?:Stored,copy?:Copy){
 if(op==='quarantine'&&(!active.value||moveBlock.value)||op==='restore'&&(!item||!stored.value.includes(item)))return
 if(arrange.value&&op!==arrange.value||plan.value||doing.value||props.remote&&op!=='preview'||op==='preview'&&previewBlock.value||op==='download'&&downloadBlock.value)return
 const isEdit=op==='replace'||op==='rollback'
 const dest=item?pathFor(item.Name):op==='mkdir'?pathFor(name.value):op==='upload'||op==='folder'||op==='resume'?path.value:pathFor(active.value?.Name||'')
 void run('正在核对目标',async c=>{
  const v:Review=await api().Propose(...args(),{Op:op,Slot:copy?.Slot??item?.Slot??'',Path:dest,Destination:arrange.value?target.value:'',Text:op==='replace'?fileText.value:'',Version:isEdit?view.value?.Version??'':''})
  if(!c())return
  if(op==='preview'){view.value=v;mode.value='browse';return}
  progress.value=-1;now.value=Date.now();plan.value=v
  if(direct.value){doing.value=v.Confirm?'请在系统窗口中确认'+titles[op]:'正在'+titles[op];await commit(c,v);return}
  await nextTick();heading.value?.focus()
 })
}
function apply(){
 const p=plan.value
 if(!p||!seconds.value)return
 void run(!p.Verify?(props.relaxed?'请在系统窗口中确认':'请在本机确认管理员操作'):'请核对原生窗口并完成验证',c=>commit(c,p))
}
async function commit(c:()=>boolean,p:Review){
  const moved=risk.value
  try{await api().Apply(...args(),p.Ticket)}
  catch(e){
   if(p.Op==='batch'&&c())await list(c,path.value).catch(()=>{})
   if(moved&&String(e).includes('结果待核对')){
    const detail=String(e).replace(/^Error:\s*/,'')
    const text=detail.startsWith('操作结果待核对')?'未收到可核实的回执。请刷新原目录并检查隔离区，勿重复提交。':detail
    throw Error(text+' 恢复编号 '+p.RecoveryID+'。')
   }
   throw e
  }
  finally{if(c())plan.value=undefined}
  if(!c())return
  clearDetails()
  notice.value=p.Destination?titles[p.Op as Arrange]+'已核实 · '+p.Destination:p.Op==='quarantine'?'已移入本目录的隔离区，可从隔离区恢复。':p.Op==='restore'?'已恢复到原位置，内容和权限已核实。':p.Op==='download'?'已校验并保存 .download 副本。':p.Op==='batch'?'已上传并核实 '+p.Files+' 个文件'+(p.Overwrites?'，覆盖的 '+p.Overwrites+' 个已备份':'')+'。':['replace','rollback'].includes(p.Op)||p.Overwrites?'已回读核实，原版本已备份。未重启或重载服务。':'已回读核实。未执行文件或重载服务。'
  try{await list(c,path.value)}
  catch{if(c())error.value=notice.value+' 目录刷新失败，请手动刷新，无需重新提交。'}
}
function leavePreview(){
 if(!protectedPlan.value||doing.value)return
 plan.value=undefined
 error.value='窗口已离开前台，本次授权失效。请重新预览。'
 void api().Cancel(...args()).catch(()=>{})
}
onMounted(()=>{window.addEventListener('blur',leavePreview);void go()})
onBeforeUnmount(()=>{window.removeEventListener('blur',leavePreview);disposed=true;serial++;clearInterval(timer);if((plan.value||doing.value)&&api())void api().Cancel(...args()).catch(()=>{});clearDetails()})
defineExpose({refresh,canLeave})
</script>

<template>
<section class="desk" @keydown.esc.stop="plan&&!doing&&stop()">
 <div class="tools82" v-if="!arrange">
  <button title="家目录" aria-label="家目录" :disabled="!!doing||!!plan" @click="go()"><House/></button>
  <button aria-label="上级目录" :disabled="!path||path==='/'||!!doing||!!plan" @click="go(path.slice(0,path.lastIndexOf('/'))||'/')"><ArrowUp/></button>
  <div class="crumb" aria-label="当前路径">
   <button :disabled="!!doing||!!plan" @click="go('/')">/</button>
   <template v-for="(part,i) in crumbs" :key="i"><ChevronRight/><button :disabled="!!doing||!!plan" @click="go('/'+crumbs.slice(0,i+1).join('/'))">{{part}}</button></template>
  </div>
  <button :disabled="!!doing||!!plan" @click="refresh()"><RefreshCw/>刷新</button>
  <label><Search/><input aria-label="筛选文件" v-model="query" placeholder="筛选当前目录" :disabled="!!plan"/></label>
 </div>
 <div class="tools82" v-if="!arrange">
  <button :title="writeBlock" :disabled="!!writeBlock||!!doing||!!plan||dirty" @click="startFolder"><FolderPlus/>新建目录</button>
  <button :title="writeBlock" :disabled="!!writeBlock||!!doing||!!plan||dirty" @click="propose('upload')"><Upload/>上传</button>
  <button :title="writeBlock" :disabled="!!writeBlock||!!doing||!!plan||dirty" @click="propose('folder')"><FolderUp/>上传文件夹</button>
  <button :title="writeBlock" :disabled="!!writeBlock||!!doing||!!plan||dirty" @click="propose('resume')"><RotateCcw/>续传</button>
  <span class="fill"/><small class="scope" :title="writeBlock">{{scope}}</small>
  <button v-if="zoned&&!remote" :disabled="!!doing||!!plan||dirty" @click="showBin" :class="{chosen:mode==='bin'}" title="查看当前目录的隔离文件"><Archive/>隔离区</button>
  <button :disabled="!!doing||!!plan||dirty" @click="history"><History/>操作记录</button>
 </div>
 <div class="message" v-if="doing||notice||error" role="status" :class="{warn:error}">
  <template v-if="doing&&progress>=0&&plan&&doing!=='正在取消'"><progress :value="progress" :max="plan.Size"/>{{progress===plan.Size?'正在核验完整性':Math.floor(progress/plan.Size*100)+'%'}} · {{size(progress)}} / {{size(plan.Size)}}</template>
  <template v-else>{{doing||error||notice}}</template><button v-if="doing&&doing!=='正在取消'" @click="stop"><Square/>取消操作</button>
 </div>
 <section class="review" v-if="plan&&!direct">
  <h3 tabindex="-1" ref="heading">{{titles[plan.Op as Ops]}}　<small>{{seconds?(admin||risk||relaxed?'请核对本次操作':seconds+' 秒内有效'):'确认已过期，请重新预览'}}</small></h3>
  <template v-if="risk">
   <p class="who">{{principal}}　{{admin?'sudo · root':''}}　·　{{size(plan.Size)}}</p>
   <p>{{plan.Op==='quarantine'?'文件将从原目录移入同一文件系统的私有隔离区。空间占用不会减少，不自动清理。':'仅恢复至原目录。同名文件或链接已存在时会停止，绝不覆盖。'}}</p>
   <small>原始位置</small>
  </template>
  <small v-if="plan.Destination">原文件</small><code>{{plan.Path}}</code>
  <template v-if="plan.Destination"><small>目标文件</small><code>{{plan.Destination}}</code>
   <p>{{plan.Op==='copy'?'保留原文件，副本权限为 0600。':'移动后原位置不再保留此文件。'}}请先停止其他写入。</p></template>
  <div class="proof" v-if="risk"><small>恢复编号</small><code>{{plan.RecoveryID}}</code><small>隔离位置</small><code>{{plan.Quarantine}}</code><small>原版本</small><code>{{plan.Version}}</code></div>
  <p v-if="!risk">{{size(plan.Size)}} <span v-if="plan.Op==='resume'"> · 已校验 {{size(plan.Offset)}}，只传剩余部分</span>
  · {{['replace','rollback'].includes(plan.Op)||plan.Overwrites?'原版本会先备份，所有者和权限不变。请确认其他程序未在写入。':'同名目标不覆盖'}}</p>
  <p v-if="plan.Files">共 {{plan.Files}} 个文件，其中 {{plan.Overwrites}} 个会覆盖同名文件。</p>
  <template v-if="plan.Names?.length"><small>将覆盖</small><code v-for="n in plan.Names" :key="n">{{n}}</code><small v-if="(plan.Overwrites??0)>plan.Names.length">另有 {{(plan.Overwrites??0)-plan.Names.length}} 个</small></template>
  <p v-if="plan.Binary">不是文本文件，无法显示差异，只能核对大小和摘要。</p>
  <template v-if="['replace','rollback'].includes(plan.Op)&&!plan.Binary">
   <small>从第 {{diff.line}} 行起的差异范围</small>
   <div class="compare"><section><b>当前内容</b><pre>{{diff.previous||'（空）'}}</pre></section><section><b>确认后</b><pre>{{diff.next||'（空）'}}</pre></section></div>
  </template>
  <small v-if="plan.Op!=='mkdir'">SHA-256　{{plan.Hash}}</small>
  <div class="tools82"><button :disabled="!!doing" @click="stop">返回</button><button :disabled="!!doing||!seconds" class="accent" @click="apply"><LockKeyhole/>{{plan.Verify?'确认并验证 Windows Hello':'核对并确认'}}</button></div>
 </section>
 <form v-else-if="arrange&&active" class="review arrange" @submit.prevent="previewPair">
  <h3>{{titles[arrange]}}</h3>
  <small>原文件</small><code>{{pathFor(active.Name)}}</code>
  <div v-if="arrange!=='rename'">
   <div class="tools82"><strong>目标目录</strong><span class="fill"/>
    <button type="button" @click="browseTarget(privateRoot)" :disabled="!!doing||destination===privateRoot"><House/>私有目录</button>
    <button type="button" @click="browseTarget(destination.slice(0,destination.lastIndexOf('/')))" :disabled="!!doing||destination===privateRoot"><ArrowUp/>上一级</button>
   </div>
   <code>{{destination}}</code>
   <div class="destinations">
    <button v-for="r in choices.filter(r=>r.Directory&&!r.Link&&!r.Restriction&&!r.Name.startsWith('.'))" :key="r.Name" type="button" :disabled="!!doing" @click="browseTarget(destination+'/'+r.Name)"><Folder/>{{r.Name}}</button>
    <small v-if="!choices.some(r=>r.Directory&&!r.Link&&!r.Restriction&&!r.Name.startsWith('.'))">当前目录没有可选子目录</small>
   </div>
  </div>
  <label v-if="arrange!=='move'">新文件名<input aria-label="新文件名" v-model="name" ref="folderInput" :disabled="!!doing" maxlength="255" autocomplete="off" spellcheck="false"/></label>
  <small>目标文件</small><code>{{target}}</code>
  <p :class="{'recovery-warning':!safeName||conflict}">{{!safeName?'请输入有效文件名':conflict||(arrange==='copy'?'保留原文件，副本仅本人可读写。':'原位置将不再保留此文件。同名目标不会覆盖。')}}</p>
  <div class="tools82"><button type="button" :disabled="!!doing" @click="arrange=undefined;error=''">返回</button><button type="submit" class="accent" :disabled="!!doing||!!conflict||!safeName">{{relaxed?titles[arrange]:'核对目标'}}</button></div>
 </form>
 <section v-else-if="mode==='edit'" class="review">
  <h3>编辑　{{active?.Name}}</h3>
  <textarea ref="editor" aria-label="文本内容" spellcheck="false" v-model="draft" :disabled="!!doing" maxlength="1048576"/>
  <div class="tools82"><small>{{size(bytes)}} / 1 MiB</small><span class="fill"/><small class="scope" :title="writeBlock">{{scope}}</small><button :disabled="!!doing" @click="mode='browse';draft='';error=''">放弃修改</button><button class="accent" :disabled="!!doing||!dirty||bytes>1048576" @click="propose('replace')">查看差异</button></div>
 </section>
 <section class="review bin" v-else-if="mode==='bin'" aria-label="当前目录的隔离区">
  <div class="tools82"><h3>隔离区 · {{stored.length}} 项</h3><span class="fill"/><button @click="showBin" :disabled="!!doing"><RefreshCw/>重新核对</button><button @click="clearDetails" :disabled="!!doing">返回目录</button></div>
  <code>{{path}}</code>
  <p>这里只显示当前目录的隔离文件。文件仍占用原有空间，不会自动清理。{{relaxed?'恢复前需在系统窗口中确认。':'恢复前需核对原位置并完成 Windows Hello。'}}</p>
  <p v-if="skipped" class="recovery-warning" role="alert">已跳过 {{skipped}} 个空槽或异常项。空槽仍占用名额，请保留现场，勿手动清空。</p>
  <p v-if="incomplete" class="recovery-warning" role="alert">已达安全扫描上限，列表不完整。请保留原目录和隔离区，勿重复提交。</p>
  <p v-if="!stored.length&&!skipped&&!incomplete">当前目录暂无隔离文件。</p>
  <article v-for="item in stored" :key="item.Slot">
   <div><strong>{{item.Name}}</strong><small>{{size(item.Size)}}　{{new Date(item.At).toLocaleString()}}　恢复编号 {{item.RecoveryID}}</small></div>
   <button :disabled="!!doing" @click="propose('restore',item)" :aria-label="'预览恢复 '+item.Name"><ArchiveRestore/>{{relaxed?'恢复':'预览恢复'}}</button>
  </article>
 </section>
 <div class="panes" v-else>
  <div class="browser">
   <div class="tree" aria-label="目录树">
    <small>已浏览目录</small>
    <button v-for="folder in tree" :key="folder" :disabled="!!doing" :class="{chosen:folder===path}" :title="folder" @click="go(folder)"><FolderOpen/><span>{{folder===home?'家目录':folder.split('/').at(-1)||'/'}}</span></button>
    <button v-for="r in directories.slice(0,18)" class="sub" :key="r.Name" :aria-label="'进入 '+r.Name" :title="r.Restriction" :disabled="!!doing||!!r.Restriction" @click="go(pathFor(r.Name))"><ChevronRight/><span>{{r.Name}}</span></button>
   </div>
   <div class="items">
    <div class="row head"><span>名称</span><span>大小</span></div>
    <button v-for="row in rows" :key="row.Name" :aria-label="row.Name" :title="row.Restriction||row.Name" :disabled="!!doing||!!(row.Directory&&row.Restriction)" :class="['row',{chosen:row===active}]" @click="select(row)">
     <span><Folder v-if="row.Directory"/><File v-else/>{{row.Name}}</span><small>{{row.Link?'链接':row.Directory?'—':size(row.Bytes)}}</small>
    </button>
    <p v-if="!rows.length&&!doing">{{query?'没有匹配项':listing?'目录为空':'目录未加载'}}</p>
   </div>
  </div>
  <div class="file-inspector">
   <template v-if="mode==='history'">
    <h3>最近操作</h3><p v-if="!records.length">此身份暂无操作记录。</p>
    <article v-for="r in records" :key="r.ID+r.At">{{r.Op}} · {{r.State}}<small>{{new Date(r.At).toLocaleString()}}</small><small>记录号 {{r.ID}}</small>
     <template v-if="['移入隔离区','恢复至原位置'].includes(r.Op)">
      <small>{{r.RecoveryID?'恢复编号 '+r.RecoveryID:'旧记录无恢复编号，请手动核对'}}</small>
      <small v-if="r.State==='结果未知'">{{r.Detail?r.Detail+'。':''}}请核对原目录、隔离区和恢复编号，可能留有空槽，勿重复提交。</small>
      <small v-else-if="r.State==='确认未提交'">原文件未移动，请检查隔离区是否有空槽。</small>
     </template>
     <template v-else-if="r.Op==='保存 Nginx 配置'||r.Op==='恢复 Nginx 配置'">
      <small v-if="r.RecoveryID">本次备份编号　{{r.RecoveryID}}</small>
      <small v-if="r.State==='结果未知'">请刷新站点并核对内容，不要重复提交。</small>
     </template>
     <small v-else-if="r.State==='结果未知'">请核对目标和临时文件，避免重复提交。</small><small v-else-if="r.State==='确认未提交'">目标未提交，临时文件可能保留。</small></article>
   </template>
   <form v-else-if="mode==='mkdir'" @submit.prevent="safeName&&propose('mkdir')">
    <h3>新建目录</h3><p>沿用上级目录的权限和所有者。隔离区、复制和移动仅在家目录的 YamiVPS 目录中提供。</p>
    <input v-model="name" aria-label="目录名称" ref="folderInput" placeholder="目录名称" maxlength="180" :disabled="!!doing"/>
    <button class="accent" type="submit" :disabled="!!doing||!safeName">{{relaxed?'新建':'预览位置'}}</button>
   </form>
   <template v-else-if="active">
    <h3>{{active.Name}}</h3><code>{{active.Mode}}</code>
    <p>{{size(active.Bytes)}}　{{active.Modified?new Date(active.Modified).toLocaleString():''}}</p>
    <template v-if="active.Link">
     <p>这是链接，可能指向其他目录。先查看实际位置，再决定是否打开。</p>
     <template v-if="view?.Real"><code>{{view.Real}}</code><button class="accent" :disabled="!!doing" @click="openReal"><FolderOpen/>打开此位置</button></template>
     <button v-else-if="!remote" :disabled="!!doing" @click="follow"><Link2/>查看实际位置</button>
    </template>
    <p v-else-if="!active.Mode.startsWith('-')">特殊对象不支持预览或下载。</p>
    <template v-else>
     <div class="tools82"><button :title="previewBlock" :disabled="!!doing||!!previewBlock" @click="propose('preview')"><FileText/>{{active.Sensitive?'显示内容':'预览'}}</button><button :title="downloadBlock" :disabled="!!doing||!!downloadBlock" @click="propose('download')"><Download/>下载</button><button v-if="!remote" :title="restriction" :disabled="!!doing||!!restriction" @click="showCopies"><History/>历史版本</button></div>
     <p v-if="active.Sensitive&&!view">可能含有密码或密钥，点击「显示内容」后才会读取。内容不写入日志。</p>
     <div class="tools82" v-if="zoned&&!remote">
      <button :disabled="!!doing||!!pairBlock" :title="pairBlock" @click="startArrange('copy')"><CopyIcon/>复制</button>
      <button :disabled="!!doing||!!pairBlock" :title="pairBlock" @click="startArrange('move')"><FolderInput/>移动</button>
      <button :disabled="!!doing||!!pairBlock" :title="pairBlock" @click="startArrange('rename')"><PenLine/>重命名</button>
     </div>
     <button v-if="zoned&&!remote" class="quarantine" :disabled="!!doing||!!moveBlock" :title="moveBlock||'文件保留在当前目录的私有隔离区'" @click="propose('quarantine')"><Archive/>移入隔离区</button>
     <p v-if="restriction">{{restriction}}</p><p v-else-if="tooLong">{{tooLong}}。下载上限为 1 GiB。</p>
     <template v-if="mode==='copies'">
      <p>每次保存、恢复或覆盖前自动备份，最多保留 20 份，最早的会先清理。管理员模式和普通账户的备份分开保存。</p>
      <p v-if="!view?.Copies?.length">此文件暂无历史版本。</p>
      <article v-for="item in view?.Copies??[]" :key="item.Slot"><small>{{new Date(item.At).toLocaleString()}}　{{size(item.Size)}}</small>
       <button :disabled="!!doing" :aria-label="'恢复 '+new Date(item.At).toLocaleString()" @click="propose('rollback',undefined,item)"><RotateCcw/>恢复此版本</button></article>
     </template>
     <template v-else-if="view"><div class="tools82"><button v-if="canEdit" :disabled="!!doing" class="accent" @click="edit">编辑文本</button></div>
     <p v-if="view.Locked">{{view.Locked}}</p>
     <pre>{{view.Old||'（空文件）'}}</pre></template>
    </template>
   </template>
   <template v-else-if="remote"><h3>远程只读</h3><p>{{admin?'可从 / 逐层浏览系统目录。文件仅展示属性。':'可按当前账户权限浏览目录。隐藏文件及敏感路径仅显示属性。'}}</p><p>传输、写入和终端均已关闭。</p></template>
   <template v-else><h3>文件详情</h3><p>{{admin?'管理员模式可修改 /etc、/var/www、/srv、/opt、/home 等目录。':'可读取和修改当前账户有权限的文件。系统文件需先开启管理员模式。'}}</p><p>保存前显示差异并自动备份。SSH、sudo、账户、网络和启动配置仅供查看。</p><p>文本上限 1 MiB，单次传输上限 1 GiB。需要主机已有 Python 3.8 以上版本。</p></template>
  </div>
 </div>
 <small class="status">{{rows.length}} 项　{{listing?.Truncated?'部分名称或超出上限的条目未显示':''}}　{{path}}</small>
</section>
</template>
<style scoped>
.arrange{max-width:760px;margin:0 auto}
.arrange input{width:100%;box-sizing:border-box;margin:6px 0;padding:9px;color:inherit}
.arrange label{display:block;margin-top:12px}
.destinations{display:flex;flex-wrap:wrap;gap:4px;max-height:146px;overflow:auto;background:#14171d;padding:8px;margin:8px 0;border-radius:6px}
.desk .destinations button{white-space:normal;overflow-wrap:anywhere;text-align:left}
.desk progress{accent-color:#91a2ff;width:min(150px,25%)}

.bin h3{margin:0}
.desk .recovery-warning{color:#ffbd91}
.bin article{display:flex;align-items:center;justify-content:space-between;gap:12px;border-top:1px solid var(--edge);padding:12px 0}
.bin article>div{min-width:0}
.bin article small,.proof small,.review>small,.review>code{display:block;margin:5px 0;color:#aebbd2}
.proof{margin:12px 0}
.desk .quarantine{color:#ffbe97;margin:8px 0;border:1px solid #58423a}
.desk .quarantine svg{color:inherit}
.desk .who{color:#bac2ff}
.scope{color:#acb8cf;white-space:nowrap}
.desk{font-size:13px;min-width:0;color:#d7deed;--edge:#323846;--tint:#2b3350}
.tools82,.crumb,.tools82 label,.desk button{display:flex;align-items:center;gap:6px;min-width:0}
.tools82{padding:4px 0;flex-wrap:wrap}
.tools82 label,.crumb,input,textarea{background:#12151b;border:1px solid var(--edge);border-radius:6px}
.tools82 label{padding:0 8px;width:185px;color:#a5aec2}
.tools82 label input{border:0;padding:7px 0;width:100%;font:inherit}
.crumb{flex:1;overflow:auto;padding:0 3px;gap:1px}
.crumb button{flex-shrink:0;max-width:240px;overflow:hidden;text-overflow:ellipsis}
.desk button{padding:7px 9px;justify-content:flex-start;border-radius:5px;white-space:nowrap}
.desk svg{width:15px;height:15px;flex-shrink:0;color:#a7b1ce}
.fill{flex:1}
.panes,.browser,.compare{display:grid;min-width:0;gap:0}
.panes{grid-template-columns:minmax(0,1.9fr) minmax(195px,1fr);border:1px solid var(--edge);border-radius:8px;overflow:hidden}
.browser{grid-template-columns:clamp(125px,13vw,192px) minmax(0,1fr)}
.tree,.items,.file-inspector{height:clamp(198px,calc(100vh - 388px),640px);overflow:auto;background:#181c23;min-width:0}
.tree{padding:10px 7px;border-right:1px solid var(--edge)}
.tree small{margin:0 6px 8px}
.tree button,.items button{width:100%}
.tree .sub{padding-left:19px}
.tree button span,.row>span:first-child{overflow:hidden;text-overflow:ellipsis;white-space:nowrap;min-width:0}
.row>span:first-child{flex:1;text-align:left}
.row svg{vertical-align:middle;margin-right:8px;color:#acbafa}
.items .row{display:flex;align-items:center;justify-content:space-between;padding:9px 12px;border-bottom:1px solid #252b37;border-radius:0;min-height:35px}
.items .head{background:#222733;position:sticky;top:0;color:#a4aec5;font-size:12px}
.chosen{background:var(--tint);color:#c5ccff}
.file-inspector{padding:14px;background:#1b2029;border-left:1px solid var(--edge);overflow-wrap:anywhere}
.file-inspector input{width:100%;margin-bottom:12px}
.file-inspector article{border-bottom:1px solid var(--edge);padding:8px 0}
.desk h3{margin:0 0 10px;font-size:14px;overflow-wrap:anywhere}
.desk p{font-size:12px;color:#aeb9ce;line-height:1.75}
.items p{padding:8px 14px}
.desk .accent{background:#a6b0ff;color:#10132b}
.desk .accent svg{color:inherit}
.message{color:#80d5bf;display:flex;align-items:center;gap:10px;padding:6px 0;overflow-wrap:anywhere}
.warn{color:#ffb99a}
.status{padding:8px 0;overflow-wrap:anywhere}
.compare{grid-template-columns:1fr 1fr;gap:10px;margin:12px 0}
.compare section{min-width:0;background:#302429;padding:10px;border-radius:6px;color:#ffc4c0}
.compare section+section{background:#1b312f;color:#91e5be}
.review{padding:14px;border:1px solid var(--edge);border-radius:8px;background:#1a1e26;overflow-wrap:anywhere}
.desk pre,.desk textarea,.desk code{font:12px/1.65 Consolas,monospace;overflow-wrap:anywhere;user-select:text;white-space:pre-wrap;color:inherit}
.desk pre{max-height:32vh;overflow:auto}
.desk textarea{width:100%;height:clamp(160px,35vh,420px);resize:vertical;padding:12px}
.desk small{overflow-wrap:anywhere}
@media(max-width:1050px){.browser{grid-template-columns:minmax(0,1fr)}.tree{display:none}.tools82 label{width:130px}.desk button{padding:6px}}
</style>
