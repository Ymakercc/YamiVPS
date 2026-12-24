<script setup lang="ts">
import {computed, onBeforeUnmount, onMounted, ref} from 'vue'
import {RefreshCw, ShieldCheck, Plus, X, ArrowRight} from '@lucide/vue'
const props=defineProps<{id:string,token:string,principal:string,admin?:boolean}>()
const api=()=>(window as any).go.main.FileDesk
const target=()=>[props.id,props.token]
const modes=[['deployOne','新建容器'],['deployStack','Compose 部署'],['deployPull','镜像'],['deployVolume','数据卷']]
const mode=ref('deployOne'),name=ref(''),image=ref('')
const images=ref<string[]>([]),volumes=ref<string[]>([])
const fresh=()=>({Name:'web',Image:'',Host:'',Target:'',Volume:''})
const rows=ref([fresh()])
type Review={Summary:string,Hash:string,Ticket:string,Until:number}
const review=ref<Review>(),confirmed=ref(false),busy=ref(''),error=ref(''),notice=ref(''),now=ref(Date.now())
const left=computed(()=>Math.max(0,Math.ceil(((review.value?.Until||0)-now.value)/1000)))
const stack=computed(()=>mode.value==='deployStack')
const create=computed(()=>stack.value||mode.value==='deployOne')
const ready=ref(false),helper=ref('')
const helperReady=computed(()=>!!helper.value&&images.value.includes(helper.value))
function prepareHelper(){
 if(!ready.value||!helper.value||helperReady.value||mode.value!=='deployVolume')return
 switchTo('deployPull')
 image.value=helper.value
}
const label=/^[a-z][a-z0-9-]{0,23}$/
const valid=computed(()=>{
 if(!ready.value)return false
 if(mode.value==='deployPull') return /^(?!localhost\/|library\/)(?:[a-z0-9]+(?:[-_][a-z0-9]+)*\/)?[a-z0-9]+(?:[-_][a-z0-9]+)*@sha256:[0-9a-f]{64}$/.test(image.value)&&!images.value.includes(image.value)
 if(!label.test(name.value))return false
 if(!create.value)return helperReady.value&&!volumes.value.includes('yv-'+name.value)
 const taken=new Set<string>()
 return rows.value.every(r=>{
  if(!label.test(r.Name)||!images.value.includes(r.Image)||r.Volume&&!volumes.value.includes(r.Volume))return false
  if(r.Host||r.Target){
   if(!/^[1-9]\d{0,4}$/.test(r.Host)||!/^[1-9]\d{0,4}$/.test(r.Target)||+r.Host<1024||+r.Host>65535||+r.Target>65535||+r.Target===22)return false
  }
  for(const key of ['n'+r.Name,r.Host&&'p'+r.Host,r.Volume&&'v'+r.Volume]){
   if(!key)continue
   if(taken.has(key))return false
   taken.add(key)
  }
  return true
 })
})
const short=(ref:string)=>ref.split('@')[0]+'  ·  '+ref.split(':')[1]?.slice(0,12)
let disposed=false,timer=0
function canLeave(){
 if(review.value||busy.value){error.value='请先放弃计划或等待操作结束。';return false}
 return true
}
defineExpose({canLeave})
function reset(){
 rows.value=[fresh()];image.value='';name.value='';confirmed.value=false
}
function switchTo(key:string){
 if(key===mode.value||!canLeave())return
 if(!(create.value&&['deployOne','deployStack'].includes(key)))reset()
 else if(key==='deployOne')rows.value=rows.value.slice(0,1)
 mode.value=key;error.value='';notice.value=''
}
async function run(text:string,fn:()=>Promise<void>){
 if(disposed||busy.value)return
 error.value='';notice.value='';busy.value=text
 try{await fn()}catch(e){if(!disposed)error.value=String(e).replace(/^Error: ?/,'')}
 finally{busy.value=''}
}
async function inventory(){
 ready.value=false;images.value=[];volumes.value=[]
 const r=await api().Deploy(...target(),{Op:'deployList'})
 if(disposed)return
 helper.value=r.Helper||'';images.value=r.Images||[];volumes.value=r.Volumes||[];ready.value=true
}
function load(){if(canLeave())void run('正在核对 Docker 资源',inventory)}
function plan(){
 if(!valid.value||review.value)return
 const draft={Op:mode.value,Name:name.value,Image:image.value,Services:create.value?rows.value.map(r=>({...r,Host:+r.Host,Target:+r.Target})):[]}
 void run('正在核对镜像、端口和卷',async()=>{
  const result=await api().Deploy(...target(),draft)
  if(!disposed){review.value=result;confirmed.value=false;now.value=Date.now()}
 })
}
function abandon(lost=false){
 if(!review.value||busy.value)return
 review.value=undefined;confirmed.value=false
 void run('正在撤销计划',async()=>{await api().Cancel(...target());if(lost)error.value='已取消核对，请重新生成计划。'})
}
function blur(){abandon(true)}
function apply(){
 const p=review.value
 if(!p||!left.value||!confirmed.value)return
 void run('请在本机完成验证，提交后等待 Docker 回执',async()=>{
  ready.value=false
  try{await api().Apply(...target(),p.Ticket)}
  finally{review.value=undefined;confirmed.value=false}
  if(disposed)return
  reset()
  notice.value=create.value?'已核实容器启动和端口映射，请在 Docker 页检查运行状态。':mode.value==='deployVolume'?'已初始化新卷，UID 65532 读写核验通过。':'已完成并核实。'
  try{await inventory()}catch{error.value='刷新失败，请手动刷新核对，勿重复提交。'}
 })
}
onMounted(()=>{window.addEventListener('blur',blur);timer=window.setInterval(()=>{now.value=Date.now();if(review.value&&!left.value)abandon(true)},500);load()})
onBeforeUnmount(()=>{disposed=true;clearInterval(timer);window.removeEventListener('blur',blur);if(busy.value||review.value)void api().Cancel(...target()).catch(()=>{})})
</script>
<template>
<section class="deploy">
 <header><div><h2>Docker 部署</h2><small>{{principal}}{{admin?'　·　sudo':''}}</small></div><button :disabled="!!busy||!!review" @click="load"><RefreshCw/>刷新资源</button></header>
 <div class="modes"><button v-for="[key,title] in modes" :key="key" :aria-pressed="mode===key" :disabled="!!busy||!!review" @click="switchTo(key)">{{title}}<small v-if="!['deployOne','deployStack'].includes(key)"> {{key==='deployPull'?images.length:volumes.length}}</small></button></div>
 <p role="status" v-if="busy||notice" class="good">{{busy||notice}}</p>
 <p role="alert" v-if="error">{{error}} {{!ready?'请先刷新资源再继续。':''}}</p>
 <article v-if="review" class="review">
  <h3>部署前核对　·　{{left}} 秒</h3>
  <pre>{{review.Summary}}</pre><small>计划 SHA-256　{{review.Hash}}</small>
  <p v-if="create">容器可访问外网和同桥服务，挂载的卷可能被修改。只发布到服务器回环地址。启动失败时可能保留部分资源，不会自动删除。</p>
  <p v-else>{{mode==='deployPull'?'服务器将访问 Docker Hub 并占用磁盘空间。固定摘要不能证明来源可信。':'中断时可能留下辅助容器和未完成的卷。请核对结果，不要手动重启辅助容器。'}}</p>
  <label class="check"><input type="checkbox" :disabled="!!busy" v-model="confirmed"/>我已核对目标和来源，并暂停其他部署</label>
  <footer><button :disabled="!!busy" @click="abandon()">放弃计划</button><button class="go" :disabled="!!busy||!left||!confirmed" @click="apply"><ShieldCheck/>确认并验证 Windows Hello</button></footer>
 </article>
 <fieldset v-else :disabled="!!busy||!ready">
  <template v-if="create">
   <p>{{stack?'使用 Compose v2 检查模板，按服务顺序创建并启动，最多 4 项。':'仅新建并启动，不替换已有容器。'}} 每项使用 bridge 网络、只读根目录、UID 65532、256 MiB 内存和 0.5 CPU。</p>
   <label>项目名称<input maxlength="24" placeholder="例如 demo，小写字母开头，可用数字和短横线" v-model.trim="name"/></label>
   <p v-if="!images.length">还没有可用的摘要镜像。请先从「镜像」拉取可信镜像。</p>
   <article v-for="(r,i) in rows" :key="i">
    <header><strong>{{name&&r.Name?'yv-'+name+'-'+r.Name:'服务 '+(i+1)}}</strong><button v-if="rows.length>1" @click="rows.splice(i,1)"><X/>移除此项</button></header>
    <div class="pair"><label>服务名<input v-model.trim="r.Name" maxlength="24"/></label><label>服务器镜像<select v-model="r.Image"><option value="">选择镜像</option><option v-for="ref in images" :value="ref" :title="ref" :key="ref">{{short(ref)}}</option></select></label></div>
    <div class="ports"><label>服务器 TCP 端口<input v-model.trim="r.Host" maxlength="5" inputmode="numeric" placeholder="1024 – 65535"/></label><label>容器端口<input v-model.trim="r.Target" maxlength="5" inputmode="numeric" placeholder="例如 8080"/></label><label>数据卷 · /data<select v-model="r.Volume"><option value="">不挂载</option><option v-for="vol in volumes" :key="vol">{{vol}}</option></select></label></div>
    <small>仅绑定 127.0.0.1。两个端口均留空则不发布，不影响启停。</small>
    <small v-if="r.Volume">独占挂载，不复制镜像内容。旧卷可能不可写，请勿使用初始化结果待核对的卷。</small>
   </article>
   <button v-if="stack" :disabled="rows.length>=4" @click="rows.push({...fresh(),Name:''})"><Plus/>添加服务</button>
  </template>
  <template v-else-if="mode==='deployPull'">
   <p>仅支持 Docker Hub 公开镜像。请从可信发布者获取完整摘要，官方镜像使用短名。</p>
   <label>镜像及 SHA-256 摘要<input v-model.trim="image" maxlength="160" placeholder="组织/镜像@sha256:64 位小写十六进制摘要"/></label>
  </template>
  <template v-else>
   <p>新卷将由断网的 BusyBox 辅助容器初始化。仅修改新空卷的根目录，权限为 0700，供 UID 65532 读写。已有卷保持原样。空闲列表仅表示当前没有挂载，结果待核对的卷请勿部署。</p>
   <article v-if="ready&&!helperReady"><strong>请先准备初始化镜像</strong>
    <p>需要指定摘要的 BusyBox。下方按钮只填写镜像信息，拉取和创建卷需要分别确认。</p>
    <button type="button" :disabled="!helper" @click="prepareHelper">前往镜像页核对<ArrowRight/></button>
   </article>
   <label>数据卷名称 · 自动添加 yv- 前缀<input v-model.trim="name" maxlength="24" placeholder="例如 app-data"/></label>
  </template>
  <footer><button class="go" :disabled="!valid" @click="plan">{{create?'预览部署':mode==='deployPull'?'预览拉取':'预览创建'}}<ArrowRight/></button></footer>
  <template v-if="!create"><h3>{{mode==='deployPull'?'可选镜像':'空闲专用卷'}}</h3>
   <pre v-for="line in (mode==='deployPull'?images:volumes)" :key="line">{{line}}</pre>
   <p v-if="!(mode==='deployPull'?images:volumes).length">暂无可用资源</p>
  </template>
 </fieldset>
</section>
</template>
<style scoped>
.deploy{max-width:960px;margin:auto;color:#ebedf6;overflow-wrap:anywhere;padding-bottom:32px}
header,footer,.modes,button,.check{display:flex;align-items:center;gap:8px;flex-wrap:wrap}
header{justify-content:space-between}footer{justify-content:flex-end;margin:16px 0}
h2,h3{margin:0 0 6px;font-size:18px}h3{font-size:15px}
.modes{border-bottom:1px solid #323744;margin:16px 0;gap:4px}
button{padding:8px 12px;border:1px solid #373e4b;background:#222631;color:inherit;border-radius:6px}
button:enabled:hover{background:#373e51}button:disabled{opacity:.45}
.modes button{border:0;background:none;border-radius:0;border-bottom:2px solid transparent;color:#b6bfd1}
.modes [aria-pressed=true]{color:#cdd1ff;border-color:#9fa6ff}
button.go{background:#a3aaff;color:#10152a;font-weight:600}button.go:enabled:hover{background:#c0c6ff}
svg{height:15px;width:15px}
fieldset{border:0;margin:0;padding:0;min-width:0}
article,pre{border:1px solid #333a48;border-radius:9px;padding:16px;background:#1b1f28;margin:14px 0}
article header{margin-bottom:10px}pre{white-space:pre-wrap;word-break:break-word;background:#13161d;line-height:1.8;font-size:13px;user-select:text}
small,p{display:block;color:#abb5c8;line-height:1.65;font-size:13px}
[role=alert]{color:#ffbc96}.good{color:#71dbbe}
label{display:grid;gap:6px;min-width:0;font-size:13px;color:#c5cce1}
input,select{width:100%;min-width:0;box-sizing:border-box;height:36px;border-radius:5px;border:1px solid #414759;background:#161a22;color:#eef1ff;padding:6px 9px}
.check{display:flex}.check input{width:16px;height:16px}
.pair,.ports{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,2fr);gap:12px;margin:12px 0}
.ports{grid-template-columns:1fr 1fr 1.4fr}
@media(max-width:1020px){.pair,.ports{grid-template-columns:repeat(2,minmax(0,1fr))}.ports label:last-child{grid-column:1/-1}}
</style>
