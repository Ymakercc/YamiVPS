<script setup lang="ts">
import {ref,computed,onMounted,onBeforeUnmount,watch,nextTick} from 'vue'
import {ShieldCheck,Check,ShieldAlert,RefreshCw,ArrowRight,ArrowLeft,Server,KeyRound,Monitor,ChevronRight,Plus,Trash2} from '@lucide/vue'
import {blank,bridge,routeName,type PublicIdentity,type Host,type Setup,type Report} from './types'
import KeyPanel from './KeyPanel.vue'
const props=defineProps<{initial:Host,hosts:Host[],manager:boolean,busy:boolean}>()
const emit=defineEmits<{close:[],pending:[on:boolean],save:[p:Host,connect:boolean],advanced:[p:Host],edit:[p:Host]}>()
const steps=['本机环境','服务器','登录身份','接入检查']
const roles=['日常','文件','终端'] as const
const users=['User','FilesUser','Admin'] as const
const keys=['Identity','FilesKey','AdminKey'] as const
type Role=0|1|2
const draft=ref<Host>({...blank(),...props.initial})
const step=ref(props.initial.ID?2:0),role=ref<Role>(0)
const enabled=ref([true,!!draft.value.FilesUser,!!draft.value.Admin])
const setup=ref<Setup>({OpenSSH:false,Agent:false,Detail:'正在检查…',Keys:[]})
const info=ref<Report>(),missing=ref(''),error=ref(''),loading=ref(false),checking=ref(false),pending=ref(false)
let seq=0,alive=true
const frozen=computed(()=>props.busy||pending.value||loading.value||checking.value)
const account=computed({get:()=>draft.value[users[role.value]],set:v=>draft.value[users[role.value]]=v})
const chosen=computed({get:()=>draft.value[keys[role.value]],set:v=>draft.value[keys[role.value]]=v})
const used=computed(()=>keys.filter((_,i)=>i!==role.value).map(k=>draft.value[k]).filter(Boolean))
const absent=computed(()=>Array.from(new Set(props.hosts.flatMap(h=>keys.map(k=>h[k])).filter(fp=>fp&&!setup.value.Keys.some(k=>k.Fingerprint===fp)))))
const identityIssue=computed(()=>{
 const p=draft.value
 if(!setup.value.Agent)return '请先让 SSH Agent 正常运行。'
 if(!setup.value.OpenSSH)return '请安装系统 OpenSSH 客户端后重新检测。'
 const seen=new Set<string>(),seenKeys=new Set<string>()
 for(const i of [0,1,2] as const){
  if(!enabled.value[i])continue
  const name=p[users[i]],fp=p[keys[i]],label=roles[i]
  if(name==='root')return '请让管理员准备非 root 的'+label+'账户，保留原有恢复入口。'
  if(!/^[a-z_][a-z0-9_-]{0,31}$/.test(name))return label+'账户需以小写字母或下划线开头，可用数字和短横线，最长 32 位。'
  if(seen.has(name))return '每个身份都需要不同的账户。'
  if(!setup.value.Keys.some(k=>k.Fingerprint===fp))return '请选择已加载的'+label+'公钥。'
  if(seenKeys.has(fp))return '不同身份不得使用同一把密钥。'
  seen.add(name);seenKeys.add(fp)
 }
 return ''
})
const newAccess=computed(()=>!!props.initial.ID && (props.initial.Admin!==draft.value.Admin || props.initial.AdminKey!==draft.value.AdminKey || props.initial.Address!==draft.value.Address || props.initial.Port!==draft.value.Port))
function profile(){
 const h={...draft.value}
 if(newAccess.value){h.ServiceAccess='';h.ContainerAccess=''}
 return h
}
const validPort=(v:number)=>Number.isInteger(v)&&v>=1&&v<=65535
const addressOK=computed(()=>!!draft.value.Name&&!!draft.value.Address&&validPort(draft.value.Port)&&(!draft.value.SOCKS||validPort(draft.value.ProxyPort)))
function hold(on:boolean){pending.value=on;emit('pending',on)}
function clear(){info.value=undefined;error.value=''}
function go(to:number){
 if(frozen.value)return
 clear();step.value=to
 nextTick(()=>{document.querySelector('.setupDialog .dialogbody')?.scrollTo(0,0)})
}
function removeRole(){
 if(!role.value)return
 enabled.value[role.value]=false
 account.value='';chosen.value=''
 if(role.value===2){draft.value.ServiceAccess='';draft.value.ContainerAccess=''}
 role.value=0
}
function added(k:PublicIdentity){
 if(!setup.value.Keys.some(v=>v.Fingerprint===k.Fingerprint))setup.value.Keys.push(k)
}
async function refresh(){
 if(frozen.value)return
 const id=++seq
 clear();loading.value=true
 try{
  const v:Setup=await bridge().LocalSetup()
  if(alive&&id===seq)setup.value={...v,Keys:v.Keys||[]}
 }catch(e){
  if(alive&&id===seq){setup.value={OpenSSH:false,Agent:false,Keys:[],Detail:'本机检测失败'};error.value=String(e)}
 }finally{if(alive&&id===seq)loading.value=false}
}
async function inspect(){
 if(frozen.value||identityIssue.value||!addressOK.value)return
 const id=++seq
 clear();checking.value=true
 try{
  const v:Report=await bridge().Preflight(profile())
  if(id===seq&&alive){
   info.value=v
   await nextTick()
   const body=document.querySelector('.setupDialog .dialogbody')
   if(body&&id===seq&&alive)body.scrollTo(0,body.scrollHeight)
  }
 }catch(e){if(id===seq&&alive)error.value=String(e)}
 finally{if(alive&&id===seq)checking.value=false}
}
function save(connect:boolean){
 if(!info.value?.Ready||info.value.Conflict||identityIssue.value||frozen.value||!addressOK.value)return
 emit('save',profile(),connect)
}
watch(draft,clear,{deep:true})
onMounted(refresh)
onBeforeUnmount(()=>{alive=false;seq++})
</script>
<template>
<div class="onboarding">
 <nav v-if="!manager" class="stepStrip" aria-label="接入步骤">
  <template v-for="(label,i) in steps" :key="label">
   <button type="button" :class="{now:step===i,done:i<step}" :aria-current="step===i?'step':undefined" :disabled="i>=step||frozen" @click="go(i)">
    <span><Check v-if="i<step"/><template v-else>{{i+1}}</template></span>{{label}}
   </button><i v-if="i<3"/>
  </template>
 </nav>
 <template v-if="!manager&&step===0">
  <h2>先检查这台电脑</h2>
  <p>本步骤只读取本机环境。在最后一步点“开始检查”前，不会联系服务器。</p>
  <div class="setupCard">
   <div class="checkRow"><ShieldCheck/><div class="grow"><strong>Windows Hello</strong><small>工作区已解锁。新建密钥及首次信任仍需单独验证。</small></div><span class="passMark">已验证</span></div>
   <div class="checkRow"><Monitor/><div class="grow"><strong>OpenSSH 客户端</strong><small>{{loading?'正在检测…':setup.OpenSSH?'使用 Windows 系统客户端。':'请在 Windows 可选功能中安装 OpenSSH 客户端，或联系设备管理员。'}}</small></div><span :class="setup.OpenSSH?'passMark':'caution'">{{loading?'检查中':setup.OpenSSH?'可用':'未找到'}}</span></div>
   <div class="checkRow"><KeyRound/><div class="grow"><strong>SSH Agent</strong><small>{{setup.Detail}}</small></div><span :class="setup.Agent?'passMark':'caution'">{{loading?'检查中':setup.Agent?setup.Keys.length+' 把公钥':'需处理'}}</span></div>
  </div>
  <div class="setupTip"><ShieldCheck/> <div>准备好服务器地址、普通账户和独立渠道提供的主机指纹。只有 root 登录方式？请先让管理员准备普通账户。没有密钥可以在第三步生成。</div></div>
  <button class="line" :disabled="frozen" @click="refresh"><RefreshCw/>重新检测环境</button>
 </template>
 <template v-else-if="!manager&&step===1">
  <h2>填写服务器地址</h2>
  <p>使用服务商提供的真实主机名或 IP。此处不解析个人 SSH 配置中的别名和命令。</p>
  <div class="row"><label>名称<input v-model.trim="draft.Name" maxlength="48" placeholder="例如 东京开发机" autocomplete="off"></label>
   <label>分组（可选）<input v-model.trim="draft.Group" maxlength="48" placeholder="未分组"></label></div>
  <div class="row"><label style="flex:3">主机名或 IP<input v-model.trim="draft.Address" maxlength="253" placeholder="server.example.com" autocomplete="off"></label>
   <label>SSH 端口<input v-model.number="draft.Port" type="number" min="1" max="65535"></label></div>
  <div class="routeBox">
   <div class="row"><label>网络路径<select v-model="draft.SOCKS" aria-label="网络路径" @change="draft.ProxyPort=draft.SOCKS?10808:0">
    <option :value="false">直连</option><option :value="true">本机 SOCKS5</option></select></label>
    <template v-if="draft.SOCKS"><label>代理地址<input readonly value="127.0.0.1"></label>
    <label>代理端口<input type="number" min="1" max="65535" v-model.number="draft.ProxyPort" aria-label="代理端口"></label></template>
   </div>
   <small>{{draft.SOCKS?'10808 是示例，请核对本机免认证代理的端口。域名由代理解析，失败时停止，禁止回退直连。':'直接连接目标，不使用系统代理或 ProxyCommand。'}}</small>
  </div>
  <p v-if="!validPort(draft.Port)||(draft.SOCKS&&!validPort(draft.ProxyPort))" class="caution">端口必须是 1 到 65535 的整数。</p>
 </template>
 <template v-else-if="manager||step===2">
  <template v-if="manager">
   <div class="setupTitle"><div><h2>本机公钥</h2><small>{{setup.Detail}} · {{setup.Keys.length}} 把可用</small></div><KeyRound/></div>
   <p>这里只列出当前 Windows 账户的公钥。检查关联档案后再换钥，保留原有登录方式。</p>
  </template>
  <template v-else>
   <h2>选择登录身份</h2>
   <div class="roleTabs">
    <button v-for="(r,i) in roles" :key="r" :aria-pressed="role===i" :disabled="frozen" @click="role=i as Role">
     {{r}}账户<small>{{i===0?'必需':enabled[i]?'已启用':'可选'}}</small>
    </button>
   </div>
   <p>{{['用于监控和预设查询。默认也用于浏览文件。只读限制由客户端执行，远端权限由服务器决定。','如需单独的 SFTP 身份，请让管理员在服务器上限制文件写权限。','用于交互终端及管理目录。建议选择无 sudo 的普通账户。服务和容器写入名单默认留空。'][role]}}</p>
  </template>
  <div v-if="!manager&&!enabled[role]" class="setupCard optionalRole">
   <button class="line" @click="enabled[role]=true"><Plus/>配置独立{{roles[role]}}账户</button>
   <small>只需监控时，可跳过此项。</small>
  </div>
  <template v-else>
   <div v-if="!manager" class="row roleUser">
    <label>{{roles[role]}}账户名<input v-model.trim="account" :disabled="frozen" maxlength="32" placeholder="普通 Linux 账户" autocomplete="off"></label>
    <button v-if="role" class="line" :disabled="frozen" @click="removeRole"><Trash2/>移除此身份</button>
   </div>
   <KeyPanel :key="role" :role="manager?'':roles[role]" :hosts="hosts" :setup="setup" :model-value="manager?missing:chosen" :blocked="manager?[]:used" :waiting="frozen"
    @update:model-value="manager?missing=$event:chosen=$event" @added="added" @pending="hold" @refresh="refresh"/>
  </template>
  <template v-if="manager">
   <div v-if="absent.length" class="missingList"><h3>已引用但未加载</h3>
    <button v-for="fp in absent" :key="fp" class="line monoID" :disabled="frozen" @click="missing=fp">{{fp}}</button>
   </div>
   <details open class="helpBox"><summary>更换或撤销密钥</summary>
    <ol>
     <li>先确认服务商控制台或其他管理入口可用。为目标身份生成或选择新密钥。</li>
     <li>请管理员将新公钥追加到正确账户，保留旧公钥。选择下方关联档案更新身份。</li>
     <li>先核对主机指纹，再验证新登录和该身份的实际功能。确认所有引用都已处理后，才由管理员从服务器撤销旧公钥。</li>
     <li>丢失设备时，请管理员尽快在所有相关服务器撤销公钥并终止旧会话。移除本机档案不会撤销远端权限，也不会删除 Agent 密钥。</li>
    </ol>
   </details>
   <h3 v-if="hosts.length">选择要更新的档案</h3>
   <button v-for="h in hosts" :key="h.ID" class="item keyHost" :disabled="frozen" @click="emit('edit',h)"><Server/><span class="grow ellipsis">{{h.Name}}<small>{{h.User}} · {{routeName(h)}}</small></span>编辑身份<ChevronRight/></button>
  </template>
  <template v-else>
   <details class="helpBox"><summary>如何让服务器接受这把公钥？</summary>
    <p>在服务商控制台或现有管理入口中，请管理员为目标普通账户登记公钥到其 .ssh/authorized_keys，保留其他密钥。目录及文件通常分别设为 0700、0600，所有者应为目标账户。不要把私钥或账户密码粘贴到这里。</p>
    <p>文件管理写入要求 SFTP 从 /home/&lt;终端账户&gt; 开始，并由该账户拥有权限为 0700 的 YamiVPS 目录。受管设备、特殊路径或只读 SFTP 需联系管理员核实。</p>
   </details>
   <p class="caution" v-if="identityIssue" role="status">{{identityIssue}}</p>
   <p v-else-if="initial.ID" class="caution">变更身份会断开原会话。请保留旧公钥，验证新身份后再撤销。移除终端身份会清空写入名单。</p>
  </template>
 </template>
 <template v-else>
  <h2>核对接入信息</h2>
  <div class="reportTarget"><strong>{{draft.Name}}</strong><small>{{draft.Address}} · {{draft.Port}}　{{routeName(draft)}}</small>
   <template v-for="(r,i) in roles" :key="r"><small v-if="enabled[i]">{{r}} · {{draft[users[i]]}}　<span class="monoID">{{draft[keys[i]]}}</span></small></template>
  </div>
  <p class="caution" v-if="newAccess">目标或终端身份变化，保存后将断开原连接并清空服务和容器写入名单。</p>
  <p>检查会联系目标并读取主机公钥，不登录、不授信、不保存档案。账户权限和系统兼容性还需实际登录验证。</p>
  <button class="line" :disabled="frozen" @click="inspect"><RefreshCw/>{{checking?'正在检查…':info?'重新检查':'开始检查'}}</button>
  <div v-if="info" class="routeReport" aria-live="polite">
   <div v-for="r in info.Checks" :key="r.Label" class="reportLine">
    <Check v-if="r.OK" aria-label="通过"/><ShieldAlert v-else class="amber" aria-label="需关注"/><span>{{r.Label}}</span><span>{{r.Detail}}</span>
   </div>
   <template v-if="info.Fingerprint"><p>候选主机指纹 · ED25519</p><code>{{info.Fingerprint}}</code></template>
   <p class="caution" v-if="info.Conflict">与已信任的记录冲突，请停止并联系服务器管理员。</p>
   <p v-else-if="info.Ready" class="setupNote">接入条件已具备。首次连接还需用独立渠道的指纹核对主机，并完成 Windows Hello 验证。</p>
   <p v-else class="caution">请处理上方提示，再重新检查。</p>
  </div>
 </template>
 <p v-if="error" class="warn" role="alert">{{error}}</p>
 <div class="setupFoot">
  <button v-if="!manager" class="text" :disabled="frozen" @click="emit('advanced',profile())">高级表单</button>
  <span class="grow"></span>
  <button class="line" v-if="manager||step===0" :disabled="pending||busy" @click="emit('close')">{{manager?'完成':'取消'}}</button>
  <button v-else class="line" :disabled="frozen" @click="go(step-1)"><ArrowLeft/>上一步</button>
  <template v-if="!manager">
   <button v-if="step<3" class="primary" :disabled="frozen||(step===1&&!addressOK)||(step===2&&!!identityIssue)" @click="go(step+1)">下一步<ArrowRight/></button>
   <template v-else>
    <button class="line" :disabled="!info?.Ready||frozen||info?.Conflict" @click="save(false)">仅保存</button>
    <button class="primary" :disabled="!info?.Ready||frozen||info?.Conflict" @click="save(true)">保存并连接<ArrowRight/></button>
   </template>
  </template>
 </div>
</div>
</template>
