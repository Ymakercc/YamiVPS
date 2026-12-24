<script setup lang="ts">
import {computed,onMounted,ref} from 'vue'
import {FileCheck2,History,Plus,Power,RefreshCw,RotateCcw,ShieldCheck} from '@lucide/vue'
import {desk,size,useChange,type Copy,type Plan} from './change'
import {domain,fields,readForm,template,writeField} from './siteForm'
import TextDiff from './TextDiff.vue'
const props=defineProps<{id:string,token:string,principal:string,admin?:boolean,relaxed?:boolean}>()
type Row={Path:string,Link:string,Enabled:boolean,Loaded:boolean,Fixed:boolean}
type View=Plan&{Sites:Row[]|null,Broken:string,Running:boolean,Folder:string,Body:string,Locked:string,Version:string,Copies:Copy[]|null}
const {args,busy,error,notice,plan,left,run,show,abandon,apply,gone}=useChange<View>(props)
const names:Record<string,string>={siteEdit:'保存站点',siteUndo:'恢复历史版本',siteNew:'新建站点',siteEnable:'启用站点',siteDisable:'停用站点',siteReload:'重载 Nginx'}
const sites=ref<Row[]>([]),state=ref<View>(),selected=ref(''),view=ref<View>(),draft=ref(''),copies=ref(false),waiting=ref(false)
const making=ref(false),kind=ref<'proxy'|'static'>('proxy'),host=ref(''),target=ref('')
const row=computed(()=>sites.value.find(r=>r.Path===selected.value))
const base=(p:string)=>p.slice(p.lastIndexOf('/')+1)
const groups=computed(()=>[true,false].map(on=>({on,rows:sites.value.filter(r=>r.Enabled===on)})).filter(g=>g.rows.length))
const text=computed(()=>draft.value.replace(/\r?\n/g,view.value?.Body.includes('\r\n')?'\r\n':'\n'))
const dirty=computed(()=>!!view.value&&text.value!==view.value.Body)
const form=computed(()=>view.value?.Locked?undefined:readForm(draft.value))
const domains=computed(()=>host.value.trim().toLowerCase().split(/\s+/).filter(Boolean))
const ready=computed(()=>domains.value.length>0&&domains.value.every(d=>domain.test(d))&&(kind.value==='proxy'?/^[1-9]\d{0,4}$/.test(target.value)&&+target.value<65536:/^\/[A-Za-z0-9._\/-]+$/.test(target.value)&&!target.value.includes('..')))
function canLeave(){
 if(busy.value||plan.value||dirty.value||making.value){error.value='请先完成当前操作，或放弃修改。';return false}
 return true
}
defineExpose({canLeave})
async function list(){
 const v:View=await desk().Site(...args(),{Op:'siteList'})
 if(!gone()){state.value=v;sites.value=v.Sites??[]}
}
async function read(path:string){
 selected.value=path;view.value=undefined;copies.value=false
 const v:View=await desk().Site(...args(),{Op:'siteRead',Path:path})
 if(!gone()){view.value=v;draft.value=v.Body}
}
function refresh(){if(canLeave())void run('正在读取站点',async()=>{await list();if(row.value)await read(selected.value);else{selected.value='';view.value=undefined}})}
function pick(path:string){if(canLeave())void run('正在读取 '+base(path),()=>read(path))}
function edit(f:typeof fields[number],input:HTMLInputElement){
 const value=input.value.trim()
 error.value=''
 if(!value||f.pattern.test(value)){draft.value=writeField(draft.value,f.key,value);return}
 input.value=form.value?.values[f.key].value??''
 error.value='「'+f.title+'」的内容不正确，没有修改。'
}
function create(){
 if(!ready.value||!state.value)return
 const path=state.value.Folder+'/'+domains.value[0].replace('*.','wildcard.')+(state.value.Folder.endsWith('conf.d')?'.conf':'')
 propose({Op:'siteNew',Path:path,Text:template(kind.value,domains.value,target.value)})
}
function propose(req:{Op:string,Path?:string,Text?:string,Version?:string,Ref?:string}){
 if(plan.value)return
 void run('正在核对',async()=>{
  const p:View=await desk().Site(...args(),req)
  if(gone())return
  show(p)
  // Balanced mode keeps one page: the differences before a file is replaced.
  if(props.relaxed&&!['siteEdit','siteUndo'].includes(req.Op))await commit(p)
 })
}
async function commit(p:View){
 await apply(p,names[p.Op])
 if(gone())return
 waiting.value=p.Op!=='siteReload'
 making.value=false
 const done=p.Op==='siteReload'?'Nginx 已采用新配置。':p.Op==='siteNew'&&!state.value?.Folder.endsWith('conf.d')?'站点已新建，启用后才会生效。':names[p.Op]+'已完成，配置检查通过。重载后生效。'
 if(p.Op==='siteNew'&&!state.value?.Folder.endsWith('conf.d'))waiting.value=false
 try{
  const link=row.value?.Link
  await list()
  const next=p.Op==='siteReload'?selected.value:p.Path
  const now=sites.value.find(r=>r.Path===next)??sites.value.find(r=>r.Path===next+'.disabled'||r.Path+'.disabled'===next)??sites.value.find(r=>!!link&&r.Link===link)
  if(p.Op!=='siteReload'||!dirty.value){if(now)await read(now.Path);else{selected.value='';view.value=undefined}}
 }catch{error.value='列表刷新失败，请手动刷新。不需要重复操作。'}
 notice.value=done
}
onMounted(refresh)
</script>
<template>
<section class="tool config">
 <div class="actionbar"><h2>Nginx 站点</h2><i/>
  <button :disabled="!!busy||!!plan||dirty||making||!state" @click="making=true"><Plus/>新建站点</button>
  <button :disabled="!!busy||!!plan||dirty" @click="refresh"><RefreshCw/>刷新站点</button>
  <button :class="{primary:waiting}" :disabled="!!busy||!!plan||!state?.Running||!!state?.Broken" @click="propose({Op:'siteReload'})"><RotateCcw/>重载 Nginx</button>
 </div>
 <p v-if="busy||notice" class="note good" role="status">{{busy||notice}}</p>
 <p v-if="error" role="alert" class="note warn">{{error}}</p>
 <p v-if="state?.Broken" class="note warn">当前配置没有通过 Nginx 检查，修正前不能重载：{{state.Broken}}</p>
 <p v-else-if="state&&!state.Running" class="note warn">Nginx 没有运行，请在「服务状态」页启动。</p>

 <section v-if="plan" class="panel">
  <h3><ShieldCheck/>{{names[plan.Op]}}</h3>
  <small>{{principal}}{{admin?'　·　sudo → root':''}}</small><code v-if="plan.Path">{{plan.Path}}</code>
  <TextDiff v-if="['siteEdit','siteUndo','siteNew'].includes(plan.Op)" :old="plan.Old" :next="plan.New"/>
  <p v-if="plan.Op==='siteReload'">先检查整套配置，通过后重载。已有连接不会中断。</p>
  <p v-else>先备份并写入，再检查整套配置，出错时自动恢复。检查只需片刻，如果 Nginx 恰好在这时重启，可能读到未通过检查的内容。重载前网站继续使用当前配置。</p>
  <div class="actionbar"><i/><button :disabled="!!busy" @click="abandon()">返回</button>
   <button class="primary" :disabled="!!busy||!left" @click="run('正在提交',()=>commit(plan!))">{{!left?'已过期，请返回重试':plan.Verify?'确认并验证 Windows Hello':'确认'+names[plan.Op]}}</button></div>
 </section>

 <form v-else-if="making" class="panel" @submit.prevent="create">
  <h3>新建站点</h3>
  <div class="actionbar"><button type="button" :class="{selected:kind==='proxy'}" :aria-pressed="kind==='proxy'" @click="kind='proxy';target=''">反向代理</button><button type="button" :class="{selected:kind==='static'}" :aria-pressed="kind==='static'" @click="kind='static';target=''">静态网站</button></div>
  <div class="form">
   <label>域名<input v-model="host" aria-label="域名" placeholder="example.com www.example.com" :disabled="!!busy" autocomplete="off" spellcheck="false"/></label>
   <label v-if="kind==='proxy'">本机服务端口<input v-model="target" aria-label="本机服务端口" placeholder="3000" :disabled="!!busy" inputmode="numeric" autocomplete="off"/></label>
   <label v-else>网站目录<input v-model="target" aria-label="网站目录" placeholder="/var/www/example" :disabled="!!busy" autocomplete="off" spellcheck="false"/></label>
  </div>
  <p>{{kind==='proxy'?'把域名的访问转发到服务器本机的服务，支持 WebSocket。':'直接提供目录中的网页，默认首页为 index.html。'}}使用 80 端口，不申请证书。新建后可以编辑全部内容。</p>
  <div class="actionbar"><i/><button type="button" :disabled="!!busy" @click="making=false;error=''">返回</button><button type="submit" class="primary" :disabled="!!busy||!ready">新建</button></div>
 </form>

 <div class="sheet" v-else>
  <aside class="list">
   <template v-for="g in groups" :key="String(g.on)"><small>{{g.on?'已启用':'未启用'}}</small>
    <button v-for="r in g.rows" :key="r.Path" :title="r.Path" :aria-label="base(r.Path)" :disabled="!!busy||dirty" :class="{selected:r.Path===selected}" @click="pick(r.Path)">{{base(r.Path)}}<small v-if="r.Enabled&&!r.Loaded&&!state?.Broken" class="warn">Nginx 没有读取此文件</small></button></template>
   <p v-if="!busy&&!sites.length">{{state?'没有站点，可以新建一个。':'列表未加载'}}</p>
  </aside>
  <section v-if="view">
   <div class="actionbar"><h3>{{base(selected)}}</h3><i/>
    <button v-if="row&&!row.Fixed" :disabled="!!busy||dirty" @click="propose({Op:row.Enabled?'siteDisable':'siteEnable',Path:selected})"><Power/>{{row.Enabled?'停用':'启用'}}</button>
    <button :disabled="!!busy||dirty" :aria-pressed="copies" @click="copies=!copies"><History/>历史版本</button></div>
   <code>{{selected}}</code>
   <p v-if="view.Locked" class="warn">{{view.Locked}}</p>
   <template v-if="copies">
    <p>保存和恢复前自动备份，最多保留 20 份，与文件管理共用。</p><p v-if="!view.Copies?.length">暂无历史版本。</p>
    <div v-for="c in view.Copies??[]" :key="c.Slot" class="actionbar"><small>{{new Date(c.At).toLocaleString()}}　{{size(c.Size)}}</small><i/>
     <button :disabled="!!busy||!!view.Locked" @click="propose({Op:'siteUndo',Path:selected,Version:view.Version,Ref:c.Slot})"><RotateCcw/>恢复此版本</button></div>
   </template>
   <template v-else>
    <div class="form" v-if="form">
     <label v-for="f in fields" :key="f.key">{{f.title}}<input :aria-label="f.title" :value="form.values[f.key].value" :disabled="!!busy" autocomplete="off" spellcheck="false" @change="edit(f,$event.target as HTMLInputElement)"/><small>{{f.hint}}</small></label>
    </div>
    <textarea v-model="draft" aria-label="站点配置" spellcheck="false" :readonly="!!view.Locked" :disabled="!!busy" maxlength="1048576"/>
    <p v-if="row&&!row.Enabled">此站点未启用，保存时的检查不包含它，启用时会再次检查。</p>
    <div class="actionbar"><i/><button v-if="dirty" :disabled="!!busy" @click="draft=view.Body;error=''">放弃修改</button>
     <button class="primary" :disabled="!!busy||!dirty||!text||!!view.Locked" @click="propose({Op:'siteEdit',Path:selected,Version:view.Version,Text:text})"><FileCheck2/>查看差异</button></div>
   </template>
  </section>
  <section v-else><h3>选择一个站点</h3><p>列出 conf.d、sites-available 和 sites-enabled 中的站点，任何写法都能打开。简单站点会同时显示表单。</p><p>保存时用 nginx -t 检查整套配置，出错自动恢复，并显示出错的行。</p></section>
 </div>
</section>
</template>
<style scoped>
@import './tool-desk.css';
</style>
