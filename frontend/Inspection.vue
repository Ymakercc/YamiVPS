<script setup lang="ts">
import {computed,ref,onBeforeUnmount,watch} from 'vue'
import {ShieldCheck,Copy,History,LockKeyhole,ArrowLeft,LoaderCircle} from '@lucide/vue'
import {bridge,native,date,type State} from './types'

type Report={At:number,ComparedTo:number,Rows:{Title:string,Status:string,Detail:string,Advice:string,Change:string,Previous?:string}[],Redacted:string}
const props=defineProps<{state:State}>()
const id=props.state.Current
const token=props.state.Tabs[id]?.Token
const host=computed(()=>props.state.Hosts?.find(h=>h.ID===id))
const online=computed(()=>!!token&&!props.state.Locked&&props.state.Current===id&&props.state.Tabs[id]?.Status==='在线'&&props.state.Tabs[id].Token===token)
const nonce=ref(''),busy=ref(''),message=ref(''),saved=ref<Report>(),current=ref<Report>(),previous=ref(false)
const report=computed(()=>previous.value?saved.value:current.value)
const confirm=ref(''),copied=ref(false)
let generation=0
function cancel(){
 ++generation
 const n=nonce.value
 nonce.value='';busy.value='';message.value='';saved.value=current.value=undefined;confirm.value='';previous.value=false;copied.value=false
 if(n)void bridge().CancelInspection(id,token,n).catch(()=>{})
}
onBeforeUnmount(cancel)
watch(online,ok=>{if(!ok)cancel();else void preview()},{immediate:true})
async function preview(){
 cancel()
 const g=generation
 busy.value='准备'
 try{
  const r=await bridge().PreviewInspection(id,token)
  if(g!==generation||!online.value){void bridge().CancelInspection(id,token,r.Nonce).catch(()=>{});return}
  nonce.value=r.Nonce;saved.value=r.Saved
 }catch{if(g===generation)message.value='暂时无法预览，请核对活动连接并等待新采样。'}
 finally{if(g===generation)busy.value=''}
}
async function run(){
 if(!nonce.value||busy.value||!online.value)return
 const g=generation
 message.value='';busy.value='巡检'
 try{
  const r=await bridge().RunInspection(id,token,nonce.value)
  if(g===generation&&online.value)current.value=r
 }catch{if(g===generation){nonce.value='';message.value='本次未取得有效结果。请检查连接与只读权限，通道忙或预览过期时请重新预览。'}}
 finally{if(g===generation)busy.value=''}
}
async function retain(keep:boolean){
 const g=generation
 busy.value='保存'
 try{
  await bridge().RetainInspection(id,token,nonce.value,keep)
  if(g!==generation)return
  saved.value=keep?current.value:undefined
  message.value=keep?'已加密保存为本机对比基准。':'已移除本机保存的结论。'
  if(!keep)previous.value=false
 }catch{if(g===generation)message.value='操作未完成，请重新预览并核对本地存储。'}
 finally{if(g===generation){busy.value='';confirm.value=''}}
}
async function copy(){
 if(!report.value||!online.value)return
 const g=generation
 try{
  if(await native().ClipboardSetText(report.value.Redacted)===false)throw Error()
  if(g===generation)copied.value=true
 }catch{if(g===generation)message.value='复制失败，请检查系统剪贴板。'}
}
</script>
<template>
<section class="inspection">
 <p v-if="!online||!host">请先打开一台已连接的主机，等待最新采样后再进入巡检。此处不会发起连接。</p>
 <template v-else>
  <div class="scope"><ShieldCheck/><div><strong>{{host.Name}} · {{host.Address}}:{{host.Port}}</strong>
  <small>日常账户 {{host.User}}　·　{{host.SOCKS?'本机 SOCKS5':'直连'}}　·　客户端只读，远端权限由服务器决定</small></div></div>
  <template v-if="busy==='巡检'">
   <div class="scanActions" role="status"><LoaderCircle/>正在读取可见证据，最长 30 秒…<button class="line" @click="cancel();message='已取消，不保留本次结果。'">取消巡检</button></div>
  </template>
  <template v-else-if="!report">
   <h3>本次检查范围</h3>
   <div class="plan">
    <b>本机密钥</b><span>日常公钥绑定次数、代理认证与本机登记时长</span>
    <b>SSH 策略</b><span>可读的默认认证配置，条件分支不作结论</span>
    <b>失败登录</b><span>近 24 小时最多 500 条可见 SSH 日志，仅返回计数</span>
    <b>系统更新</b><span>已有 APT 索引时间和安全来源线索，不刷新软件源</span>
    <b>高权限账户</b><span>本地 UID 0 及 sudo、wheel 组成员条目数</span>
    <b>防火墙</b><span>UFW、nftables、firewalld 服务状态</span>
   </div>
   <p>仅检查上方主机一次。权限受限时标明缺失，不提权、不修复。结果默认仅本次查看，关闭即清除未保存的结论。</p>
   <div class="scanActions">
    <button v-if="nonce" class="primary" @click="run">开始只读巡检</button>
    <button v-else class="line" :disabled="!!busy" @click="preview">重新预览</button>
    <button v-if="saved" class="line" @click="previous=true;message=''"><History/>上次保存 · {{date(saved.At)}}</button>
    <small v-else-if="nonce">预览 2 分钟内有效</small>
   </div>
  </template>
  <template v-else>
   <div class="heading"><strong>{{previous?'上次保存':'本次巡检'}} · {{date(report.At)}}</strong>
   <small v-if="report.ComparedTo">对比 {{date(report.ComparedTo)}}</small><span>部分可见</span></div>
   <div class="results">
    <article v-for="r in report.Rows" :key="r.Title">
     <b>{{r.Title}}</b><span :class="{attentionFlag:r.Status==='需关注',ok:r.Status==='符合本项'}">{{r.Status}}</span>
     <div>{{r.Detail}}<small>{{r.Advice}}</small><details v-if="r.Previous"><summary>对比上次依据</summary>{{r.Previous}}</details></div><em v-if="r.Change">{{r.Change}}</em>
    </article>
   </div>
   <div class="scanActions">
    <button class="line" :disabled="!!busy" @click="preview"><ArrowLeft/>返回预览</button>
    <button class="line" @click="confirm='copy';copied=false"><Copy/>脱敏预览</button>
    <button v-if="previous" class="line" @click="confirm='delete'">删除已保存结论</button>
    <button v-else-if="saved?.At!==report.At" class="primary" @click="confirm='save'"><LockKeyhole/>加密保存</button>
   </div>
   <div v-if="confirm" class="confirm">
    <template v-if="confirm==='copy'">
     <pre>{{report.Redacted}}</pre>
     <p>系统剪贴板可能跨设备同步，锁定后不会自动清空。</p>
     <button class="primary" @click="copy">{{copied?'已复制':'确认复制'}}</button>
    </template>
    <template v-else>
     <p>{{confirm==='save'?'将以本机加密形式保留本次计数与结论，替换该主机上次基准。配置备份不含巡检结果。':'将移除本机保存的巡检基准，无法撤销。'}}</p>
     <button class="primary" :disabled="!!busy" @click="retain(confirm==='save')">{{confirm==='save'?'确认保存':'确认删除'}}</button>
    </template>
    <button class="line" :disabled="!!busy" @click="confirm=''">关闭预览</button>
   </div>
  </template>
  <p role="status" v-if="message">{{message}}</p>
 </template>
</section>
</template>
<style scoped>
.inspection{display:grid;gap:13px;overflow-wrap:anywhere}
.scope,.scanActions,.heading{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
.scanActions{justify-content:flex-end}
.scanActions button:first-child:not(:only-child){margin-right:auto}
.scope{color:var(--green)}.scope div{flex:1}
small{display:block;color:var(--dim);font-size:12px;line-height:1.65}
.heading span{margin-left:auto;color:#ebbf89}
.plan,.results,.confirm{border-radius:7px;border:1px solid var(--line);background:#13171e;padding:4px 14px}
.plan{display:grid;grid-template-columns:104px 1fr;gap:16px 0;padding:18px;color:#c4ccda}
h3,p,pre{margin:0;line-height:1.7}h3,b{font-size:13px;color:var(--ink);font-weight:550}
article{display:grid;grid-template-columns:80px 70px minmax(0,1fr) auto;gap:6px;line-height:1.6;padding:7px 0;color:#ced5df}
article+article{border-top:1px solid var(--line)}
article span,em{font-style:normal;color:var(--dim)}em{font-size:12px;max-width:110px}
.attentionFlag,p[role=status]{color:#f0bc7c}.ok{color:var(--green)}
details{font-size:12px;color:#c1cbdb}summary{cursor:pointer;color:#adb6fe}
.confirm{padding:14px}.confirm button{margin:10px 10px 0 0}
pre{white-space:pre-wrap;font:inherit;line-height:1.65}
@media(max-width:750px){article{grid-template-columns:86px auto 1fr}article div{grid-row:2;grid-column:1/-1}em{max-width:none}.plan{grid-template-columns:85px 1fr}}
</style>
