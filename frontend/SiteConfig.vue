<script setup lang="ts">
import {computed, onBeforeUnmount,onMounted,ref} from 'vue'
import {ShieldCheck,RefreshCw,History,ArrowRight,FileCheck2} from '@lucide/vue'
const props=defineProps<{id:string,token:string,principal:string}>()
type View={Names:string[],Slot:string,Values:number[],Lines:number[],NewLines:number[],NewValues:number[],Ticket:string,Version:string,Path:string,Backup:string,Size:number,Hash:string,Until:number,Interrupted:boolean,Remaining:number}
const api=()=>(window as any).go.main.FileDesk
const args=()=>[props.id,props.token]
const meta=[
 {title:'请求体大小上限',key:'client_max_body_size',unit:'MiB',max:1024},
 {title:'连接保持时间',key:'keepalive_timeout',unit:'秒',max:300},
 {title:'请求体读取超时',key:'client_body_timeout',unit:'秒',max:300}
]
const names=ref<string[]>([]),selected=ref(''),view=ref<View>(),plan=ref<View>(),values=ref<number[]>([])
const error=ref(''),notice=ref(''),busy=ref(''),confirmed=ref(false),undo=ref(false),now=ref(Date.now())
const show=(i:number,x:number)=>x?x+' '+meta[i].unit:'继承上级'
const dirty=computed(()=>view.value&&values.value.some((v,i)=>v!==view.value!.Values[i]))
const valid=computed(()=>values.value.length===3&&values.value.every((v,i)=>Number.isInteger(v)&&v>=0&&v<=meta[i].max))
const left=computed(()=>Math.max(0,Math.ceil(((plan.value?.Until||0)-now.value)/1000)))
let disposed=false,timer=0
function canLeave(){
 if(busy.value||plan.value||dirty.value){error.value='请先完成核对或放弃本次修改。';return false}
 return true
}
defineExpose({canLeave})
async function run(label:string,f:()=>Promise<void>){
 if(disposed||busy.value)return
 error.value='';notice.value='';busy.value=label
 try{await f()}catch(e){if(!disposed)error.value=String(e).replace(/^Error: ?/,'')}
 finally{busy.value=''}
}
function reset(){values.value=[...(view.value?.Values||[])];confirmed.value=false;error.value=''}
async function read(name:string){
 selected.value=name;view.value=undefined;values.value=[]
 const item:View=await api().Site(...args(),{Op:'siteRead',Name:name})
 if(!disposed){view.value=item;reset()}
}
function load(){
 if(!canLeave())return
 void run('读取站点',async()=>{
  view.value=undefined;selected.value='';names.value=[]
  const list:View=await api().Site(...args(),{Op:'siteList'})
  if(!disposed)names.value=list.Names||[]
 })
}
function pick(name:string){if(canLeave())void run('检查语法与文件权限',()=>read(name))}
function preview(restore:boolean){
 const prev=view.value
 if(!prev||plan.value||!valid.value||(restore?(!prev.Slot||dirty.value):!dirty.value))return
 void run('核对版本与语法',async()=>{
  const req=restore?{Op:'siteUndo',Ref:prev.Slot}:{Op:'siteEdit',Body:values.value[0],Keepalive:values.value[1],Timeout:values.value[2]}
  const p:View=await api().Site(...args(),{...req,Name:selected.value,Version:prev.Version})
  if(disposed)return
  undo.value=restore;confirmed.value=false;now.value=Date.now();plan.value=p
 })
}
function abandon(lost=false){
 if(!plan.value||busy.value)return
 plan.value=undefined;confirmed.value=false
 void run('撤销本次确认',async()=>{await api().Cancel(...args());if(lost)error.value='已离开前台，请重新检查差异。'})
}
function blur(){abandon(true)}
function commit(){
 const p=plan.value
 if(!p||!left.value||!confirmed.value)return
 void run('请在本机核对目标并完成 Windows Hello',async()=>{
  try{await api().Apply(...args(),p.Ticket)}
  catch(e){view.value=undefined;throw Error(String(e).replace(/^Error: ?/,'')+' 请重新选择站点核对。本次预留备份编号 '+p.Backup.split('/').at(-2)+'。')}
  finally{plan.value=undefined;confirmed.value=false}
  if(disposed)return
  notice.value=(undo.value?'已恢复并核实文件。':'已保存并核实文件。')+'尚未重载 Nginx。'
  try{await read(selected.value)}catch{error.value='刷新失败，请重新读取。不要重复提交。'}
 })
}
onMounted(()=>{window.addEventListener('blur',blur);timer=window.setInterval(()=>now.value=Date.now(),500);load()})
onBeforeUnmount(()=>{disposed=true;clearInterval(timer);window.removeEventListener('blur',blur);if(busy.value||plan.value)void api().Cancel(...args()).catch(()=>{})})
</script>
<template>
<section class="config">
 <div class="headline"><h2>Nginx 站点配置</h2><button :disabled="!!busy||!!plan||!!dirty" @click="load"><RefreshCw/>刷新站点</button></div>
 <p>只调整已有静态站点的三个字段。保存前自动备份，保存后不会重载或重启服务。</p>
 <p v-if="busy||notice" class="notice" role="status">{{busy||notice}}</p>
 <p v-if="error" role="alert" class="warn">{{error}}</p>
 <div class="sheet" v-if="!plan">
  <aside><small>/etc/nginx/conf.d/</small>
   <button v-for="item in names" :key="item" @click="pick(item)" :disabled="!!busy||!!dirty" :class="{selected:item===selected}">{{item}}</button>
   <p v-if="!busy&&!names.length">暂无可选站点</p>
  </aside>
  <section v-if="view">
   <h3>{{selected}}</h3>
   <div class="field" v-for="(m,i) in meta" :key="m.key">
    <div><b>{{m.title}}</b><small>{{m.key}} · {{view.Lines[i]?'第 '+view.Lines[i]+' 行':'继承上级'}}</small></div>
    <label><input :aria-label="m.title" type="number" min="0" step="1" :max="m.max" v-model.number="values[i]" :disabled="!!busy"/>{{m.unit}}</label>
   </div>
   <p>大小范围 1–1024 MiB，时间范围 1–300 秒。填 0 会移除该项，使用上级设置。</p>
   <p v-if="!valid" class="warn">请填写范围内的整数，不能留空。</p>
   <p v-if="view.Interrupted" class="warn">上次保存回执不完整。请用原身份核实配置及恢复点，勿重复提交或重载。</p>
   <p v-if="view.Remaining<=1" class="warn">备份空间已达保留上限，暂停新修改。请保留备份。</p>
   <div class="buttons">
    <button v-if="view.Slot" :disabled="!!busy||!!dirty||!view.Remaining" @click="preview(true)"><History/>预览恢复</button>
    <button v-if="dirty" :disabled="!!busy" @click="reset">放弃修改</button>
    <button class="primary" :disabled="!!busy||!valid||!dirty||view.Remaining<=1||view.Interrupted" @click="preview(false)"><FileCheck2/>检查语法和差异</button>
   </div>
   <small v-if="view.Slot">匹配的备份编号　{{view.Slot}}</small>
  </section>
  <section v-else><h3>选择一个站点</h3><p>支持单个 server 块和受限静态站点语法。含外部引用、代理、证书、注释或其他指令的文件不会打开。</p><p>这里不显示配置正文。字段检查只覆盖本站点，不能证明整套服务可用。</p></section>
 </div>
 <section v-else class="review">
  <h3><ShieldCheck/>{{undo?'恢复前核对':'保存前核对'}} · 受限语法通过</h3>
  <p>{{principal}}　·　sudo → root　·　{{plan.Size}} 字节</p>
  <code>{{plan.Path}}</code>
  <template v-for="(m,i) in meta" :key="m.key">
   <div class="diff" v-if="plan.Values[i]!==plan.NewValues[i]">
    <strong>{{m.key}}</strong>
    <span>{{plan.Lines[i]?'第 '+plan.Lines[i]+' 行 · ':''}}{{show(i,plan.Values[i])}}</span><ArrowRight/>
    <span>{{plan.NewLines[i]?'第 '+plan.NewLines[i]+' 行 · ':''}}{{show(i,plan.NewValues[i])}}</span>
   </div>
  </template>
  <small>原版本　{{plan.Version}}</small><small>新内容 SHA-256　{{plan.Hash}}</small>
  <small>本次备份编号　{{plan.Backup.split('/').at(-2)}}</small>
  <small>保存当前版本到　{{plan.Backup}}</small><small v-if="undo">恢复来源　{{view?.Slot}}</small>
  <p>仅检查受支持的站点语法。请在单独重载服务前检查全局配置。</p>
  <label><input type="checkbox" v-model="confirmed" :disabled="!!busy"/>我已暂停外部部署和其他配置写入，确认独占维护该站点。</label>
  <div class="buttons"><button :disabled="!!busy" @click="abandon()">返回</button>
   <button class="primary" :disabled="!!busy||!confirmed||!left" @click="commit">{{left?'确认并验证 Windows Hello':'已过期，请重新预览'}}</button></div>
 </section>
</section>
</template>
<style scoped>
.config{max-width:1000px;margin:8px auto;color:#e4e9f6;font-size:13px;overflow-wrap:anywhere}
.headline,.buttons,.field,button,h3,label{display:flex;align-items:center;gap:9px;flex-wrap:wrap}
.headline,.field{justify-content:space-between}
h2,h3{margin:4px 0;font-size:17px}h3{font-size:15px}
p,small{color:#aeb9cf;line-height:1.65}small{display:block;margin:5px 0}code{display:block;user-select:text}
.sheet{display:grid;grid-template-columns:minmax(162px,26%) 1fr;gap:14px}
aside,.sheet>section,.review{border:1px solid #343b4a;border-radius:9px;background:#1b1f27;padding:18px;min-width:0}
aside{padding:12px;max-height:420px;overflow:auto}aside button{width:100%;text-align:left;margin-top:4px;background:transparent}
button,input[type=number]{border-radius:6px;background:#292e3b;color:inherit;padding:8px 12px}
input[type=number]{width:84px;border:1px solid #3d465c;background:#12161e}
button:disabled{opacity:.5}button:hover:not(:disabled),.selected{background:#333b5a}button.primary{background:#96a0ff;color:#131a2b}
button.primary:hover:not(:disabled){background:#b4baff}
svg{width:16px;height:16px}.buttons{justify-content:flex-end;margin:16px 0 4px}
.field,.diff{padding:14px 0;border-bottom:1px solid #333a49}
.diff{display:grid;grid-template-columns:2fr 1.4fr 22px 1.4fr;gap:6px}
.diff span:first-of-type{color:#ffc19d}.diff span:last-child,.notice{color:#84dfbd}.warn{color:#ffc691}
@media(max-width:940px){.sheet{grid-template-columns:1fr}aside{max-height:140px}.diff strong{grid-column:1/-1}.diff{grid-template-columns:1fr 20px 1fr}}
</style>
