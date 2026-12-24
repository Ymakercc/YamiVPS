<script setup lang="ts">
import {computed,onMounted,ref} from 'vue'
import {Download,FileCheck2,FileText,Play,RefreshCw,RotateCcw,ShieldCheck,Square} from '@lucide/vue'
import {desk,useChange,type Plan} from './change'
import TextDiff from './TextDiff.vue'
const props=defineProps<{id:string,token:string,principal:string,relaxed?:boolean,admin?:boolean}>()
type Container={Name:string,Service:string,State:string,Health:string,Image:string,Ports:string,Caution:string,Reason:string}
type Project={Name:string,Folder:string,Update:string,Reason:string,Caution:string,Actions:string[]|null,Files:string[]|null,Env:string[]|null,Containers:Container[]}
type Step={Service:string,Image:string,Before:string,Change:string,Build:boolean}
type View=Plan&{Projects:Project[]|null,Steps:Step[]|null,Mounts:string[][]|null,Left:string[]|null,Warnings:string[]|null,Locked?:string,Version:string}
const {args,busy,error,notice,plan,left,run,show,abandon,apply,gone}=useChange<View>(props)
const names:Record<string,string>={composeStart:'启动项目',composeStop:'停止项目',composeRestart:'重启项目',composeUpdate:'更新项目',replace:'保存文件'}
const states:Record<string,string>={running:'运行中',exited:'已退出',created:'已创建',paused:'已暂停',restarting:'重启中',healthy:'健康',unhealthy:'不健康',starting:'检查中'}
const label=(s:string)=>Object.prototype.hasOwnProperty.call(states,s)?states[s]:s
const cautions:Record<string,string>={hostnet:'有容器使用服务器网络',privileged:'有容器拥有服务器特权',link:'有容器可能承载 SSH、VPN 或隧道'}
const projects=ref<Project[]>([]),loaded=ref(false),chosen=ref(''),file=ref<View>(),draft=ref(''),missing=ref<string[]>([])
const project=computed(()=>projects.value.find(p=>p.Name===chosen.value))
const running=(p:Project)=>p.Containers.filter(c=>c.State==='running').length
const base=(p:string)=>p.slice(p.lastIndexOf('/')+1)
const text=computed(()=>draft.value.replace(/\r?\n/g,file.value?.Old.includes('\r\n')?'\r\n':'\n'))
const dirty=computed(()=>!!file.value&&text.value!==file.value.Old)
function canLeave(){
 if(busy.value||plan.value||dirty.value){error.value='请先完成当前操作，或放弃修改。';return false}
 return true
}
defineExpose({canLeave})
async function list(){
 const v:View=await desk().Compose(...args(),{Op:'composeList'})
 if(gone())return
 projects.value=v.Projects??[];loaded.value=true
 if(!project.value)chosen.value=projects.value[0]?.Name??''
}
function refresh(){if(canLeave())void run('正在读取项目',async()=>{file.value=undefined;await list()})}
function pick(name:string){if(canLeave()){chosen.value=name;file.value=undefined;error.value='';notice.value=''}}
async function read(path:string){
 const v:View=await desk().Propose(...args(),{Op:'preview',Path:path})
 if(!gone()){file.value=v;draft.value=v.Old;missing.value=[]}
}
function open(path:string){if(canLeave())void run('正在读取 '+base(path),()=>read(path))}
function save(){
 const f=file.value,p=project.value
 if(!f||!p||!dirty.value||plan.value)return
 void run('正在检查语法',async()=>{
  const v:View=await desk().Compose(...args(),{Op:'composeCheck',Project:p.Name,Path:f.Path,Text:text.value})
  if(gone())return
  missing.value=v.Warnings??[]
  show(await desk().Propose(...args(),{Op:'replace',Path:f.Path,Version:f.Version,Text:text.value}))
 })
}
function propose(op:string,pull=false){
 const p=project.value
 if(!p||plan.value)return
 void run(op==='composeUpdate'?'正在检查语法并核对变化':'正在核对项目',async()=>{
  const v:View=await desk().Compose(...args(),{Op:op,Project:p.Name,Pull:pull})
  if(gone())return
  show(v)
  if(props.relaxed&&op!=='composeUpdate')await commit(v)
 })
}
async function commit(p:View){
 const saving=p.Op==='replace'
 try{await apply(p,names[p.Op]+(p.Op==='composeUpdate'?'。拉取镜像可能需要几分钟，请不要关闭':''))}
 catch(e){if(!saving&&!gone())await list().catch(()=>{});throw e}
 if(gone())return
 try{if(saving)await read(p.Path);else{file.value=undefined;await list()}}
 catch{error.value='刷新失败，请手动刷新。不需要重复操作。'}
 notice.value=saving?'已保存并备份原文件。更新项目后生效。':names[p.Op]+'已完成，容器状态已核对。'
}
onMounted(refresh)
</script>
<template>
<section class="tool compose">
 <div class="actionbar"><h2>Compose 项目</h2><i/><button :disabled="!!busy||!!plan||dirty" @click="refresh"><RefreshCw/>刷新项目</button></div>
 <p v-if="busy||notice" class="note good" role="status">{{busy||notice}}</p>
 <p v-if="error" role="alert" class="note warn">{{error}}</p>

 <section v-if="plan" class="panel">
  <h3><ShieldCheck/>{{names[plan.Op]}}　{{plan.Op==='replace'?base(plan.Path):chosen}}</h3>
  <small>{{principal}}{{admin?'　·　sudo → root':''}}</small>
  <template v-if="plan.Op==='replace'"><code>{{plan.Path}}</code><TextDiff :old="plan.Old" :next="plan.New"/>
   <p>语法检查通过。原文件会先备份，容器不受影响。</p></template>
  <template v-else-if="plan.Op==='composeUpdate'">
   <div v-if="plan.Mounts?.length" class="note warn" role="alert"><b>数据位置会变化</b><p v-for="m in plan.Mounts" :key="m[0]+m[1]" class="warn">{{m[0]}} 的 {{m[1]}}：{{m[2]}} → {{m[3]||'不再挂载'}}</p>原来的数据不会删除，但更新后的容器看不到它。</div>
   <table><thead><tr><th>服务</th><th>变化</th><th>镜像</th></tr></thead><tbody>
    <tr v-for="s in plan.Steps??[]" :key="s.Service"><td>{{s.Service}}</td><td>{{s.Change==='new'?'新建':s.Change?'配置有变化，会重建':'配置不变'}}</td><td><template v-if="s.Before&&s.Image&&s.Before!==s.Image">{{s.Before}} → </template>{{s.Image||'本地构建'}}<small v-if="s.Build">由服务器本地构建，这里不会重新构建。</small></td></tr></tbody></table>
   <p v-if="plan.Left?.length">文件里已没有这些服务，它们会保持原样：{{plan.Left.join('、')}}</p>
   <p>Compose 文件可以取得服务器的全部权限。数据卷不会删除，更新后的镜像不会自动退回旧版。</p>
  </template>
  <p v-else>操作期间相关服务会短暂中断，数据卷不会删除。</p>
  <p v-if="(plan.Warnings??missing).length" class="warn">这些变量没有值，会当作空白处理：{{(plan.Warnings??missing).join('、')}}</p>
  <div class="actionbar"><i/><button :disabled="!!busy" @click="abandon()">返回</button>
   <button class="primary" :disabled="!!busy||!left" @click="run('正在提交',()=>commit(plan!))">{{!left?'已过期，请返回重试':plan.Verify?'确认并验证 Windows Hello':'确认'+names[plan.Op]}}</button></div>
 </section>

 <div class="sheet" v-else>
  <aside class="list">
   <button v-for="p in projects" :key="p.Name" :aria-label="p.Name" :disabled="!!busy||dirty" :class="{selected:p.Name===chosen}" @click="pick(p.Name)">{{p.Name}}<small>{{running(p)}} / {{p.Containers.length}} 运行中</small></button>
   <p v-if="!busy&&!projects.length">{{loaded?'没有找到 Compose 项目。只显示已创建过容器的项目。':admin?'列表未加载':'列表未加载。当前账户不能访问 Docker 时，请开启管理员模式。'}}</p>
  </aside>
  <section v-if="project">
   <div class="actionbar"><h3>{{project.Name}}</h3><i/>
    <button v-if="project.Actions?.includes('composeStart')" :disabled="!!busy||dirty" @click="propose('composeStart')"><Play/>全部启动</button>
    <button v-if="project.Actions?.includes('composeStop')" :disabled="!!busy||dirty" @click="propose('composeStop')"><Square/>全部停止</button>
    <button v-if="project.Actions?.includes('composeRestart')" :disabled="!!busy||dirty" @click="propose('composeRestart')"><RotateCcw/>全部重启</button></div>
   <code>{{project.Folder}}</code>
   <p v-if="project.Reason" class="warn">{{project.Reason}}</p>
   <p v-else-if="project.Caution" class="warn">{{cautions[project.Caution]}}，每次操作都需验证 Windows Hello。</p>
   <template v-if="file">
    <h3><FileText/>{{base(file.Path)}}</h3>
    <p v-if="file.Locked" class="warn">{{file.Locked}}</p>
    <textarea v-model="draft" aria-label="文件内容" spellcheck="false" :readonly="!!file.Locked" :disabled="!!busy" maxlength="1048576"/>
    <div class="actionbar"><i/><button :disabled="!!busy" @click="file=undefined;draft='';error=''">{{dirty?'放弃修改':'关闭'}}</button><button class="primary" :disabled="!!busy||!dirty||!text||!!file.Locked" @click="save"><FileCheck2/>检查并查看差异</button></div>
   </template>
   <template v-else>
    <table><thead><tr><th>容器</th><th>状态</th><th>镜像与端口</th></tr></thead><tbody>
     <tr v-for="c in project.Containers" :key="c.Name"><td>{{c.Service}}<small>{{c.Name}}</small></td><td :class="c.State==='running'&&c.Health!=='unhealthy'?'good':'warn'">{{label(c.State)}}<small v-if="states[c.Health]">{{label(c.Health)}}</small></td><td>{{c.Image}}<small>{{c.Ports}}</small></td></tr></tbody></table>
    <div class="actionbar"><button v-for="f in project.Files??[]" :key="f" :title="f" :disabled="!!busy" @click="open(f)"><FileText/>{{base(f)}}</button>
     <button v-for="f in project.Env??[]" :key="f" :title="f+'，可能含有密码'" :disabled="!!busy" @click="open(f)"><FileText/>{{base(f)}}</button></div>
    <p v-if="project.Update" class="warn">{{project.Update}}</p>
    <div v-else class="actionbar"><button class="primary" :disabled="!!busy" @click="propose('composeUpdate',true)"><Download/>拉取镜像并更新</button><button :disabled="!!busy" @click="propose('composeUpdate')">只应用配置</button></div>
    <small>更新前会列出变化。环境文件可能含有密码，点击后才会读取。</small>
   </template>
  </section>
  <section v-else><h3>选择一个项目</h3><p>可以整体启停项目，编辑 Compose 文件和 .env，再拉取镜像并更新。</p></section>
 </div>
</section>
</template>
<style scoped>
@import './tool-desk.css';
</style>
