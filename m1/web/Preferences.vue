<script setup lang="ts">
import {ref,onMounted} from 'vue'
import {SlidersHorizontal,DatabaseBackup,ShieldCheck,RotateCcw} from '@lucide/vue'
import {bridge,defaults,date,type Prefs} from './types'
const p=defineProps<{settings:Prefs,migrate?:boolean}>()
const emit=defineEmits<{changed:[],security:[]}>()
const prefs=ref({...p.settings}),tab=ref(p.migrate?'备份与恢复':'偏好设置')
const rows=ref<{ID:string,At:number}[]>([]),selected=ref(''),message=ref(''),waiting=ref(false)
const withBills=ref(false),review=ref<{Revision:string,IncludesBills:boolean,Current:number,Incoming:number}>()
async function preview(id:string){
 if(waiting.value)return
 message.value='';waiting.value=true;selected.value='';review.value=undefined
 try{review.value=await bridge().PreviewRestore(id);selected.value=id}
 catch(e){message.value=String(e)}finally{waiting.value=false}
}
const fields=[
 ['Timeout','连接超时 · 秒',5,30],['Heartbeat','SSH 保活 · 秒',10,60],['Retries','快速重试上限 · 次',0,5],
 ['Idle','闲置锁定 · 分钟',1,5],['HistoryDays','历史保留 · 天',1,30],['Font','终端字号',11,22],['Scrollback','终端回滚 · 行',100,5000]
] as const
async function load(){rows.value=await bridge().Backups()||[]}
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
<div class="prefnav"><button v-for="(name,i) in ['偏好设置','备份与恢复']" :key="name" :aria-pressed="tab===name" @click="tab=name;selected='';message=''"><DatabaseBackup v-if="i"/><SlidersHorizontal v-else/>{{name}}</button><span class="grow"/><button @click="emit('security')"><ShieldCheck/>安全中心</button></div>
<form v-if="tab==='偏好设置'" @submit.prevent="act('save')">
<h3>连接与安全</h3>
<div class="prefgrid">
<label v-for="[key,name,min,max] in fields.slice(0,5)" :key="key">{{name}}<input required type="number" v-model.number="prefs[key]" :min="min" :max="max"></label>
</div>
<label class="slow-retry"><input type="checkbox" :checked="prefs.Retries>0 && !!prefs.SlowRetry" :disabled="!prefs.Retries||waiting" @change="prefs.SlowRetry=($event.target as HTMLInputElement).checked">快速重试用完后，每分钟再试一次，最多 3 次</label>
<small>下次连接生效。快速重试设为 0 可关闭全部自动重连。低频重试仅用于已采样的只读监控，锁定或断开即取消。认证及指纹异常始终停止。</small>
<h3>外观与终端</h3>
<div class="prefgrid">
<label>强调色<select v-model="prefs.Accent"><option value="iris">鸢尾紫</option><option value="mint">薄荷绿</option><option value="sky">晴空蓝</option></select></label>
<label v-for="[key,name,min,max] in fields.slice(5)" :key="key">{{name}}<input type="number" required v-model.number="prefs[key]" :min="min" :max="max"></label>
</div>
<small>拖动面板分隔线或使用方向键调整布局。恢复默认会重置布局，保留主机和信任记录。</small>
<div class="actions"><button type="button" @click="prefs=defaults()"><RotateCcw/>恢复默认</button><button class="primary" :disabled="waiting">保存设置</button></div>
</form>
<template v-else>
<h3>本机加密备份</h3>
<p>保存服务器档案、公钥引用、偏好、告警规则及快捷命令。仅限本机当前 Windows 用户恢复。备份不含私钥、主机信任、写入白名单、探测选择、通知授权、历史和传输任务。</p>
<code>%LOCALAPPDATA%\YamiVPS\Desktop-M6\Backups</code>
<label style="display:flex;align-items:center;gap:8px;margin:12px 0"><input type="checkbox" style="width:15px;margin:0" v-model="withBills" :disabled="waiting||!!selected">本次加密备份包含账单和到期提醒进度</label>
<div class="actions"><button class="primary" @click="act('backup')" :disabled="waiting||!!selected"><DatabaseBackup/>立即备份</button></div>
<div v-if="!rows.length"><p>还没有可恢复的配置。</p></div>
<div v-for="r in rows" class="item" :key="r.ID"><div class="grow">{{['M2.1','M3','M3.1','M4','M5'].includes(r.ID)?'从 '+r.ID+' 迁移':'配置备份 · '+r.ID.slice(0,8)}}<small>{{date(r.At)}}</small></div><button class="line" :disabled="waiting" @click="preview(r.ID)">选择恢复</button></div>
<div v-if="selected&&review" class="warn">即将用 {{selected.slice(0,8)}} 替换配置。请先断开连接并处理未完成的传输。验证后自动备份当前配置。恢复后需重新核对主机指纹、设置写入名单，并逐项启用导入的快捷命令。恢复会关闭并清除本机性能历史，清空巡检基准与密钥登记日期。这些数据不在配置备份中。
<p v-if="review.IncludesBills" class="warn">确认后会先将现有 {{review.Current}} 份账单一并加密备份，再整批替换为备份中的 {{review.Incoming}} 份账单。</p>
<p v-else>此备份不含账单。保留原有 {{review.Current}} 份账单，端点改变时需复核。</p>
<div class="actions"><button @click="selected=''" :disabled="waiting">取消</button><button class="danger" :disabled="waiting" @click="act('restore')">验证并恢复</button></div></div>
</template>
<p v-if="message" role="status">{{message}}</p>
</template>
