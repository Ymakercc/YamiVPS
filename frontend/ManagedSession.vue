<script setup lang="ts">
import {defineAsyncComponent,reactive,watch,computed,onBeforeUnmount,onMounted,ref} from 'vue'
import {ArrowRight,RefreshCw,ShieldAlert,ShieldCheck,Unplug} from '@lucide/vue'
import {type Sample} from './types'
import Trend from './Trend.vue'
import DeployDesk from './DeployDesk.vue'
const deploy=ref<InstanceType<typeof DeployDesk>>()
import SiteConfig from './SiteConfig.vue'
const config=ref<InstanceType<typeof SiteConfig>>()
import ComposeDesk from './ComposeDesk.vue'
const compose=ref<InstanceType<typeof ComposeDesk>>()
import FileDesk from './FileDesk.vue'
import OpsDesk,{type Outcome} from './OpsDesk.vue'
import NetworkDesk from './NetworkDesk.vue'
const network=ref<InstanceType<typeof NetworkDesk>>()
const source=ref('services')
const desk=(k:string)=>opsKind(k)||k==='network'||k==='logs'
const ops=ref<InstanceType<typeof OpsDesk>>()
const opsKind=(k:string)=>['services','process','docker'].includes(k)
const failures=ref<number>(),partial=ref(false),failedOnly=ref(false)
function serviceSummary(n:number,truncated:boolean){failures.value=n;partial.value=truncated}

const ShellDesk=defineAsyncComponent(()=>import('./ShellDesk.vue'))
const shellVisited=ref(false),shellCount=ref(0)
// Outlives the operations page, which is rebuilt when administrator mode changes.
const outcome=reactive<Outcome>({working:'',subject:'',problem:''})
import {api,type Host} from './managed'

const props=defineProps<{relaxed?:boolean,recovering?:boolean,settling?:boolean,terminals?:number,remote:boolean,admin:boolean,hasSudo:boolean,localOnly:boolean,online:Host,token:string,until:number,visible:boolean,navigating:boolean}>()
const emit=defineEmits<{disconnect:[],sample:[Sample],admin:[boolean]}>()
shellCount.value=props.terminals??0
const active=computed(()=>props.online.ID),token=computed(()=>props.token),until=computed(()=>props.until)
const unavailable=computed(()=>props.admin?'':props.localOnly?'远程查看期间仅可浏览，请用本机标准版开启管理员模式':!props.hasSudo?'服务器缺少 sudo 或 Python 3':shellCount.value&&!props.relaxed?'请先关闭交互终端':'')
const area=ref<HTMLElement>(),now=ref(Date.now()),reading=ref(false),error=ref(''),busy=ref(false)
const chart=ref<Sample[]>([]),sample=computed(()=>chart.value.at(-1))
const tabs=computed(()=>[['overview','概览'],['shell','终端'],['files','文件目录'],['services','服务状态'],['process','进程'],['docker','Docker'],...(!props.remote&&!props.localOnly&&props.online.User!=='root'?[['compose','Compose 项目']]:[]),['logs','日志'],['network','网络与系统'],['disk','磁盘'],...(props.admin&&!props.remote&&!props.localOnly&&props.online.User!=='root'?[['deploy','Docker 部署'],['config','Nginx 站点']]:[])])
const fields=['CPU','Memory','Disk','Down'] as const
const labels=['处理器','内存','根分区','下载']
const pane=ref('overview'),fileDesk=ref<InstanceType<typeof FileDesk>>(),text=ref('')
const remaining=computed(()=>{const seconds=Math.min(600,Math.max(0,Math.ceil((until.value-now.value)/1000)));return Math.floor(seconds/60)+' 分 '+seconds%60+' 秒'})
function metric(n:number|undefined,net=false){
 if(n===undefined||n<0)return '—'
 return net?(n/1048576).toFixed(2)+' MB/s':n.toFixed(1)+'%'
}

let revision=0,timer=0,last=0,disposed=false
// A click during an automatic overview sample is kept, not lost. The last one wins.
type Visit={kind:string,path:string,failed:boolean,token:string}
const wanted=ref<Visit>()
const sampling=computed(()=>reading.value&&pane.value==='overview')
function visit(kind:string,path='',failed=false){
 if(sampling.value&&!props.navigating){
  wanted.value=kind==='overview'?undefined:{kind,path,failed,token:token.value}
  return
 }
 if(pane.value!==kind||path||failed)void read(kind,path,failed)
}
function follow(){
 const v=wanted.value
 wanted.value=undefined
 if(v&&v.token===token.value&&!props.navigating)void read(v.kind,v.path,v.failed)
}
const filesVisited=ref(false)
const filters:Record<string,{query:string,filter:string,sort:string,selected:string}>={}
function canLeave(){
 if(reading.value||outcome.working||[config,deploy,compose].some(d=>d.value&&!d.value.canLeave()))return false
 if(pane.value==='files' && fileDesk.value&&!fileDesk.value.canLeave())return false
 return !ops.value || ops.value.canLeave()
}
async function ready(){
 wanted.value=undefined
 if(reading.value&&pane.value==='overview'){
  await new Promise<void>(resolve=>{
   const stop=watch(reading,()=>{stop();clearTimeout(limit);resolve()})
   const limit=setTimeout(()=>{stop();resolve()},12500)
  })
 }
 return !disposed&&canLeave()
}
defineExpose({ready,canLeave})
async function read(kind:string,path='',failed=false){
 const id=active.value,t=token.value,g=revision
 if(!props.visible||!t||reading.value||disposed||[config,deploy,compose].some(d=>d.value&&!d.value.canLeave()))return
 if(pane.value==='files'&&kind!=='files'&&fileDesk.value&&!fileDesk.value.canLeave())return
 if(pane.value==='files'&&kind==='files'){void fileDesk.value?.refresh();return}
 const inspector=ops.value||network.value
 const switching=kind==='logs'&&['services','docker'].includes(path)&&path!==source.value
 if(inspector&&kind===pane.value&&!switching){inspector.refresh();return}
 if(ops.value&&!ops.value.canLeave())return
 reading.value=true
 if(inspector){
  try{await inspector.leave()}catch{reading.value=false;error.value='未能关闭原页面，请断开后重新连接。';return}
  if(disposed||revision!==g||token.value!==t)return
 }
 if(kind==='logs'&&switching)source.value=path
 failedOnly.value=failed
 error.value='';text.value='';pane.value=kind;last=Date.now();area.value?.scrollTo(0,0)
 if(kind==='shell'){shellVisited.value=true;reading.value=false;return}
 if(kind==='files')filesVisited.value=true
 if(kind==='files'||kind==='deploy'||kind==='config'||kind==='compose'||desk(kind)){reading.value=false;return}
 try{
 const result=await api().Read(id,t,kind,path)
 if(disposed||g!==revision||t!==token.value)return
 if(result.Sample){chart.value=[...chart.value.slice(-59),result.Sample];emit('sample',result.Sample)}
 text.value=result.Text??''
 }catch(e){if(g===revision){error.value=String(e);if(kind==='overview'&&!props.relaxed)chart.value=[]}}
 finally{if(g===revision){reading.value=false;follow()}}
}

function poll(){
 now.value=Date.now()
 if(props.visible&&!props.navigating&&!outcome.working&&pane.value==='overview'&&!reading.value&&(!error.value?Date.now()-last>=3000:props.relaxed&&Date.now()-last>=10000))void read('overview')
}
watch(()=>props.visible,visible=>{
 if(!visible){revision++;reading.value=false;error.value='';wanted.value=undefined}
 else poll()
})
watch(()=>props.admin,on=>{
 if(!on&&['deploy','config'].includes(pane.value))pane.value='overview'
 error.value='';last=0;wanted.value=undefined
})
onMounted(()=>{poll();timer=window.setInterval(poll,1000)})
onBeforeUnmount(()=>{disposed=true;revision++;clearInterval(timer)})
</script>
<template>
<main ref="area" :class="{fileMode:pane==='files'||pane==='shell'||desk(pane)}">
  <section class="session">
   <div class="target"><div class="bar"><div><small><strong class="sudo" v-if="admin">sudo · root　</strong>已连接　 /　{{online.SOCKS?'本机 SOCKS5':'直连'}}　 /　{{online.Method==='agent'?'Agent':'单次密码'}}</small><h1>{{online.User}}@{{online.Address}} · {{online.Port}}</h1></div>
   <span class="grow"></span><span v-if="until" :class="{expiring:until-now<=60000}">剩余 {{remaining}}</span><span v-else-if="!admin" :title="relaxed?'锁定界面时，连接、终端和监控继续运行':'锁定工作区会结束此连接'">{{relaxed?'锁定时保持连接':'锁定时断开'}}</span>
   <span v-if="online.User!=='root'" :title="unavailable||'仅当前主机。切换标签保留授权，断开或锁定后撤销。'">
    <button :class="{elevated:admin}" :aria-pressed="admin" :disabled="!!unavailable||navigating" @click="emit('admin',!admin)"><ShieldCheck/>{{admin?'退出管理员模式':'管理员模式'}}</button>
   </span><button :disabled="busy" @click="emit('disconnect')"><Unplug/>断开</button></div>
   <p v-if="online.User==='root'" class="risk"><ShieldAlert/> root 高权限会话　此账户可以修改整台服务器。交互终端能执行任意命令，图形文件写入须另行验证。</p>
   </div>
   <nav><button v-for="[id,title] in tabs" :key="id" :class="{chosen:pane===id,waiting:wanted?.kind===id}" :aria-busy="wanted?.kind===id" :title="wanted?.kind===id?'本次采样结束后打开':remote&&(id==='shell'||admin&&id==='logs')?'远程只读期间此操作不可用':admin&&id==='shell'?(relaxed?'终端始终使用登录账户，不带 sudo':'请先退出管理员模式，终端仅使用登录账户'):''" :disabled="reading&&!sampling||((admin&&!relaxed||remote)&&id==='shell')||(admin&&remote&&id==='logs')" @click="visit(id)">{{title}}<small v-if="id==='shell'&&shellCount"> {{shellCount}}</small></button><span class="grow"/><button v-if="!['deploy','config','compose'].includes(pane)&&pane!=='files'&&pane!=='shell'&&!desk(pane)" :disabled="reading" @click="read(pane)"><RefreshCw/>刷新</button></nav>
   <p v-if="recovering" class="risk" role="status">连接中断，正在自动重连。重连前会重新核对主机指纹，管理员授权和未完成的操作不会恢复。</p>
   <p v-else-if="settling" class="risk" role="status">锁定前提交的操作仍在收尾，完成后可在操作记录中查看结果。</p>
   <p v-if="error" class="risk" role="alert">{{error}}</p>
   <template v-if="pane==='overview'">
    <div class="metrics"><article v-for="(k,i) in fields" :key="k"><small>{{labels[i]}}</small><strong>{{metric(sample?.[k],i===3)}}</strong><Trend v-if="chart.length>1" :values="chart" :fields="[k]" mini/><small v-else>正在建立趋势</small></article></div>
    <article><h3>近期趋势　  <span class="cpu">处理器</span>　<span class="ram">内存</span></h3><Trend v-if="chart.length>1" :values="chart" :fields="['CPU','Memory']"/><p v-else>收到两次采样后显示趋势</p>
    <p>{{sample?.System||'等待采样'}}　{{sample?'已运行 '+Math.floor(sample.Uptime/3600)+' 小时':''}}</p></article>
    <button class="failure-card" @click="visit('services','',true)" :disabled="reading&&!sampling"><ShieldAlert/>异常服务　{{failures===undefined?'点击检查':'上次检查 '+failures+' 项'+(partial?'（部分）':'')}} <ArrowRight/></button>
    <p>{{admin&&remote?'临时只读。可浏览系统目录和服务状态，无法查看文件内容或更改服务器。':admin?'可浏览系统目录。切换主机保留授权，断开或锁定时撤销。':'文件管理操作需要单独授权。'}}{{shellCount?'后台终端已暂停输入。':'未开启终端。'}}{{relaxed&&online.Method==='agent'?'断线后自动重连，终端需重新开启。':'断线后需手动重新连接。'}}</p>
   </template>
   <DeployDesk v-if="visible&&pane==='deploy'&&admin&&!remote&&!localOnly&&online.User!=='root'" ref="deploy" :id="online.ID" :token="token" :key="token" :principal="online.User+'@'+online.Address+' · '+online.Port"/>
   <SiteConfig v-if="visible&&pane==='config'&&admin&&!remote&&!localOnly&&online.User!=='root'" ref="config" :id="online.ID" :token="token" :key="token" :relaxed="relaxed" :principal="online.User+'@'+online.Address+' · '+online.Port"/>
   <ComposeDesk v-if="visible&&pane==='compose'&&!remote&&!localOnly&&online.User!=='root'" ref="compose" :id="online.ID" :token="token" :key="token" :relaxed="relaxed" :admin="admin" :principal="online.User+'@'+online.Address+' · '+online.Port"/>
   <FileDesk :principal="online.User+'@'+online.Address+' · '+online.Port" :remote="remote" :admin="admin" v-if="filesVisited" v-show="pane==='files'" :host="online.ID" :token="token" ref="fileDesk" :relaxed="relaxed" :key="String(relaxed&&admin)"/>
   <NetworkDesk v-if="visible&&pane==='network'" ref="network" :key="token" :id="online.ID" :token="token" :port="online.Port" :host="online.User+'@'+online.Address"/>
   <OpsDesk :relaxed="relaxed" :outcome="outcome" :remote="remote" :admin="admin" v-else-if="visible&&(opsKind(pane)||pane==='logs')" :memory="filters" ref="ops" :key="token+pane+source" :id="online.ID" :token="token" :kind="pane==='logs'?source:pane" :logs-only="pane==='logs'" :failed-only="failedOnly" @summary="serviceSummary" @source="read('logs',$event)"/>
   <pre v-else-if="pane==='disk'">{{reading?'正在读取…':text}}</pre>
   <ShellDesk :relaxed="relaxed" v-if="shellVisited" v-show="pane==='shell'" :id="online.ID" :token="token" :visible="visible&&pane==='shell'" @count="shellCount=$event"/>
  </section>
</main>
</template>
<style scoped>
@import './management-workspace.css';
.bar{flex-wrap:wrap}
.bar>div{min-width:0;overflow-wrap:anywhere}
.bar .elevated{border-color:#b88e55;background:#31291e;color:#ffd899}
.sudo{color:#ffd899;font-weight:600}
.bar button{white-space:nowrap}
nav .waiting{color:#c8ceff;box-shadow:inset 0 -2px #96a0ff}
</style>
