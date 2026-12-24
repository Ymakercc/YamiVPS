<script setup lang="ts">
import {computed,ref,onMounted,onBeforeUnmount} from 'vue'
import {SlidersHorizontal,DatabaseBackup,ShieldCheck,RotateCcw} from '@lucide/vue'
import {bridge,defaults,date,type Prefs} from './types'
const p=defineProps<{settings:Prefs,migrate?:boolean}>()
const emit=defineEmits<{changed:[],security:[]}>()
const prefs=ref({...p.settings}),tab=ref(p.migrate?'备份与恢复':'偏好设置')
const rows=ref<{ID:string,At:number,Invalid:boolean}[]>([]),selected=ref(''),message=ref(''),waiting=ref(false)
type StaleTransfer={ID:string,Profile:string,At:number,Upload:boolean,Revision:string}
const obsolete=ref<StaleTransfer[]>([]),removing=ref<StaleTransfer>()
const listFailed=ref(false),tasksFailed=ref(false)
async function forget(){
 const row=removing.value
 if(!row||waiting.value)return
 waiting.value=true;message.value=''
 try{
  await bridge().ForgetStaleTransfer(row.ID,row.Revision)
  message.value='已移除这条续传记录。临时文件仍在原位置。'
 }catch(e){message.value=String(e)}
 finally{
  removing.value=undefined
  if(!leaving)await loadTransfers()
  waiting.value=false
 }
}
type Portable={Ticket:string,Managed:number,Hosts:number,Bills:number,Same:number,Different:number}
const portable=ref<Portable>(),carried=ref(false)
function cancelPortable(){
 if(!portable.value)return
 portable.value=undefined
 void bridge().CancelPortable().catch(()=>{})
}
async function carry(step:'export'|'open'|'import'){
 if(waiting.value)return
 waiting.value=true;message.value=''
 try{
  if(step==='export')message.value='已导出 '+await bridge().ExportPortable()+'，并通过回读验证。请妥善保管文件和口令。'
  else if(step==='open'){
   const found:Portable=await bridge().PreviewPortable()
   if(leaving)void bridge().CancelPortable().catch(()=>{})
   else portable.value=found
  }else if(portable.value){
   const ticket=portable.value.Ticket
   portable.value=undefined
   const v:Portable=await bridge().ImportPortable(ticket)
   carried.value=true
   done.value='已新增 '+v.Managed+' 台管理主机和 '+v.Hosts+' 份监控档案'+(v.Bills?'，以及 '+v.Bills+' 份账单':'')+'。首次连接会与备份中的主机指纹比对，并要求本人确认。密钥需要在这台电脑的 Windows SSH Agent 中加载。'
  }
 }catch(e){message.value=String(e)}finally{waiting.value=false}
}
const withBills=ref(false),review=ref<{Revision:string,IncludesBills:boolean,Current:number,Incoming:number,Managed?:Portable}>()
const m87=import.meta.env.VITE_YAMI_M87==='1'
const current=m87||import.meta.env.VITE_YAMI_M73==='1'
const hasM6=ref(false),includeBills=ref(false),done=ref('')
const migration=ref<{Ticket:string,Hosts:number,Commands:number,Bills:number,Managed:number,Upgrade:boolean}>()
let leaving=false
function cancelMigration(){
 migration.value=undefined;includeBills.value=false
 if(current)void bridge().CancelM6().catch(()=>{})
}
onBeforeUnmount(()=>{leaving=true;cancelPortable();if(hasM6.value)cancelMigration()})
async function migrate(commit:boolean){
 if(waiting.value)return
 waiting.value=true;message.value=''
 try{
  if(!commit){
   includeBills.value=false
   const result=await bridge().PreviewM6()
   if(leaving){cancelMigration();return}
   migration.value=result
  }else if(migration.value){
   const preview=migration.value
   await bridge().ImportM6(preview.Ticket,includeBills.value)
   done.value=preview.Upgrade?'已导入 '+preview.Managed+' 台管理主机和 '+preview.Hosts+' 份监控档案。主机指纹、账单和操作记录已保留，旧版工作区没有改动。':m87?'已导入 '+preview.Hosts+' 份密钥档案。连接前请重新核对主机指纹。':'已迁移 '+preview.Hosts+' 份档案。'+(includeBills.value?'已迁移 '+preview.Bills+' 份账单。':'账单留在旧版。')+'连接前请核对主机指纹和密钥。写入名单和快捷命令需要重新启用。'
   migration.value=undefined;hasM6.value=false
  }
 }catch(e){migration.value=undefined;message.value=String(e)}finally{waiting.value=false}
}
async function preview(id:string){
 if(waiting.value)return
 message.value='';waiting.value=true;selected.value='';review.value=undefined
 try{review.value=await bridge().PreviewRestore(id);selected.value=id}
 catch(e){message.value=String(e)}finally{waiting.value=false}
}
const balanced=computed(()=>prefs.value.Mode==='balanced')
function setMode(mode:string){
 if((prefs.value.Mode||'')===mode)return
 prefs.value.Mode=mode
 prefs.value.Idle=mode?15:5
}
// The security mode is a separate choice, so restoring defaults keeps it.
function restoreDefaults(){
 const Mode=prefs.value.Mode||''
 prefs.value={...defaults(),Mode,Idle:Mode?15:5}
}
const fields=[
 ['Timeout','连接超时 · 秒',5,30],['Heartbeat','SSH 保活 · 秒',10,60],['Retries','快速重试上限 · 次',0,5],
 ['Idle','闲置锁定 · 分钟',1,5],['HistoryDays','历史保留 · 天',1,30],['Font','终端字号',11,22],['Scrollback','终端回滚 · 行',100,5000]
] as const
async function loadTransfers(){
 try{obsolete.value=await bridge().StaleTransfers()||[];tasksFailed.value=false}
 catch{obsolete.value=[];tasksFailed.value=true}
}
async function load(){
 const tasks=loadTransfers()
 try{rows.value=await bridge().Backups()||[];listFailed.value=false}
 catch{rows.value=[];listFailed.value=true}
 await tasks
 if(m87)hasM6.value=true
 else if(current && bridge().HasM6)hasM6.value=await bridge().HasM6()
}
onMounted(()=>load().catch(e=>message.value=String(e)))
async function act(kind:string){
 if(waiting.value)return
 waiting.value=true;message.value=''
 try{
  if(kind==='save'){await bridge().SavePreferences({...prefs.value,SlowRetry:prefs.value.Retries>0 && !!prefs.value.SlowRetry});emit('changed')}
  else if(kind==='backup'){if(withBills.value)await bridge().BackupIncludingBills();else await bridge().BackupConfig();withBills.value=false;await load();message.value='备份已加密保存并通过回读验证。'}
  else if(selected.value&&review.value){await bridge().RestoreReviewed(selected.value,review.value.Revision);emit('changed')}
 }catch(e){message.value=String(e)}finally{waiting.value=false}
}
</script>
<template>
<div class="prefnav"><button v-for="(name,i) in ['偏好设置','备份与恢复']" :key="name" :disabled="waiting||!!migration||!!done" :aria-pressed="tab===name" @click="tab=name;selected='';message='';removing=undefined"><DatabaseBackup v-if="i"/><SlidersHorizontal v-else/>{{name}}</button><span class="grow"/><button :disabled="waiting||!!migration" @click="emit('security')"><ShieldCheck/>安全中心</button></div>
<form v-if="tab==='偏好设置'" @submit.prevent="act('save')">
<template v-if="m87">
<h3>安全模式</h3>
<div class="modes" role="radiogroup" aria-label="安全模式">
<label :class="{chosen:balanced}"><input type="radio" name="mode" :checked="balanced" @change="setMode('balanced')"><b>均衡</b><small>日常操作不打断。重启、停止和覆盖确认一次，距上次验证超过 15 分钟才再要 Windows Hello。锁定界面时保持连接。</small></label>
<label :class="{chosen:!balanced}"><input type="radio" name="mode" :checked="!balanced" @change="setMode('')"><b>严格</b><small>按 M8.8 的规则逐项验证。锁定时断开全部连接并清除已解密的数据。</small></label>
</div>
<small>两种模式都会核对主机指纹，高风险操作每次都要 Windows Hello。切换模式需要验证，并会断开全部管理连接。</small>
</template>
<h3>连接与安全</h3>
<div class="prefgrid">
<label v-if="balanced">闲置锁定<select v-model.number="prefs.Idle"><option v-for="n in [5,15,30,60]" :key="n" :value="n">{{n}} 分钟</option></select></label>
<label v-for="[key,name,min,max] in fields.slice(0,5).filter(f=>!balanced||f[0]!=='Idle')" :key="key">{{name}}<input required type="number" v-model.number="prefs[key]" :min="min" :max="max"></label>
</div>
<label class="slow-retry"><input type="checkbox" :checked="prefs.Retries>0 && !!prefs.SlowRetry" :disabled="!prefs.Retries||waiting" @change="prefs.SlowRetry=($event.target as HTMLInputElement).checked">快速重试用完后，每分钟再试一次，最多 3 次</label>
<small>下次连接生效。快速重试设为 0 可关闭全部自动重连。低频重试仅用于已采样的只读监控，锁定或断开即取消。认证及指纹异常始终停止。</small>
<h3>外观与终端</h3>
<div class="prefgrid">
<label>强调色<select v-model="prefs.Accent"><option value="iris">鸢尾紫</option><option value="mint">薄荷绿</option><option value="sky">晴空蓝</option></select></label>
<label v-for="[key,name,min,max] in fields.slice(5)" :key="key">{{name}}<input type="number" required v-model.number="prefs[key]" :min="min" :max="max"></label>
</div>
<small>拖动面板分隔线或使用方向键调整布局。恢复默认会重置布局，保留主机和信任记录。</small>
<div class="actions"><button type="button" @click="restoreDefaults"><RotateCcw/>恢复默认</button><button class="primary" :disabled="waiting">保存设置</button></div>
</form>
<template v-else>
<section v-if="done" role="status"><h3>{{carried?'导入完成':'迁移完成'}}</h3><p>{{done}}</p><div class="actions"><button class="primary" @click="emit('changed')">返回工作区</button></div></section>
<section v-else-if="hasM6&&!selected&&!removing&&!portable">
<h3 v-if="m87">从旧版导入</h3><h3 v-else>从 M6 迁移</h3>
<p v-if="m87">优先读取 M8.8 预览版，没有时读取正式版。请先退出旧版，并保持当前工作区为空。经 Windows Hello 验证后只读检查，旧版文件保持不变。</p><p v-else>请先退出 M6。仅可导入到空工作区。专项 Windows Hello 验证后读取旧版档案，原件保留。</p>
<template v-if="migration">
<p v-if="migration.Upgrade">将导入 {{migration.Managed}} 台管理主机、{{migration.Hosts}} 份监控档案、{{migration.Commands}} 条快捷命令和 {{migration.Bills}} 份账单，并保留已核对的主机指纹和操作记录。</p><p v-else-if="m87">仅导入 {{migration.Hosts}} 份主机档案及原角色公钥引用，不启用管理登录。</p><p v-else>将导入 {{migration.Hosts}} 份档案和 {{migration.Commands}} 条停用的快捷命令，以及偏好、收藏和告警规则。</p>
<p v-if="migration.Upgrade">性能历史和未完成的传输留在旧版。安全模式设为均衡，可在设置中切回严格。</p><p v-else>不继承主机信任、写入名单、通知或探测授权。历史记录和未完成传输留在旧版。</p>
<label v-if="migration.Bills&&!migration.Upgrade" style="display:flex;align-items:center;gap:8px"><input type="checkbox" style="width:15px;margin:0" v-model="includeBills" :disabled="waiting">同时迁移 {{migration.Bills}} 份账单及提醒进度</label>
<div class="actions"><button :disabled="waiting" @click="cancelMigration">取消</button><button class="primary" :disabled="waiting" @click="migrate(true)">确认迁移</button></div>
</template>
<div v-else class="actions"><button :disabled="waiting" @click="emit('changed')">暂不迁移</button><button class="primary" :disabled="waiting" @click="migrate(false)">验证并预览</button></div>
</section>
<template v-if="!migration&&!done">
<p v-if="tasksFailed" class="warn">续传记录读取失败，请重新打开设置。</p>
<section v-if="obsolete.length&&!selected&&!portable">
<h3>失效的续传记录</h3>
<p>连接信息已变更，旧任务不能在当前连接中续传。请先断开全部会话，再逐条处理。</p>
<template v-if="removing">
<p class="warn">移除「{{removing.Profile}}」的{{removing.Upload?'上传':'下载'}}记录 {{removing.ID.slice(0,8)}}？此操作无法撤销。临时文件将保留，服务器和档案不受影响。</p>
<div class="actions"><button :disabled="waiting" @click="removing=undefined">取消移除</button><button class="danger" :disabled="waiting" @click="forget">验证并移除记录</button></div>
</template>
<template v-else>
<div class="item" v-for="row in obsolete" :key="row.ID">
<div class="grow">{{row.Profile}} · {{row.Upload?'上传':'下载'}}<small>{{date(row.At)}} · {{row.ID.slice(0,8)}}</small></div>
<button class="line" :disabled="waiting" @click="removing=row;message=''">移除失效记录</button>
</div>
</template>
</section>
<section v-if="m87&&!removing&&!selected">
<h3>换电脑使用</h3>
<template v-if="portable">
<p v-if="portable.Managed+portable.Hosts">将新增 {{portable.Managed}} 台管理主机、{{portable.Hosts}} 份监控档案<span v-if="portable.Bills">和 {{portable.Bills}} 份账单</span>。<span v-if="portable.Same">另有 {{portable.Same}} 份与本机相同，保留本机版本。</span>不会删除或改动现有档案。</p>
<p v-else>文件中的 {{portable.Same}} 份档案本机都已有，无需导入。</p>
<p v-if="portable.Different" class="warn">有 {{portable.Different}} 台主机的指纹与本机记录不同，已保留本机记录。请独立核对这些主机。</p>
<div class="actions"><button :disabled="waiting" @click="cancelPortable">{{portable.Managed+portable.Hosts?'取消':'返回'}}</button><button v-if="portable.Managed+portable.Hosts" class="primary" :disabled="waiting" @click="carry('import')">确认导入</button></div>
</template>
<template v-else>
<p>导出由口令加密的文件，可以在另一台电脑上导入。包含管理主机、监控档案、主机公钥、告警规则、快捷命令和账单。不含密码、私钥、历史和操作记录。</p>
<div class="actions"><button :disabled="waiting" @click="carry('open')">导入文件</button><button :disabled="waiting" @click="carry('export')">导出文件</button></div>
</template>
</section>
<template v-if="!removing&&!portable">
<h3>本机加密备份</h3>
<p>保存服务器档案、公钥引用、偏好、告警规则及快捷命令。仅限本机当前 Windows 用户恢复。备份不含密码、私钥、写入白名单、探测选择、通知授权、历史和传输任务。</p>
<p v-if="m87">管理主机及其主机公钥也在备份中。恢复后不直接信任，首次连接时比对并由本人确认。</p><code v-if="m87">%LOCALAPPDATA%\YamiVPS\Preview-M90\Backups</code><code v-else-if="current">%LOCALAPPDATA%\YamiVPS\Stable\Backups</code><code v-else>%LOCALAPPDATA%\YamiVPS\Desktop-M6\Backups</code>
<label style="display:flex;align-items:center;gap:8px;margin:12px 0"><input type="checkbox" style="width:15px;margin:0" v-model="withBills" :disabled="waiting||!!selected">本次加密备份包含账单和到期提醒进度</label>
<div class="actions"><button class="primary" @click="act('backup')" :disabled="waiting||!!selected"><DatabaseBackup/>立即备份</button></div>
<p v-if="listFailed" class="warn">备份列表读取失败，请检查本机备份目录。</p>
<div v-else-if="!rows.length"><p>还没有可恢复的配置。</p></div>
<div v-for="r in rows" class="item" :key="r.ID"><div class="grow">{{['M2.1','M3','M3.1','M4','M5'].includes(r.ID)?'从 '+r.ID+' 迁移':'配置备份 · '+r.ID.slice(0,8)}}<small>{{r.At?date(r.At):'时间未知'}}</small><small v-if="r.Invalid" class="warn">校验失败，无法恢复。请检查文件或 Windows 账户。</small></div><button class="line" :disabled="waiting||r.Invalid" @click="!r.Invalid&&preview(r.ID)">{{r.Invalid?'不可恢复':'选择恢复'}}</button></div>
<div v-if="selected&&review" class="warn">即将用 {{selected.slice(0,8)}} 替换配置。请先断开连接并处理未完成的传输。验证后自动备份当前配置。<span v-if="m87">只替换监控档案。管理主机只做合并：新增 {{review.Managed?.Managed??0}} 台，现有的保持不变。</span>恢复后需重新核对监控主机指纹、设置写入名单，并逐项启用导入的快捷命令。恢复会关闭并清除本机性能历史，清空巡检基准与密钥登记日期。这些数据不在配置备份中。
<p v-if="review.IncludesBills" class="warn">确认后会先将现有 {{review.Current}} 份账单一并加密备份，再整批替换为备份中的 {{review.Incoming}} 份账单。</p>
<p v-else>此备份不含账单。保留原有 {{review.Current}} 份账单，端点改变时需复核。</p>
<div class="actions"><button @click="selected=''" :disabled="waiting">取消</button><button class="danger" :disabled="waiting" @click="act('restore')">验证并恢复</button></div></div>
</template>
</template>
</template>
<p v-if="message" role="status">{{message}}</p>
</template>
<style scoped>
.modes{display:grid;align-items:stretch;grid-template-columns:1fr 1fr;gap:10px;margin-bottom:8px}
.modes label{display:grid;grid-template-columns:auto 1fr;gap:4px 8px;align-items:center;align-content:start;height:auto;margin:0;padding:12px;border:1px solid #373f50;border-radius:8px;cursor:pointer}
.modes input{width:15px;margin:0}
.modes small{grid-column:1/-1;line-height:1.6}
.modes .chosen{border-color:#8796ec;background:#242a38}
@media(max-width:620px){.modes{grid-template-columns:1fr}}
</style>
