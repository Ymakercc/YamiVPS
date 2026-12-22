<script setup lang="ts">
import {computed,ref,onBeforeUnmount,watch} from 'vue'
import {ShieldCheck,KeyRound,Copy,RefreshCw,ArrowRight} from '@lucide/vue'
import {buildLabel,legacyRootNotice,bridge,native,date,defaults,type State,type Host,type Report,type Setup} from './types'
const props=defineProps<{state:State,selected?:string,initial:string}>()
const emit=defineEmits<{open:[name:string,h?:Host]}>()
import Inspection from './Inspection.vue'
const pages=['安全概况','连接诊断','授权记录','接入帮助','安全巡检','待核实操作']
const page=ref(props.initial==='安全中心'?pages[0]:props.initial)
const pending=computed(()=>(props.state.Changes||[]).filter(r=>r.Status==='结果未知'))
const offline=computed(()=>Object.keys(props.state.Tabs||{}).length===0)
const chosen=ref(''),archiving=ref(false),archiveNote=ref('')
watch([offline,page],()=>{chosen.value='';archiveNote.value=''})
async function archive(id:string){
 if(!offline.value||archiving.value||chosen.value!==id)return
 archiving.value=true;archiveNote.value=''
 try{
  await bridge().ArchiveUnknown(id)
  if(alive)archiveNote.value='原记录已加密保留。若需再次执行，请重新授权。'
 }catch{if(alive)archiveNote.value='归档未完成，请检查验证、会话状态及备份目录的权限和空间。'}
 finally{chosen.value='';archiving.value=false}
}
const hosts=computed(()=>props.state.Hosts||[])
const id=ref(hosts.value.find(h=>h.ID===props.selected)?.ID||hosts.value[0]?.ID||'')
const host=computed(()=>hosts.value.find(h=>h.ID===id.value)||hosts.value[0])
const tab=computed(()=>props.state.Tabs[host.value?.ID])
const env=ref<Setup>(),report=ref<Report>(),reading=ref(false),testing=ref(false),notice=ref(''),copied=ref('')
let alive=true
onBeforeUnmount(()=>{alive=false})
watch(()=>host.value?.ID,()=>{report.value=undefined;notice.value='';copied.value=''})
async function local(){
 reading.value=true
 try{const result=await bridge().LocalSetup();if(alive)env.value=result}
 catch{env.value=undefined}
 finally{reading.value=false}
}
local()
async function probe(){
 const h=host.value
 if(!h||testing.value)return
 testing.value=true;notice.value='';report.value=undefined
 try{
  const r=await bridge().Preflight({...h})
  if(alive&&host.value?.ID===h.ID)report.value=r
 }catch{notice.value='检查未完成，请确认档案有效、工作区已解锁且没有其他检查正在进行。'}
 finally{testing.value=false}
}
const advice=new Map(Object.entries({
 network:'网络不可达 · 核实域名、目标端口和网络连接。',
 proxy:'代理通道异常 · 核实本机 SOCKS5 端口、免认证设置和目标可达性。不会回退直连。',
 ssh:'SSH 握手或通道异常 · 核实 SSH 服务端口和 ED25519 支持。',
 auth:'公钥认证失败 · 核实普通账户与服务器已授权的公钥是否对应。',
 access:'权限或工具受限 · 核实目录访问权、SFTP 和所需的 Linux 工具。不要直接提权。',
 key:'密钥未就绪 · 检查 Windows SSH Agent 和绑定的公钥。',
 host:'主机指纹冲突 · 连接已阻止。请从服务商控制台独立核实主机身份。',
 hello:'本机验证未通过 · 检查 Windows 登录选项。',
 unknown:'原因未确定 · 请检查本机配置和最近的操作记录。'
}))
const code=(v?:string)=>v&&advice.has(v)?v:v?'unknown':''
const session=computed(()=>code(tab.value?.Failure))
const stageNames=new Map([['connect','建立连接'],['start','启动 SSH'],['read','读取采样'],['exit','通道退出']])
const recovery=computed(()=>{
 const r=tab.value?.Recovery
 if(!r?.Cause)return ''
 const details=[stageNames.get(r.Stage)||'连接检查',code(r.Cause)]
 if(r.Sampled)details.push('已收到采样')
 if(Number.isInteger(r.ExitCode))details.push('退出码 '+r.ExitCode)
 if(r.UpstreamClosed)details.push('代理上游已关闭')
 if(r.Truncated)details.push('诊断已截断')
 return details.join(' · ')
})
const operation=computed(()=>code(tab.value?.LastIssue))
const probeIssue=computed(()=>report.value?.Conflict?'host':code(report.value?.Failure))
const checks=computed(()=>{
 const s=env.value
 return [['OpenSSH',s?.OpenSSH?'已安装':'未检测到'],['系统密钥代理',s?.Agent?'可访问':'不可访问'],['可用公钥',String(s?.Keys?.length||0)+' 把']]
})
const risks=computed(()=>{
 const h=host.value
 if(!h)return []
 const all=[h.Identity,h.FilesKey,h.AdminKey].filter(Boolean)
 const result:string[]=[]
 if(!props.state.Trust[h.ID])result.push('尚未建立主机信任，首次连接前请独立核对指纹。')
 if(!env.value?.Agent)result.push('代理不可用，暂时无法核对本机密钥。')
 else for(const [role,key] of [['日常',h.Identity],['文件',h.FilesKey],['终端',h.AdminKey]]){
  if(key&&!env.value.Keys?.some(k=>k.Fingerprint===key))result.push(role+'密钥未在系统代理中找到。')
 }
 if(new Set(all).size<all.length)result.push('多个身份共用密钥，建议分开管理。')
 if(hosts.value.some(o=>o.ID!==h.ID&&[o.Identity,o.FilesKey,o.AdminKey].some(k=>k&&all.includes(k))))result.push('有密钥被其他档案复用，轮换前请核对影响范围。')
 if(h.Admin==='root')result.push(legacyRootNotice)
 if(h.ServiceAccess||h.ContainerAccess)result.push('已配置服务或容器写入名单，请定期检查并移除不再需要的授权。')
 return result
})
const events=computed(()=>(props.state.History||[]).filter(e=>
 ['解锁','临时管理','单次授权','变更授权','生成密钥','首次核对','主机指纹变化','指纹异常','关闭分屏','恢复配置','迁移配置'].includes(e.Action)||e.Result==='指纹异常'))
// Construct a new allowlist-only string. No raw identifiers, free text, or check details.
const summary=computed(()=>[
 'YamiVPS '+buildLabel+' · '+(host.value?.SOCKS?'本机 SOCKS5':'直连'),
 '本机检查 '+(env.value?checks.value.map(c=>c.join(' ')).join(' / '):'未知'),
 '会话 '+(session.value||(tab.value?.Status==='在线'?'在线':'未确认'))+' · 最近操作 '+(operation.value||'无已知故障'),
 '预检 '+(probeIssue.value||(!report.value?'未执行':report.value.Ready?'已收到公钥':'需检查配置'))+
 ' · 指纹 '+(!report.value?.Fingerprint?'未取得':report.value.Conflict?'冲突':report.value.Checks.some(c=>c.Label==='主机指纹'&&c.OK)?'一致':'待核对')
].join('\n'))
watch(summary,()=>copied.value='')
async function copy(){
 const text=summary.value
 try{if(await native().ClipboardSetText(text)===false)throw Error()
 if(alive&&summary.value===text)copied.value='已复制脱敏摘要'}
 catch{copied.value='复制失败，请手动选择摘要。'}
}
</script>
<template>
<div class="safety">
 <nav><button v-for="p in pages" :key="p" :aria-pressed="page===p" @click="page=p">{{p}}</button></nav>
 <button v-if="page===pages[0]&&pending.length" class="line" @click="page=pages[5]">待核实操作 {{pending.length}} / 500 · 查看与归档</button>
 <template v-if="page===pages[5]">
  <h3>待核实操作 {{pending.length}} / 500</h3>
  <p>回查只能确认当前状态。请先通过连接历史或其他渠道核实，勿直接重试。归档不会执行命令或将结果标为成功。</p>
  <button class="line" @click="emit('open','连接历史')">打开连接历史并只读核实</button>
  <p v-if="!offline" class="warn">请先断开全部主机连接再归档。</p>
  <p role="status" v-if="archiveNote">{{archiveNote}}</p>
  <div class="audit" v-for="r in pending" :key="r.ID">
   <div class="grow" style="overflow-wrap:anywhere"><b>{{hosts.find(h=>h.ID===r.Host)?.Name||'已移除'}} · {{r.Action}}</b>
    <small>{{date(r.At)}} · {{r.Target}} {{r.Destination?' → '+r.Destination:''}}</small>
    <template v-if="chosen===r.ID">
     <p>确认已人工复核。记录将加密保存在本机 Backups 目录，仍标为结果未知。</p>
     <button class="line" :disabled="archiving" @click="chosen=''">取消</button>
     <button class="primary" :disabled="archiving||!offline" @click="archive(r.ID)">验证 Windows Hello 并归档</button>
    </template>
   </div>
   <button v-if="chosen!==r.ID" class="line" :disabled="archiving||!offline" @click="chosen=r.ID;archiveNote=''">归档</button>
  </div>
 </template>
 <Inspection v-if="page==='安全巡检'" :key="state.Current+'-'+state.Tabs[state.Current]?.Token" :state="state"/>
 <template v-if="page===pages[0]||page===pages[3]">
  <div class="secure"><ShieldCheck/>Windows Hello 已验证<span class="grow"/>闲置 {{(state.Settings||defaults()).Idle}} 分钟锁定 · 临时管理最长 10 分钟</div>
  <div class="checks"><div v-for="c in checks" :key="c[0]">{{c[0]}}<strong>{{reading?'检查中':env?c[1]:'未知'}}</strong></div></div>
  <div class="row"><button class="line" :disabled="reading" @click="local"><RefreshCw/>重新检测</button><button class="line" @click="emit('open','密钥管理')"><KeyRound/>密钥管理</button></div>
 </template>
 <template v-if="page===pages[0]||page===pages[1]">
  <div v-if="host" class="pick"><span>当前档案</span><select v-model="id" aria-label="诊断档案" :disabled="testing"><option v-for="h in hosts" :value="h.ID" :key="h.ID">{{h.Name}}</option></select>
   <button class="line" @click="emit('open','接入向导',host)">身份与密钥<ArrowRight/></button></div>
  <p v-else>尚未保存服务器档案。<button class="line" @click="page=pages[3]">查看接入步骤</button></p>
 </template>
 <template v-if="page===pages[0]&&host">
  <h3>风险提示</h3>
  <div class="risk" v-for="r in risks" :key="r">{{r}}</div>
  <p v-if="!risks.length">本次本机检查未发现上述风险。远端权限尚需单独确认。</p>
  <details v-if="state.Trust[host.ID]"><summary>查看已信任的 ED25519 指纹</summary><code>{{state.Trust[host.ID]}}</code></details>
  <details v-if="env?.Keys?.length"><summary>查看本机公钥指纹</summary><code v-for="k in env.Keys" :key="k.Fingerprint">{{k.Fingerprint}}</code></details>
 </template>
 <template v-if="page===pages[1]&&host">
  <h3>连接状态 · {{tab?.Status||'未连接'}}</h3>
  <p v-if="session" class="warn">{{advice.get(session)}}</p>
  <p v-if="recovery" class="recovery-info">最近一次中断 · {{recovery}}<br>只恢复基础监控，终端、授权和附加探测需重新开启。</p>
  <p v-if="operation" class="warn">上次操作 · {{advice.get(operation)}}</p>
  <p>手动检查会通过{{host.SOCKS?'本机 SOCKS5':'直连'}}读取主机公钥，不登录、不执行命令。指纹冲突会中止同地址的连接。</p>
  <button class="primary" :disabled="testing" @click="probe">{{testing?'正在检查…':'检查连接路径'}}</button>
  <p role="status" class="warn" v-if="notice||probeIssue">{{notice||advice.get(probeIssue)}}</p>
  <div class="list" v-if="report"><div v-for="c in report.Checks" :key="c.Label"><b :class="{attention:!c.OK}">{{c.Label}}</b>{{c.Detail}}</div></div>
  <h3>脱敏摘要</h3><code class="summary">{{summary}}</code>
  <div class="row"><button class="line" :disabled="reading||testing" @click="copy"><Copy/>复制脱敏摘要</button><span role="status">{{copied}}</span></div>
 </template>
 <template v-if="page===pages[2]">
  <p>仅显示本机保留期内的验证、授权和主机信任事件。授权不代表操作已成功。</p>
  <div v-for="(e,i) in events" :key="i" class="audit"><div><b>{{e.Action}}</b> · {{e.Target?hosts.find(h=>h.ID===e.Target)?.Name||'已移除':'本机'}}<small>{{date(e.At)}}</small></div><span>{{e.Result}}</span></div>
  <p v-if="!events.length">暂无授权记录。</p>
  <button class="line" @click="emit('open','连接历史')">查看完整操作记录<ArrowRight/></button>
 </template>
 <template v-if="page===pages[3]">
  <h3>第一次接入</h3>
  <ol><li>检查 OpenSSH 客户端和系统代理，准备可恢复的备用登录方式。</li><li>为日常监控和交互终端分别准备普通账户与独立密钥，只向服务器提供公钥。</li><li>填写地址，核对服务商控制台提供的 ED25519 指纹，再连接。</li></ol>
  <div class="row"><button class="primary" @click="emit('open','接入向导')">开始接入<ArrowRight/></button><button class="line" @click="emit('open','迁移旧版配置')">从旧版迁移</button></div>
  <h3>常见问题</h3>
  <details><summary>找不到 OpenSSH 或代理不可用</summary><p>在 Windows 可选功能中确认已安装 OpenSSH 客户端，请设备管理员检查 OpenSSH Authentication Agent 服务，再重新检测。程序不会修改服务。</p></details>
  <details><summary>认证失败或文件不可访问</summary><p>先检查对应账户的公钥是否已加载并在远端授权，再核对 SFTP、目标目录和读写权限。不要发送私钥、口令或 PIN。</p></details>
  <details><summary>升级或迁移后需要重新核对指纹</summary><p>旧版迁移会清除原信任和写入名单。请独立核对指纹，有冲突时暂停连接。手动升级前请退出 M6.5 并保留加密备份。</p></details>
 </template>
</div>
</template>
<style scoped>
:global(.dialog.safetyDialog){width:min(670px,92vw)}
.safety{display:grid;gap:13px;grid-template-columns:minmax(0,1fr)}
nav,.secure,.pick,.audit,.checks{display:flex;align-items:center;gap:10px}
nav{border-bottom:1px solid var(--line);gap:2px;flex-wrap:wrap}
:global(.dialog.safetyDialog:has(.inspection)){width:min(820px,94vw)}
nav button{color:var(--dim);padding:7px 14px;border-radius:0;border:0;border-bottom:2px solid transparent;background:transparent}
nav button[aria-pressed=true]{border-color:var(--blue);color:var(--ink)}
.secure{color:var(--green)}.secure span{color:var(--dim)}
.checks div,.list,details,.audit,.risk{border-radius:6px;background:#15181e;border:1px solid var(--line);padding:10px 13px}
.checks div{flex:1;color:var(--dim)}strong{display:block;font-size:15px;color:var(--ink);margin-top:3px}
.pick select{min-width:0;flex:1;color:var(--ink);background:#13161c;padding:7px 10px;border:1px solid #363c49;border-radius:5px}
.risk{color:#f1c48d;border-left:3px solid #dca366}
p,h3,ol{margin:0}h3{font-size:13px}li{padding:3px 0;color:#c0c7d4}ol{padding-left:22px}
summary{margin:0;cursor:pointer;color:#cad1df}details[open] summary{margin-bottom:10px}
.list div{display:grid;grid-template-columns:105px 1fr;color:#bac2d0;padding:3px 0}
.list b{font-weight:500;color:var(--green)}.list b.attention{color:#f1c48d}
.audit{justify-content:space-between;overflow-wrap:anywhere}.audit small{display:block;color:var(--dim)}
.summary{white-space:pre-wrap;line-height:1.8}
</style>
