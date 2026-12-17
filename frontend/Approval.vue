<script setup lang="ts">
import {computed,ref,onUnmounted,nextTick} from 'vue'
import {ShieldCheck,TriangleAlert,X,ArrowRight} from '@lucide/vue'
import {canManage,legacyRootNotice,bridge,type Action,type Host,type Tab} from './types'
const p=defineProps<{request:Action,host:Host,tab:Tab}>()
const emit=defineEmits<{closed:[done:boolean,message:string]}>()
const id=p.host.ID,token=p.tab.Token
const reader=p.request.Action==='resumeDownload'
const account=computed(()=>reader?(p.host.FilesUser||p.host.User):p.host.Admin)
const blocked=computed(()=>reader?(!account.value||account.value==='root'):!canManage(p.host))
const ticket=ref<{CurrentText:string,BackupText:string,Code:string,Target:string,Account:string,Endpoint:string,Title:string,Detail:string,Expires:number}>()
const labels:Record<string,string>={replace:'原地保存',rollback:'恢复备份',resumeUpload:'续传上传',resumeDownload:'续传下载',start:'启动',stop:'停止',restart:'重启',edit:'另存副本',new:'新建文本',upload:'上传文件',rename:'重命名',trash:'移入回收区',restore:'恢复文件'}
const confirm=ref<HTMLButtonElement>(),issue=ref(''),stage=ref(''),now=ref(Date.now())
const remaining=computed(()=>Math.min(90,Math.max(0,Math.ceil(((ticket.value?.Expires||0)-now.value)/1000))))
let mounted=true,done=false
const timer=setInterval(()=>now.value=Date.now(),500)
function cancel(){
 if(stage.value||ticket.value)void bridge().CancelAction(id,token)
 if(stage.value){issue.value='正在请求取消，已提交的动作仍需核实。';return}
 emit('closed',false,'')
}
async function prepare(){
 if(blocked.value||stage.value||ticket.value)return
 stage.value='等待验证及目标检查…';issue.value=''
 try{
  ticket.value=await bridge().PrepareAction(id,token,{Name:'',Content:'',Revision:'',...p.request})
  if(!mounted){void bridge().CancelAction(id,token);return}
  await nextTick()
 }catch(e){if(p.request.Kind==='file'&&String(e).includes('版本或目标已变化')){done=true;emit('closed',false,String(e));return}issue.value=String(e)}finally{stage.value='';await nextTick();confirm.value?.focus()}
}
async function execute(){
 if(blocked.value||!ticket.value||stage.value||!remaining.value)return
 stage.value='正在执行并核实…'
 try{const result=await bridge().CommitAction(id,token,ticket.value.Code);done=true;if(mounted)emit('closed',true,result)}
 catch(e){done=true;if(mounted)emit('closed',false,String(e))}
}
onUnmounted(()=>{mounted=false;clearInterval(timer);if(!done&&(ticket.value||stage.value))void bridge().CancelAction(id,token)})
</script>
<template>
<div class="backdrop shield-layer" @keydown.esc.stop.prevent="cancel">
<section class="dialog" :class="{editor:ticket&&request.Action==='rollback'}" role="alertdialog" aria-modal="true">
 <div class="dialoghead"><span>{{ticket?'确认单次操作':'申请单次授权'}}</span><button class="icon" aria-label="取消" @click="cancel"><X/></button></div>
 <div class="dialogbody">
 <div class="target-card"><ShieldCheck/><div><b>{{ticket?.Endpoint||host.Name+' · '+host.Address+':'+host.Port}}</b><small>{{reader?'读取身份':'管理身份'}}　{{ticket?.Account||account||'未配置'}}</small></div></div>
 <h3>{{ticket?.Title||labels[request.Action]}}</h3>
 <code>{{ticket?.Target||request.Target}}</code>
 <p v-if="!ticket&&request.Name">目标名称　{{request.Name}}</p>
 <p v-if="!reader&&host.Admin==='root'" class="warn">{{legacyRootNotice}}</p>
 <p v-else-if="!account" class="warn">请先在服务器档案配置独立的管理账户和密钥。</p>
 <p v-else-if="!ticket">Windows Hello 仅授权本次操作。验证后检查目标，最终确认前不会提交变更。授权最长 10 分钟，切换主机或锁定即失效。</p>
 <template v-else>
 <p class="warn"><TriangleAlert :size="15"/> {{ticket.Detail}}</p>
 <div class="editor-grid" v-if="request.Action==='rollback'"><label>当前版本 · 将被替换<textarea :value="ticket.CurrentText" readonly spellcheck="false"/></label><label>备份版本 · 将恢复<textarea :value="ticket.BackupText" readonly spellcheck="false"/></label></div>
 <p>确认剩余 {{remaining}} 秒 · 只提交一次 · 断线后不重发</p>
 </template>
 <p class="warn" v-if="issue">{{issue}}</p>
 <div class="details" v-if="stage">{{tab.Progress||stage}}</div>
 <div class="actions">
 <button ref="confirm" autofocus @click="cancel">{{stage?'请求取消':'取消'}}</button>
 <button v-if="!ticket" class="primary" @click="prepare" :disabled="blocked||!!stage">Windows Hello 验证 <ArrowRight/></button>
 <button v-else class="danger" @click="execute" :disabled="blocked||!remaining||!!stage">{{remaining?'确认'+ticket.Title:'确认已过期'}}</button>
 </div></div>
</section>
</div>
</template>
