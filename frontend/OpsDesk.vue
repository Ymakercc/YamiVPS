<script lang="ts">
export type Outcome={working:string,subject:string,problem:string,result?:{ID:string,Code:string,After:string,Message:string}}
</script>
<script setup lang="ts">
import {native} from './types'
import {computed,ref,onMounted,onBeforeUnmount,nextTick,watch} from 'vue'
import {Activity,Box,CircleAlert,Cog,FileText,History,RefreshCw,Search,ShieldCheck,X,LockKeyhole,ArrowLeft} from '@lucide/vue'
type Row={Key:string,Target:string,Name:string,State:string,Policy:string,Health:string,Reason:string,CPU:number,Started:number,Memory:number,UID:string,Owner:string,Image:string,Ports:string,Detail:string,Actions:string[]|null,Allowed:boolean,Caution?:string,Elevate?:string[]}
type Review={Ticket:string,Name:string,Target:string,Label:string,Before:string,Effect:string,Until:number,Verify:boolean,Confirm?:boolean}
type Receipt={ID:string,Code:string,After:string,Message:string}
type Entry={Action:string,At:number,Result:string}
type API={
 List(i:string,t:string,k:string):Promise<{Rows:Row[]|null,Truncated:boolean,Grants:number}>
 Summary(i:string,t:string,raw:string):Promise<string>
 Logs(i:string,t:string,key:string,minutes:number):Promise<string>
 Review(i:string,t:string,key:string,action:string):Promise<Review>
 Apply(i:string,t:string,ticket:string):Promise<Receipt>
 Elevate(i:string,t:string,key:string,action:string):Promise<{Token:string,Applied:boolean,Result:Receipt}>
 Cancel(i:string,t:string):Promise<void>
 Clear(i:string,t:string):Promise<void>
 Recent(i:string,t:string):Promise<Entry[]|null>
}
const api=():API=>(window as any).go.main.OpsDesk
const {relaxed,outcome,admin,remote,id,token,kind,failedOnly,logsOnly,memory}=defineProps<{relaxed?:boolean,outcome:Outcome,remote?:boolean,admin?:boolean,memory:Record<string,{query:string,filter:string,sort:string,selected:string}>,id:string,token:string,kind:string,failedOnly:boolean,logsOnly:boolean}>()
const emit=defineEmits<{summary:[number,boolean],source:[string]}>()
const proc=kind==='process',docker=kind==='docker',svc=kind==='services'
const title=proc?'进程':docker?'容器':'服务'
const actions:Record<string,string>={start:'启动',stop:'停止',restart:'重启',reload:'重载',enable:'启用开机启动',disable:'禁用开机启动',term:'正常终止'}
const states:Record<string,string>={active:'运行中',running:'运行中',inactive:'已停止',failed:'失败',exited:'已退出',created:'已创建',paused:'已暂停',restarting:'重启中',activating:'启动中',deactivating:'停止中',R:'运行',S:'休眠',D:'等待',T:'暂停',Z:'僵尸',I:'空闲',enabled:'已启用',disabled:'已禁用',static:'静态',masked:'已屏蔽',unknown:'未知',healthy:'健康',starting:'检查中',pending:'待启动检查',unhealthy:'不健康',none:'无健康检查',success:'正常'}
const cautions:Record<string,string>={hostnet:'使用服务器网络，启停可能影响其他服务或当前连接。',privileged:'拥有服务器特权，启停可能影响整台服务器。',link:'可能承载 SSH、VPN 或隧道，停止后可能断开当前连接。'}
const label=(s:string)=>Object.prototype.hasOwnProperty.call(states,s)?states[s]:s||'—'
const mib=(v:number)=>(v/1048576).toFixed(1)+' MiB'
const rows=ref<Row[]>([]),selected=ref<Row>(),truncated=ref(false),grants=ref(0)
const index=[kind,logsOnly,failedOnly].join('/'),saved=memory[index]
const query=ref(saved?.query??''),filter=ref(saved?.filter??(failedOnly&&svc?'bad':'all')),sort=ref(saved?.sort??'cpu')
let previous:string|undefined=saved?.selected
const subject=ref('')
const review=ref<Review>(),result=ref<Receipt>(),problem=ref(''),working=ref(''),now=ref(Date.now())
const shown=computed(()=>result.value||outcome.result)
const detail=ref<HTMLElement>(),minutes=ref(60),log=ref<string>(),history=ref<Entry[]>()
const needle=ref('')
const filtered=computed(()=>log.value?.split('\n').filter(line=>line.toLowerCase().includes(needle.value.trim().toLowerCase())).join('\n'))
const following=ref(false),copied=ref(false)
let interval=0
function pause(){following.value=false;clearInterval(interval)}
function follow(){
 if(following.value){pause();return}
 following.value=true
 interval=window.setInterval(()=>{if(!working.value&&following.value&&!document.hidden)showLogs()},15000)
}
function hidden(){if(document.hidden)pause()}
function copySummary(){
 if(!log.value)return
 const text=log.value
 void work('正在生成脱敏摘要',async ok=>{
  const summary=await api().Summary(id,token,text)
  if(ok()&&log.value===text){
   if(!await native().ClipboardSetText(summary))throw Error('复制失败')
   copied.value=true
  }
 })
}
let disposed=false,generation=0,pending:Promise<void>|undefined
const clock=window.setInterval(()=>now.value=Date.now(),500)
const left=computed(()=>Math.max(0,Math.ceil(((review.value?.Until||0)-now.value)/1000)))
function category(r:Row){
 if(r.State==='failed'||r.State==='Z'||r.Health==='unhealthy'||r.State==='dead'||r.State==='restarting')return 'bad'
 return ['running','active','R'].includes(r.State)?'live':'other'
}
const filters=computed(()=>[['all','全部'],['live',proc?'运行':'运行中'],['bad',svc?'失败':'异常'],['other',proc?'其他':'停用及其他']].map(([key,name])=>({key,name,n:rows.value.filter(r=>key==='all'||category(r)===key).length})))
const visible=computed(()=>{
 const needle=query.value.trim().toLowerCase()
 return rows.value.filter(r=>(filter.value==='all'||category(r)===filter.value)&&[r.Name,r.Target,r.Owner,r.Image,r.Ports].join(' ').toLowerCase().includes(needle)).sort((a,b)=>{
 if(proc)return sort.value==='cpu'?b.CPU-a.CPU:sort.value==='memory'?b.Memory-a.Memory:sort.value==='owner'?a.Owner.localeCompare(b.Owner):Number(a.Target)-Number(b.Target)
 return category(a).localeCompare(category(b))||a.Name.localeCompare(b.Name)
 })
})
function select(r?:Row){
 pause();needle.value='';copied.value=false;selected.value=r;history.value=undefined;log.value=undefined;problem.value=''
 if(detail.value)detail.value.scrollTop=0
}
watch(visible,v=>{if(!review.value&&selected.value&&!v.some(x=>x.Key===selected.value?.Key))select()})
function work(name:string,fn:(current:()=>boolean)=>Promise<void>){
 if(working.value||outcome.working||disposed)return
 const serial=++generation,ok=()=>!disposed&&serial===generation
 working.value=name;problem.value=''
 pending=fn(ok).catch(e=>{if(ok())problem.value=String(e).replace(/^Error:\s*/,'')})
 .finally(()=>{if(ok())working.value=''})
 return pending
}
function canLeave(){
 if(working.value||outcome.working||review.value){problem.value='请先完成操作或取消预览。';return false}
 return true
}
function saveFilter(){memory[index]={query:query.value,filter:filter.value,sort:sort.value,selected:selected.value?.Target??''}}
async function leave(){
 generation++
 pause()
 const prior=pending
 working.value='正在取消'
 try{await api().Cancel(id,token);await prior}finally{working.value='';review.value=undefined}
}
async function list(ok:()=>boolean,keep=''){
 const data=await api().List(id,token,logsOnly?'logs-'+kind:kind)
 if(!ok())return
 rows.value=data.Rows??[];truncated.value=data.Truncated;grants.value=data.Grants
 if(svc)emit('summary',rows.value.filter(r=>category(r)==='bad').length,data.Truncated)
 const item=visible.value.find(r=>r.Target===keep)
 select(item||(!keep?visible.value[0]:undefined))
}
function refresh(){
 const keep=selected.value?.Target??previous;previous=undefined
 if(review.value)return
 void work('读取'+title+'列表',async ok=>{rows.value=[];select();await list(ok,keep)})
}
function preview(action:string){
 const r=selected.value
 if(remote||logsOnly||!r||review.value)return
 pause()
 void work('重新核对对象',async ok=>{
  const p=await api().Review(id,token,r.Key,action)
  if(!ok())return
  review.value=p;now.value=Date.now();log.value=undefined
  if(relaxed){working.value=p.Confirm?'请在系统窗口中确认，随后将复查状态':'正在'+actions[action]+' '+p.Name;await commit(p,ok);return}
  await nextTick();detail.value?.scrollTo(0,0);detail.value?.focus()
 })
}
function cancel(){
 const keep=selected.value?.Target
 void work('取消预览',async ok=>{
  await api().Cancel(id,token)
  if(!ok())return
  review.value=undefined;rows.value=[];select();await list(ok,keep)
 })
}
function apply(){
 const v=review.value
 if(!v||left.value===0)return
 void work(!v.Verify?'请在本机确认管理员操作，随后将复查状态':'请核对原生窗口并验证，随后将复查状态',async ok=>{
  await commit(v,ok)
 })
}
async function commit(v:Review,ok:()=>boolean){
  let receipt:Receipt
  result.value=undefined
  dismiss()
  try{receipt=await api().Apply(id,token,v.Ticket)}
  finally{if(ok())review.value=undefined}
  if(!ok())return
  subject.value=v.Label+' · '+v.Name
  result.value=receipt
  rows.value=[];select()
  if(receipt.Code==='unknown')return
  filter.value='all';query.value=''
  await list(ok,v.Target)
}
function dismiss(){result.value=undefined;outcome.result=undefined;outcome.problem=''}
// One prompt turns on administrator mode and runs the action it names. This
// page is replaced meanwhile, so the result goes to the session.
async function elevate(action:string){
 const r=selected.value
 if(!r||remote||working.value||outcome.working||review.value)return
 pause();dismiss()
 outcome.subject=actions[action]+' · '+r.Name
 outcome.working='请在 Windows Hello 中核对并验证，随后'+actions[action]+' '+r.Name
 try{
  const v=await api().Elevate(id,token,r.Key,action)
  if(v.Applied)outcome.result=v.Result
 }catch(e){outcome.problem=outcome.subject+'　'+String(e).replace(/^Error:\s*/,'')}
 finally{outcome.working=''}
}
function showLogs(){
 const row=selected.value
 if(!row||proc)return
 copied.value=false
 void work('正在读取最近日志',async ok=>{
  const data=await api().Logs(id,token,row.Key,minutes.value).catch(e=>{pause();log.value=undefined;throw e})
  if(ok()&&selected.value===row)log.value=data
 })
}
function recent(){
 void work('读取本机记录',async ok=>{
  const events=await api().Recent(id,token)
  if(ok()){select();history.value=events??[]}
 })
}
function revoke(){
 void work('清空本次名单',async ok=>{
  await api().Clear(id,token)
  if(!ok())return
  review.value=undefined;grants.value=0;rows.value=[];select();result.value=undefined;await list(ok)
 })
}
const waitingFirst=!!outcome.working
watch(()=>outcome.working,v=>{if(!v&&waitingFirst&&!rows.value.length)refresh()})
onMounted(()=>{document.addEventListener('visibilitychange',hidden);if(!waitingFirst)refresh()})
onBeforeUnmount(()=>{saveFilter();pause();document.removeEventListener('visibilitychange',hidden);disposed=true;generation++;clearInterval(clock);log.value=undefined;rows.value=[];review.value=undefined})
defineExpose({canLeave,leave,refresh})
</script>

<template>
<section class="ops">
 <div v-if="logsOnly" class="line">
  <button :aria-pressed="svc" @click="!svc&&emit('source','services')">服务日志</button>
  <button :aria-pressed="docker" @click="!docker&&emit('source','docker')">容器日志</button>
  <small>只读 · 选择对象后点「查看日志」才读取正文</small>
 </div>
 <div class="line filters">
  <button v-for="f in filters" :key="f.key" :aria-pressed="filter===f.key" :disabled="!!working||!!outcome.working||!!review" @click="filter=f.key">{{f.name}} <span>{{f.n}}</span></button>
  <i/>
  <button title="刷新列表" :disabled="!!working||!!outcome.working||!!review" @click="refresh"><RefreshCw/>刷新</button>
  <button v-if="!logsOnly" :disabled="!!working||!!outcome.working||!!review" @click="recent"><History/>操作记录</button>
 </div>
 <div class="line second">
  <label><Search/><input v-model="query" :disabled="!!review||!!working" aria-label="筛选对象" :placeholder="proc?'搜索进程、PID 或用户':docker?'搜索名称、容器 ID、镜像或端口':'搜索服务名称'"/></label>
  <select v-if="proc" v-model="sort" aria-label="进程排序" :disabled="!!review||!!working"><option value="cpu">平均 CPU ↓</option><option value="memory">常驻内存 ↓</option><option value="owner">用户 ↑</option><option value="pid">PID ↑</option></select>
  <button v-if="grants&&!logsOnly" :disabled="!!working||!!outcome.working" @click="revoke">清空本次名单（{{grants}}）</button>
 </div>
 <div v-if="outcome.working||working||problem" role="status" :class="['notice',{warning:problem&&!outcome.working}]">{{outcome.working||working||problem}}</div>
 <div v-if="outcome.problem" role="alert" class="notice warning"><button class="dismiss" aria-label="收起提示" @click="dismiss"><X/></button>{{outcome.problem}}</div>
 <div v-if="shown" role="status" :class="['notice',{warning:!['allowed','verified'].includes(shown.Code)}]">
  <button class="dismiss" aria-label="收起结果" @click="dismiss"><X/></button>
  <strong>{{result?subject:outcome.subject}}</strong>　{{shown.Message}} {{shown.After}}　<small>编号 {{shown.ID.slice(0,10)}}</small>
 </div>
 <div class="work" :class="{journalMode:logsOnly}">
  <div class="objects">
   <div class="fields header"><span>{{proc?'进程 / PID':docker?'容器 / 镜像':'单元名称'}}</span><span>{{proc?'平均 CPU':'状态'}}</span><span>{{proc?'内存':docker?'健康':'开机策略'}}</span></div>
   <button v-for="r in visible" :key="r.Key" :class="['fields',{picked:selected?.Key===r.Key}]" :disabled="!!working||!!outcome.working||!!review" :aria-label="r.Name+' '+r.Target" @click="select(r)">
    <span><component :is="proc?Activity:docker?Box:Cog"/><span>{{r.Name}}<small v-if="proc">{{r.Target}} · {{r.Owner}}</small><small v-if="docker">{{r.Image}}</small></span><ShieldCheck v-if="r.Allowed&&!relaxed" class="live"/></span>
    <span :class="category(r)">{{proc?r.CPU+'%':label(r.State)}}</span>
    <span>{{proc?mib(r.Memory):label(docker?r.Health:r.Policy)}}</span>
   </button>
   <p v-if="!visible.length&&!working">{{problem?'暂时无法显示列表':result?.Code==='unknown'?'请手动刷新列表':rows.length?'没有匹配项':'暂无可显示的'+title}}</p>
  </div>
  <div class="op-detail" ref="detail" tabindex="-1">
   <template v-if="review&&!relaxed">
    <h3><ShieldCheck/> {{review.Label}}</h3>
    <strong>{{review.Name}}</strong><code>{{review.Target}}</code>
    <p>当前　{{review.Before}}</p><p class="warning">{{review.Effect}}</p>
    <small>{{left?(admin?'请核对本次操作':left+' 秒内有效'):'预览已过期，请取消后重新核对'}}</small>
    <div class="line"><button :disabled="!!working||!!outcome.working" @click="cancel"><ArrowLeft/>取消预览</button><button class="accent" :disabled="!!working||!left" @click="apply"><LockKeyhole/>{{review.Verify?'确认并验证 Windows Hello':'核对并确认'}}</button></div>
   </template>
   <template v-else-if="history">
    <h3>本机操作记录</h3>
    <p v-if="!history.length">此主机暂无记录。</p>
    <div v-for="r in history" :key="r.At+r.Action+r.Result" class="event">{{r.Action.split(' · ').slice(1,-1).join(' · ')}} · {{r.Result}}<small>{{new Date(r.At).toLocaleString()}}　{{r.Action.slice(-32,-22)}}</small></div>
   </template>
   <template v-else-if="selected">
    <h3>{{selected.Name}}</h3>
    <code v-if="docker">{{selected.Target}}</code>
    <template v-if="!logsOnly">
    <dl><dt>状态</dt><dd :class="category(selected)">{{label(selected.State)}} {{svc?selected.Detail:''}}</dd>
     <template v-if="proc">
      <dt>PID</dt><dd>{{selected.Target}}</dd><dt>所有者</dt><dd>{{selected.Owner}} · UID {{selected.UID}}</dd>
      <dt>启动时间</dt><dd>{{new Date(selected.Started).toLocaleString()}}</dd>
      <dt>平均 CPU</dt><dd>{{selected.CPU}}%</dd><dt>常驻内存</dt><dd>{{mib(selected.Memory)}}</dd>
     </template>
     <template v-if="svc"><dt>开机策略</dt><dd>{{label(selected.Policy)}}</dd><dt>最近结果</dt><dd>{{label(selected.Health)}}</dd></template>
     <template v-if="docker">
      <dt>镜像</dt><dd>{{selected.Image}}</dd><dt>端口</dt><dd>{{selected.Ports||'未发布'}}</dd>
      <dt>健康</dt><dd>{{label(selected.Health)}}</dd><dt>CPU / 内存</dt><dd>{{selected.Detail||'未采集'}}</dd>
     </template>
    </dl>
    <p v-if="remote">临时远程查看不允许变更。</p><div v-else-if="selected.Elevate?.length">
     <div class="line"><button v-for="a in selected.Elevate" :key="a" :class="{danger:a==='stop'}" :disabled="!!working||!!outcome.working" @click="elevate(a)"><LockKeyhole/>{{actions[a]}}</button></div>
     <small>需要 sudo。验证一次 Windows Hello 后执行，并开启管理员模式。</small>
    </div>
    <p v-else-if="selected.Reason" class="warning"><CircleAlert/> {{selected.Reason}}</p>
    <div v-else-if="!proc&&!selected.Allowed&&!relaxed">
     <button class="accent" :disabled="!!working||!!outcome.working" @click="preview('allow')"><ShieldCheck/>加入本次允许名单</button>
     <small>{{admin?'仅本次管理员会话有效。每次修改需确认目标。':'仅当前连接有效。每次修改都需重新验证。'}}</small>
    </div>
    <p v-if="selected.Caution&&selected.Actions?.length&&!remote" class="warning"><CircleAlert/> {{cautions[selected.Caution]}}每次操作都需验证 Windows Hello。</p>
    <div v-if="!remote&&!selected.Elevate?.length&&!selected.Reason&&(proc||selected.Allowed||relaxed)" class="line">
     <button v-for="a in selected.Actions" :key="a" :class="{danger:a==='term'||a==='stop'}" :disabled="!!working||!!outcome.working" @click="preview(a)">{{actions[a]}}</button>
    </div>
    </template>
    <template v-if="!proc&&!(remote&&admin)">
     <div class="line journal">
      <select v-model.number="minutes" aria-label="日志范围" :disabled="!!working||!!outcome.working" @change="pause();log=undefined"><option :value="15">近 15 分钟</option><option :value="60">近 1 小时</option><option :value="1440">近 24 小时</option></select>
      <button :disabled="!!working||!!outcome.working" @click="showLogs"><FileText/>查看日志</button>
     </div>
     <template v-if="log!==undefined"><div class="line"><button :disabled="!!working&&!following" @click="follow">{{following?'暂停刷新':'每 15 秒刷新'}}</button><button :disabled="!log||!!working" @click="copySummary">{{copied?'已复制摘要':'复制脱敏摘要'}}</button></div>
     <label v-if="log&&logsOnly"><Search/><input v-model="needle" maxlength="80" aria-label="筛选日志" placeholder="在当前结果中查找" spellcheck="false" autocomplete="off"/></label>
     <small>最多 80 行。复制整批摘要仅含时间和类别。正文仍可能含敏感信息。</small><pre>{{filtered||(log?'当前筛选无匹配':'所选时段内没有可见日志')}}</pre></template>
    </template>
   </template>
   <p v-else>选择一项查看详情与可用操作。</p>
  </div>
 </div>
 <small>{{visible.length}} 项　{{truncated?'仅显示部分结果，部分对象未能核验或超出数量限制。':''}}{{proc?'不读取命令参数与环境。CPU 为进程启动以来的平均值。':docker?'仅使用本机 Docker 套接字。不会自动加入用户组。':'已保护 SSH、网络和系统关键服务。'}}</small>
</section>
</template>

<style scoped>
.ops{font-size:13px;color:#d8deee;min-width:0;--line:#313847;--dark:#161a22}
.line,.ops button,.ops label,.fields>span:first-child,.ops h3{display:flex;align-items:center;gap:7px}
.line{flex-wrap:wrap;margin:8px 0}
.line i{flex:1}
.ops button{padding:7px 10px;font-size:13px;border-radius:5px;min-width:0}
.filters button span{color:#aeb9d1;font-variant-numeric:tabular-nums}
.ops button[aria-pressed=true],.ops button.picked{background:#2b3350;color:#c9d0ff}
.ops svg{width:15px;height:15px;flex-shrink:0;vertical-align:middle}
.ops input,.ops select,.ops label{background:#13161c;color:inherit;border:1px solid var(--line);border-radius:6px;padding:7px 10px;font:inherit;min-width:0}
.ops label{flex:1;padding:0 10px;color:#a4b0c9}
.ops input{border:0;width:100%;color:#ecf0fa;padding-left:0}
.ops .accent{background:#a5afff;color:#13172a;font-weight:600}
.ops .danger,.warning,.bad{color:#ffbd9b}
.live{color:#71dabc}
.notice{background:#242a36;padding:9px 12px;border-radius:6px;margin-bottom:8px;overflow-wrap:anywhere}
.dismiss{float:right;padding:0!important}
.work{display:grid;grid-template-columns:minmax(0,1.8fr) minmax(257px,1fr);border:1px solid var(--line);border-radius:8px;overflow:hidden;background:var(--dark)}
.objects,.op-detail{height:clamp(218px,calc(100vh - 410px),690px);overflow:auto;min-width:0}
.fields,.objects button{display:grid;grid-template-columns:minmax(0,1fr) minmax(70px,20%) minmax(70px,19%);align-items:center;text-align:left;gap:7px;width:100%;border-radius:0;padding:11px 13px;border-bottom:1px solid #292f3b}
.fields>span{min-width:0;overflow-wrap:anywhere}
.fields>span:first-child>span{min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.fields small{overflow:hidden;text-overflow:ellipsis}
.header{position:sticky;top:0;color:#aebad0;background:#222733;z-index:1}
.op-detail{border-left:1px solid var(--line);background:#1b2029;padding:16px;overflow-wrap:anywhere}
.ops h3{font-size:15px;margin:0 0 12px}
.ops code,.ops pre{font:12px/1.6 Consolas,monospace;white-space:pre-wrap;overflow-wrap:anywhere;user-select:text}
.ops code{display:block;margin:6px 0;color:#bdc9fa}
.ops pre{user-select:none;margin:6px 0;background:#12151b;padding:10px;border-radius:5px}
.ops small{display:block;color:#adb8cd;font-size:12px;margin-top:6px}
.ops p{line-height:1.65}
.objects p{padding:16px}
.ops dl{display:grid;grid-template-columns:auto 1fr;gap:9px 16px;line-height:1.4;margin:14px 0 18px}
.ops dt{color:#a6b0c6}
.ops dd{margin:0;min-width:0}
.journal,.event{border-top:1px solid var(--line);padding-top:12px;margin-top:16px}
@media(max-width:1050px){.ops button{padding:6px 7px}.work{grid-template-columns:minmax(0,1fr) 246px}.fields,.objects button{grid-template-columns:minmax(0,1fr) 64px 66px;gap:4px;padding:9px 6px}.op-detail{padding:12px}}
.journalMode.work{grid-template-columns:minmax(220px,35%) minmax(0,1fr)}
.journalMode .fields{grid-template-columns:minmax(0,1fr) 65px}
.journalMode .fields>span:last-child{display:none}
.journalMode .objects,.journalMode .op-detail{height:clamp(308px,calc(100vh - 460px),760px)}
@media(forced-colors:active){.picked{outline:2px solid Highlight;outline-offset:-3px}}
</style>
