<script setup lang="ts">
import {computed,onMounted,onUnmounted,ref} from 'vue'
import {RefreshCw,FileText,Play,Square,RotateCw,Download,Plus,Search,Pause,ShieldCheck,Server,Cpu,X} from '@lucide/vue'
import {canManage,legacyRootNotice,type Shortcut,type Host,type Tab,type Action,bridge,date} from './types'
const p=defineProps<{host:Host,tab:Tab,pane:string,initial?:Shortcut}>()
const emit=defineEmits<{ask:[a:Action],error:[s:string]}>()
const id=p.host.ID,token=p.tab.Token
const docker=p.pane==='Docker',journal=p.pane==='日志'
const kinds:Record<string,string>={containers:'容器',images:'镜像',volumes:'卷',networks:'网络'}
const stateWords:Record<string,string>={running:'运行中',active:'运行中',inactive:'已停止',stopped:'已停止',exited:'已退出',failed:'失败',created:'已创建',enabled:'已启用',disabled:'已禁用',static:'静态',paused:'已暂停',activating:'启动中'}
type Item={id:string,name:string,status:string,extra:string,image:string,ports:string}
const rows=ref<Item[]>([]),active=ref<Item>(),area=ref('containers'),sub=ref('详情'),query=ref(''),group=ref('全部')
const busy=ref(false),error=ref(''),details=ref(''),command=ref(''),at=ref(0),dialog=ref(''),name=ref(''),exported=ref(''),snapshot=ref(''),follow=ref(false)
const form=ref<Shortcut>(p.initial?{...p.initial}:{ID:'',Host:id,Name:'',Kind:'journal',Target:'',Lines:100,Level:'',Period:''})
const running=(s:string)=>s==='running'||s==='active'
const visible=computed(()=>rows.value.filter(x=>(x.name+' '+x.image).toLowerCase().includes(query.value.toLowerCase())&&(group.value==='全部'||group.value==='运行中'&&running(x.status)||group.value==='失败'&&x.status==='failed'||group.value==='已停止'&&!running(x.status)&&x.status!=='failed')))
const canChange=computed(()=>canManage(p.host)&&!!active.value&&(docker?p.host.ContainerAccess:p.host.ServiceAccess)?.split(',').map(s=>s.trim()).includes(active.value.name))
const body=computed(()=>journal&&query.value?details.value.split('\n').filter(s=>s.toLowerCase().includes(query.value.toLowerCase())).join('\n'):details.value)
let alive=true,timer=0
async function perform(fn:()=>Promise<void>){
 if(busy.value||p.tab.Status!=='在线')return
 busy.value=true;error.value=''
 try{await fn()}catch(e){if(alive){error.value=String(e);follow.value=false}}
 finally{busy.value=false}
}
function fetchQuery(kind:string,target=''){
 const q={...form.value,Kind:kind,Target:target}
 const saved=p.initial
 // User-edited filters are a new manual query, not the stored shortcut.
 if(saved && (kind!==saved.Kind||target!==saved.Target||q.Lines!==saved.Lines||q.Level!==saved.Level||q.Period!==saved.Period)){
   q.ID='';q.Name=''
 }
 return bridge().InspectResource(id,token,q)
}
function result(r:{Text:string,Command:string,At:number}){details.value=r.Text;at.value=r.At;command.value=r.Command}
function load(){
 perform(async()=>{
  if(journal){result(await fetchQuery(form.value.Kind,form.value.Target));return}
  const prev=active.value?.id
  if(docker){
   const r=await fetchQuery(area.value)
   if(area.value!=='containers'){result(r);return}
   rows.value=r.Text.split('\n').flatMap((s:string)=>{
     const [key,name,image,status,extra,ports]=s.split('|')
     if(!/^[a-f0-9]{64}$/.test(key)||!name||!status)return []
     return [{id:key,name,image,status,extra,ports}]
   })
  }else{
   const units=await fetchQuery('units'),enabled=await fetchQuery('enabled')
   const services=new Map<string,Item>()
   for(const s of units.Text.split('\n')){
     const [name,,status,substate,...desc]=s.trim().replace(/^●\s*/,'').split(/\s+/)
     if(!name?.endsWith('.service')||!status)continue
     services.set(name,{id:name,name,status,extra:'—',image:desc.join(' '),ports:substate})
   }
   for(const s of enabled.Text.split('\n')){
     const [name,extra]=s.trim().split(/\s+/)
     if(!name?.endsWith('.service')||!extra)continue
     const row=services.get(name)||{id:name,name,status:'未加载',extra:'',image:'',ports:''}
     row.extra=extra;services.set(name,row)
   }
   rows.value=Array.from(services.values())
  }
  at.value=Date.now()
  active.value=rows.value.find(x=>x.id===prev)||visible.value[0]
  details.value='';command.value=''
  if(active.value)await detail(active.value,sub.value)
 })
}
async function detail(x:Item,tab:string){
 active.value=x;sub.value=tab;details.value='';command.value=''
 const kind=tab==='日志'?(docker?'containerLogs':'journal'):(docker?'stats':'service')
 form.value.Kind=kind;form.value.Target=x.id
 if(docker&&tab==='详情'){
   details.value='容器名称　'+x.name+'\n镜像　　　'+x.image+'\n运行状态　'+x.extra+'\n端口映射　'+(x.ports||'—')+'\n完整 ID　 '+x.id
 }else result(await fetchQuery(kind,x.id))
}
function pick(x:Item,tab='详情'){perform(()=>detail(x,tab))}
function switchArea(k:string){if(busy.value)return;area.value=k;command.value='';details.value='';load()}
function request(action:string){
 if(!active.value||!canChange.value)return
 emit('ask',{Kind:docker?'container':'service',Action:action,Target:active.value.id})
}
async function preview(){
 follow.value=false;snapshot.value=body.value
 await perform(async()=>{exported.value=await bridge().PreviewExport(id,token,snapshot.value);dialog.value='导出脱敏摘要'})
}
function save(){
 perform(async()=>{
   const exportMode=dialog.value==='导出脱敏摘要'
   if(exportMode)await bridge().ExportLog(id,token,snapshot.value,exported.value)
   else await bridge().SaveShortcut(id,token,{...form.value,Name:name.value})
   dialog.value=''
   emit('error',exportMode?'已保存脱敏摘要':'已保存')
 })
}
function template(){
 follow.value=false;exported.value='';name.value=(active.value?.name||form.value.Target||'系统')+' · '+(form.value.Kind==='service'?'状态':'最近 '+form.value.Lines+' 条')
 dialog.value='新建快捷命令'
}
function reload(){if(alive)load()}
defineExpose({reload})
onMounted(()=>{load();timer=window.setInterval(()=>{if(follow.value&&!dialog.value&&!busy.value&&journal)load()},5000)})
onUnmounted(()=>{alive=false;clearInterval(timer)})
</script>
<template>
<section class="manager remote">
 <div class="bar manager-head">
  <template v-if="docker"><button v-for="(label,k) in kinds" :class="{chosen:k===area}" :disabled="busy" @click="switchArea(String(k))">{{label}} {{k==='containers'?'('+rows.length+')':''}}</button></template>
  <template v-else-if="!journal"><Server/> 系统服务 <button v-for="g in ['全部','运行中','已停止','失败']" :class="{chosen:g===group}" @click="group=g">{{g}}</button></template>
  <template v-else><FileText/> {{form.Kind==='service'?'服务详情':form.Kind==='containerLogs'?'容器日志':'系统日志'}}
    <select v-if="form.Kind==='journal'" v-model="form.Period" @change="load" :disabled="busy"><option value="">全部时间</option><option value="hour">最近 1 小时</option><option value="day">最近 24 小时</option><option value="boot">本次启动</option></select>
    <select v-if="form.Kind==='journal'" v-model="form.Level" @change="load" :disabled="busy"><option value="">所有级别</option><option value="err">错误及以上</option><option value="warning">警告及以上</option><option value="info">信息及以上</option></select>
    <select v-if="form.Kind!=='service'" v-model.number="form.Lines" @change="load" :disabled="busy"><option v-for="n in [25,50,100,200,500]" :value="n">{{n}} 行</option></select>
  </template>
  <span class="grow"></span><input v-if="!docker||area==='containers'" v-model="query" :placeholder="journal?'筛选当前结果':docker?'搜索容器或镜像':'搜索服务或描述'">
  <button v-if="journal" @click="follow=!follow"><Pause v-if="follow"/><Play v-else/>{{follow?'暂停':'跟随'}}</button>
  <button title="刷新" :disabled="busy" @click="load"><RefreshCw/></button>
 </div>
 <div v-if="journal" class="bar">
   <span>来源</span><input v-if="form.Kind==='journal'" placeholder="全部或指定 xxx.service" :disabled="busy" v-model.trim="form.Target" @keydown.enter="load"><span v-else class="ellipsis">{{form.Target}}</span>
   <button @click="load" :disabled="busy">查询</button><span class="grow"></span>
   <button @click="template"><Plus/>保存快捷命令</button><button :disabled="!body||busy" @click="preview"><Download/>脱敏导出</button>
 </div>
 <div class="notice" v-if="error">{{error}}</div>
 <div class="bar" v-if="busy">正在读取 {{host.Name}}…</div>
 <template v-if="journal||(docker&&area!=='containers')">
   <div class="bar" v-if="command"><code class="ellipsis">{{command}}</code><span class="grow"/><small>{{date(at)}}</small></div>
   <pre class="logbody">{{body||(!busy&&!error?'暂无匹配数据':'')}}</pre>
 </template>
 <template v-else>
 <div class="scroll">
 <table><thead><tr><th>{{docker?'容器名称':'服务名称'}}</th><th v-if="docker">镜像</th><th>状态</th><th>{{docker?'健康与运行时间':'开机启动'}}</th><th>{{docker?'端口映射':'子状态'}}</th></tr></thead>
 <tbody>
 <tr v-for="x in visible" :key="x.id" :class="{selected:x.id===active?.id}" @click="pick(x)">
 <td><button :disabled="busy">{{x.name}}</button></td>
 <td v-if="docker">{{x.image}}</td>
 <td><i class="dot" :class="{green:running(x.status),gold:x.status==='failed'}"></i> {{stateWords[x.status]||x.status}}</td>
 <td>{{stateWords[x.extra]||x.extra}}</td><td>{{x.ports||'—'}}</td></tr>
 </tbody></table>
 <p class="hint muted" v-if="!visible.length&&!busy&&!error">暂无匹配项</p>
 </div>
 <div class="inspector" v-if="active&&visible.some(x=>x.id===active?.id)">
 <div class="bar"><b class="ellipsis">{{active.name}}</b><button v-for="part in (docker?['详情','日志','资源']:['详情','日志'])" :class="{chosen:sub===part}" :disabled="busy" @click="pick(active,part)">{{part}}</button><span class="grow"></span>
 <button v-if="!docker||sub==='日志'" :disabled="busy" @click="template"><Plus/>存为快捷命令</button>
 <button v-if="sub==='日志'" :disabled="!body||busy" @click="preview"><Download/>脱敏导出</button></div>
 <pre>{{details}}</pre>
 <div class="bar"><small class="ellipsis">{{host.Admin==='root'?legacyRootNotice:canChange?'单次授权 · '+host.Admin:'仅查询 · 未配置管理身份或不在允许名单'}}</small><span class="grow"></span>
 <button :disabled="busy||!canChange||running(active.status)" @click="request('start')"><Play/>启动</button>
 <button :disabled="busy||!canChange||!running(active.status)" @click="request('stop')"><Square/>停止</button>
 <button :disabled="busy||!canChange||!running(active.status)" @click="request('restart')"><RotateCw/>重启</button>
 </div></div>
 </template>
 <div v-if="dialog" class="backdrop" @keydown.esc.stop="dialog=''"><section class="dialog" role="dialog">
 <div class="dialoghead">{{dialog}}<button class="icon" @click="dialog=''"><X/></button></div>
 <div class="dialogbody">
 <div class="target-card"><ShieldCheck/><span>{{host.Name}} · {{host.User}}@{{host.Address}}</span></div>
 <template v-if="dialog==='新建快捷命令'">
 <label>名称<input v-model.trim="name" maxlength="48"></label>
 <div class="row"><label>目标<input :value="form.Target||'系统日志'" readonly></label><label v-if="form.Kind!=='service'">行数<input type="number" v-model.number="form.Lines" min="1" max="500"></label></div>
 <p>仅保存当前主机的固定查询和参数，保存时不会运行。</p>
 </template>
 <template v-else><p>仅保留时间与匹配到的状态词。主机、正文和其他字段已隐藏，保存内容如下。</p><pre class="export-preview">{{exported}}</pre></template>
 <div v-if="error" class="warn">{{error}}</div>
 <div class="actions"><button @click="dialog=''">取消</button><button class="primary" :disabled="busy" @click="save">{{dialog==='新建快捷命令'?'仅保存':'选择保存位置'}}</button></div>
 </div></section></div>
</section>
</template>
