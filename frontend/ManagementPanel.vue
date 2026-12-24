<script setup lang="ts">
import {computed,onBeforeUnmount,onMounted,ref,nextTick,watch} from 'vue'
import {ArrowRight,Server,ShieldCheck} from '@lucide/vue'
import {bridge,type Sample,type FleetRow,type Host as Monitor} from './types'
import ManagedSession from './ManagedSession.vue'
import {api,type Profile,type Host,type Session} from './managed'
const props=defineProps<{balanced?:boolean,monitors:Monitor[],readings:FleetRow[],visible:boolean,covered:boolean,filter:string,status:(id:string)=>string|undefined}>()
const emit=defineEmits<{legacy:[id?:string,connect?:boolean],lock:[],migrate:[]}>()
const blank=():Profile=>({ID:'',Name:'',Group:'',User:'',Address:'',Port:22,Method:'password',Identity:'',ProxyPort:0,SOCKS:false})
const draft=ref(blank()),hosts=ref<Host[]>([]),keys=ref<string[]>([]),root=ref(false),confirmRemove=ref(false)
const label=ref({Name:'',Group:''})
const opened=ref<string[]>([]),area=ref<HTMLElement>()
const tabsOpen=computed(()=>opened.value.map(id=>hosts.value.find(h=>h.ID===id)).filter((h):h is Host=>!!h))
function remember(id:string){
 if(!id)return
 if(!opened.value.includes(id))opened.value.push(id)
 void nextTick(()=>document.querySelector('.tabs [role="tab"][aria-selected="true"]')?.scrollIntoView({inline:'nearest',block:'nearest'}))
}

const active=ref(''),token=ref(''),busy=ref(false),error=ref(''),notice=ref('')
const quick=(h:Host)=>!!h.Fingerprint&&!h.Blocked&&(h.Method==='agent'||!!props.balanced)&&h.User!=='root'
const trial=ref(false),remoteEnd=ref(0),connecting=ref(''),phase=ref('')
const phases:Record<string,string>={
 keys:'正在检查本机密钥…',probe:'正在核对主机指纹…',login:'正在建立 SSH 连接…',
 target:'请在主机核对窗口确认。远程看不到窗口时请使用临时远程测试版，90 秒内未确认会自动取消。',
 hello:'请在 Windows Hello 中验证。若远程工具无法显示系统窗口，请在本机完成或取消。',
 password:'请在本机受保护的窗口输入单次密码。未输入会自动取消。'
}
let attempt=0
async function login(id:string,asRoot:boolean){
 const current=++attempt
 connecting.value=id;phase.value='probe'
 let checking=false
 const watchStage=window.setInterval(async()=>{
  if(checking||disposed)return
  checking=true
  try{
   const s=await api().Status()
   if(!disposed&&current===attempt&&s.Pending&&s.Active===id&&s.Stage)phase.value=s.Stage
  }catch{/* The login result and sync handle lock and errors. */}
  finally{checking=false}
 },250)
 try{await api().Connect(id,asRoot)}
 finally{clearInterval(watchStage);attempt++;connecting.value='';phase.value=''}
}
const sessions=ref<Session[]>([]),samples=ref<Record<string,Sample>>({})
const pages=new Map<string,InstanceType<typeof ManagedSession>>()
const screen=ref<'home'|'profile'|'monitor'>('home')
const selected=computed(()=>hosts.value.find(h=>h.ID===draft.value.ID))
const unsaved=ref(blank()),monitorID=ref('')
const monitor=computed(()=>props.monitors.find(h=>h.ID===monitorID.value))
const session=(id:string)=>sessions.value.find(s=>s.ID===id)
const cards=computed(()=>sessions.value.flatMap(s=>{
 const host=hosts.value.find(h=>h.ID===s.ID)
 return host?[{host,...s}]:[]
}))
const freshReadings=computed(()=>new Map(props.readings.filter(r=>r.Fresh).map(r=>[r.ID,r])))
const alarms=computed(()=>new Map(props.readings.filter(r=>r.Alerts).map(r=>[r.ID,r.Alerts])))
const percent=(n:number)=>n<0?'—':n.toFixed(1)+'%'
const usage=(r:FleetRow)=>`CPU ${percent(r.CPU)}　内存 ${percent(r.Memory)}　磁盘 ${percent(r.Disk)}`
const total=computed(()=>hosts.value.length+props.monitors.length)
const match=(h:{Name:string,Address:string,Group:string})=>[h.Name,h.Address,h.Group].join(' ').toLowerCase().includes(props.filter.trim().toLowerCase())
const managedRows=computed(()=>hosts.value.filter(match)),monitorRows=computed(()=>props.monitors.filter(match))
const reported=new Set<string>()
let initial=true,disposed=false,timer=0,seq=0,polling=false
function select(h?:Host,fetchKeys=true){
 const p=blank()
 if(h)Object.assign(p,Object.fromEntries(Object.keys(p).map(k=>[k,h[k as keyof Profile]])))
 draft.value=h?p:{...unsaved.value};label.value={Name:p.Name,Group:p.Group};remember(p.ID);root.value=false;confirmRemove.value=false
 screen.value='profile'
 if(fetchKeys&&draft.value.Method==='agent'&&!session(p.ID))void loadKeys()
}
async function loadKeys(){
 const p=draft.value
 keys.value=[];error.value=''
 try{const list=await bridge().Keys();if(p===draft.value&&p.Method==='agent')keys.value=list??[]}
 catch{if(p===draft.value&&p.Method==='agent')error.value='无法读取 Windows SSH Agent，请检查服务及已加载的公钥。'}
}

async function sync(){
 const n=++seq,s=await api().Status()
 if(disposed||n!==seq)return
 hosts.value=s.Hosts??[]
 remoteEnd.value=s.RemoteUntil??0
 trial.value=!!s.RemoteAdminTest

 const next=s.Sessions??[]
 for(const prior of sessions.value)if(!next.some(t=>t.Instance===prior.Instance))delete samples.value[prior.ID]
 sessions.value=next
 if(active.value&&!s.Token&&!s.Pending&&!busy.value){
  notice.value='管理连接已结束。点击主机可重新连接。'
  select(hosts.value.find(h=>h.ID===active.value))
 }
 for(const n of next)if(n.Lost&&!reported.has(n.Instance)){
  reported.add(n.Instance)
  notice.value=(hosts.value.find(h=>h.ID===n.ID)?.Name||'主机')+' 已重新连接，主机指纹一致。断线时的 '+n.Lost+' 个终端已结束，请核对远端任务。'
 }
 active.value=s.Token?s.Active:''
 token.value=s.Token||''
 if(initial){
  initial=false
  if(!total.value)select()
 }
 if(active.value&&draft.value.ID!==active.value)select(hosts.value.find(h=>h.ID===active.value))
}
async function action(fn:()=>Promise<void>){
 if(busy.value||disposed)return
 busy.value=true;closing.value="";seq++;error.value='';notice.value=''
 try{await fn()}catch(e){error.value=(e instanceof Error?e.message:String(e)).replace(/^Error:\s*/,'');root.value=false}
 finally{if(!disposed)try{await sync()}catch{emit('lock')}busy.value=false}
}
function toggleAdmin(id:string,enable:boolean){
 const t=token.value
 void action(async()=>{
  if(!t||id!==active.value||!await pages.get(id)?.ready())throw Error('请先完成当前操作或取消修改。')
  if(disposed||id!==active.value||t!==token.value||!props.visible||props.covered)throw Error('请回到当前主机后重试。')
  await api().SetAdmin(id,t,enable)
 })
}
function saveDraft(){
 if(screen.value==='profile'&&!draft.value.ID)unsaved.value={...draft.value}
}
async function move(to=''){
 const from=active.value
 if(from===to)return
 if(from&&!await pages.get(from)?.ready())throw Error('请先完成当前操作或取消修改。')
 await api().Switch(from,token.value,to,session(to)?.Instance??'')
 if(disposed)return
 await sync()
 if(active.value!==to)throw Error('会话已变化，请重新选择主机。')
}
function choose(h?:Host){
 if(h&&active.value===h.ID)return
 if(h&&screen.value==='profile'&&draft.value.ID===h.ID&&!session(h.ID)){if(h.Method==='agent')void loadKeys();return}
 void action(async()=>{
  saveDraft()
  await move(h&&session(h.ID)?h.ID:'')
  if(!disposed)select(h)
 })
}
function home(){
 void action(async()=>{
  saveDraft();await move()
  draft.value=blank();root.value=false;screen.value='home'
 })
}
function viewMonitor(h:Monitor){
 void action(async()=>{
  saveDraft();await move()
  draft.value=blank();root.value=false;monitorID.value=h.ID;screen.value='monitor'
 })
}
// Trust is not copied. The first management login still compares the fingerprint.
function manageMonitor(h:Monitor){
 void action(async()=>{
  saveDraft();await move()
  unsaved.value={...blank(),Name:h.Name,Group:h.Group,Address:h.Address,Port:h.Port,User:h.User,Method:'agent',Identity:h.Identity,SOCKS:h.SOCKS,ProxyPort:h.ProxyPort}
  select()
 })
}
function legacy(id?:string,connect=false){
 void action(async()=>{saveDraft();await move();if(!disposed)emit('legacy',id,connect)})
}
function visit(h:Host){
 if(busy.value||props.covered||!props.visible)return
 if(!session(h.ID)&&quick(h))void openHost(h)
 else choose(h)
}
function openProfile(id?:string){
 if(id){const h=hosts.value.find(x=>x.ID===id);if(h)visit(h)}
 else home()
}
// Only display metadata crosses into the shared navigation.
const navigation=computed(()=>({
 home:screen.value==='home',selected:draft.value.ID,monitor:screen.value==='monitor'?monitorID.value:'',
 busy:busy.value,connected:sessions.value.length,current:active.value,
 hosts:hosts.value.map(h=>({ID:h.ID,Name:h.Name,Address:h.Address,Group:h.Group,User:h.User,Port:h.Port,
  online:!!session(h.ID),blocked:h.Blocked,quick:quick(h)})),
 tabs:tabsOpen.value.map(h=>({ID:h.ID,Name:h.Name,title:h.User+'@'+h.Address+' · '+h.Port,online:!!session(h.ID)}))
}))
async function park(){
 if(disposed||busy.value)return false
 let done=false
 await action(async()=>{saveDraft();await move();done=!disposed})
 return done&&!disposed&&!active.value
}
function connectByID(id:string){
 const h=hosts.value.find(x=>x.ID===id)
 if(h)void openHost(h)
}
function closeByID(id:string){
 const h=hosts.value.find(x=>x.ID===id)
 if(h&&!busy.value)closeTab(h)
}
defineExpose({navigation,openProfile,viewMonitor,add:()=>choose(),park,connectByID,closeByID})
const closing=ref(""),retain=ref(false)
function closeTab(h:Host,keep=false){
 const current=session(h.ID)
 if(current&&closing.value!==current.Instance){retain.value=keep;closing.value=current.Instance;return}
 closing.value=''
 void action(async()=>{
  if(current){
   if(h.ID===active.value&&!await pages.get(h.ID)?.ready())throw Error('请先完成当前操作或取消修改。')
   await api().CloseTab(h.ID,current.Instance)
   await sync()
  }
  if(!keep)opened.value=opened.value.filter(id=>id!==h.ID)
  if(h.ID===draft.value.ID){
   if(keep)select(h)
   else {screen.value='home';draft.value=blank();root.value=false}
  }
 })
}
async function openHost(h:Host){
 if(disposed||props.covered)return
 if(busy.value){
  if(quick(h))return
  await new Promise<void>(resolve=>{
   const stop=watch(busy,()=>{stop();clearTimeout(limit);resolve()})
   const limit=setTimeout(()=>{stop();resolve()},1000)
  })
  if(busy.value||disposed||draft.value.ID!==h.ID||props.covered)return
 }
 if(!props.visible||active.value===h.ID)return
 if(session(h.ID)||h.Blocked||h.User==='root'){choose(h);return}
 void action(async()=>{
  saveDraft();await move();if(disposed)return
  select(h,false)
  if(h.Method==='agent'){
   phase.value='keys'
   try{await loadKeys()}finally{phase.value=''}
   if(!keys.value.includes(h.Identity))throw Error('请先在 Windows SSH Agent 加载对应密钥。')
  }
  if(sessions.value.length>=4)throw Error('已达到 4 台管理连接上限，请先断开一个会话。')
  if(!disposed&&props.visible&&!props.covered&&draft.value.ID===h.ID)await login(h.ID,false)
 })
}
function submit(connect:boolean){
 const p={...draft.value},opt=root.value
 if(connect&&p.User==='root'&&!opt)return
 void action(async()=>{
  if(connect&&sessions.value.length>=4)throw Error('已达到 4 台管理连接上限，请先断开一个会话。')
  const id=p.ID||await api().Save(p)
  if(!p.ID)unsaved.value=blank()
  draft.value.ID=id
  await sync();remember(id)
  if(!connect){notice.value='已保存主机配置。首次连接仍需独立核对指纹。';return}
  if(disposed)return
  root.value=false
  if(props.visible&&!props.covered)await login(id,p.User==='root'&&opt)
 })
}
// Address, account and path stay fixed. The host verifies this again.
function rename(){
 const h=selected.value,next={Name:label.value.Name.trim(),Group:label.value.Group.trim()}
 if(!h||!next.Name||next.Name===h.Name&&next.Group===h.Group)return
 const p={...draft.value,...next}
 void action(async()=>{
  const id=await api().Save(p)
  await sync()
  if(!disposed&&draft.value.ID===id)select(hosts.value.find(x=>x.ID===id),false)
  notice.value='已更新名称与分组。主机指纹和登录方式未变。'
 })
}
function remove(){
 if(!confirmRemove.value){confirmRemove.value=true;return}
 void action(async()=>{const id=draft.value.ID;await api().Remove(id);opened.value=opened.value.filter(v=>v!==id);draft.value=blank();screen.value='home'})
}
async function tick(){
 if(busy.value||disposed||polling)return
 polling=true
 try{await sync()}catch{emit('lock')}finally{polling=false}
}
watch(()=>props.visible,v=>{if(!v){root.value=false;confirmRemove.value=false}})
onMounted(()=>{void tick();timer=window.setInterval(tick,1000)})
onBeforeUnmount(()=>{disposed=true;clearInterval(timer);pages.clear()})
</script>
<template>
<div class="manager">
 <div class="host-pages">
  <Teleport defer to="#managed-confirmation">
  <div v-if="closing&&cards.some(s=>s.Instance===closing)" class="risk row">断开 {{cards.find(s=>s.Instance===closing)?.host.Name}}？终端将关闭，远端任务可能继续运行。
   <button @click="closing=''">取消</button>
   <button @click="closeTab(cards.find(s=>s.Instance===closing)!.host,retain)">确认断开</button>
  </div>
  </Teleport>
  <p v-if="remoteEnd" class="sharing-notice"><ShieldCheck :size="14"/> 临时远程查看至 {{new Date(remoteEnd).toLocaleTimeString('zh-CN',{hour:'2-digit',minute:'2-digit',hour12:false})}}，届时自动锁定。{{trial?'指定主机可验证后进入只读管理员模式，禁止传输、终端和变更。':'管理主机仅限普通密钥浏览，敏感操作请在本机完成。'}}</p>
  <p role="alert" v-if="error||notice" :class="error?'risk':'hint'">{{error||notice}}</p>
  <main v-if="!active" ref="area">
   <section v-if="screen==='home'" class="dashboard">
    <div class="bar"><h1>全部主机</h1><span class="grow"/><small>共 {{total}} 台　·　管理已连接 {{sessions.length}} 台<span v-if="monitors.length">　·　持续监控 {{monitors.length}} 台</span></small></div>
    <div class="inventory">
     <div class="inventoryItem" v-for="h in managedRows" :key="h.ID">
     <button @click="$event.detail<2&&visit(h)">
      <span class="row"><Server/><strong>{{h.Name}}</strong><span class="grow"/><small v-if="alarms.get(h.ID)" class="alarm">{{alarms.get(h.ID)}} 条告警</small><small :class="{good:session(h.ID)}">{{h.Blocked?'指纹冲突':session(h.ID)?.Recovering?'重连中':session(h.ID)?'已连接':'未连接'}}</small></span>
      <small>{{h.User}}@{{h.Address}} · {{h.Port}}</small>
      <span v-if="session(h.ID)&&freshReadings.has(h.ID)" class="snapshot">{{usage(freshReadings.get(h.ID)!)}}</span>
      <span v-else-if="samples[h.ID]&&session(h.ID)" class="snapshot">上次采样　CPU {{samples[h.ID].CPU.toFixed(1)}}%　内存 {{samples[h.ID].Memory.toFixed(1)}}%</span>
      <small v-else-if="quick(h)&&!session(h.ID)" class="quick">{{h.Method==='agent'?'SSH Agent':'输入密码'}}　·　单击连接</small>
      <small v-else>{{h.Method==='agent'?'SSH Agent':'单次密码'}}　·　{{h.Fingerprint?'指纹已核验':h.Imported?'首次连接会比对备份中的指纹':'首次连接需核对指纹'}}</small>
     </button>
     <button v-if="quick(h)&&!session(h.ID)" class="details" :aria-label="'主机设置 '+h.Name" @click="choose(h)">主机设置</button>
     </div>
     <button v-for="h in monitorRows" :key="'monitor'+h.ID" @click="viewMonitor(h)">
      <span class="row"><Server/><strong>{{h.Name}}</strong><span class="grow"/><small>{{status(h.ID)||'未连接'}}</small></span>
      <small>{{h.Address}} · {{h.Port}}　·　持续监控</small>
      <span v-if="freshReadings.has(h.ID)" class="snapshot">{{usage(freshReadings.get(h.ID)!)}}</span>
      <small v-else>暂无有效采样</small>
     </button>
    </div>
    <p v-if="!total">使用左侧“添加服务器”保存第一台主机。</p>
    <p v-else-if="!managedRows.length&&!monitorRows.length">没有匹配的主机</p>
   </section>
   <section v-else-if="screen==='monitor'">
    <template v-if="monitor"><small>监控与双账户</small><h1>{{monitor.Name}}</h1><p>{{monitor.Address}} · {{monitor.Port}}　{{status(monitor.ID)||'未连接'}}</p>
    <button class="primary" @click="legacy(monitor.ID,true)">打开监控会话 <ArrowRight/></button>
    <button v-if="!hosts.some(h=>h.Address===monitor!.Address&&h.Port===monitor!.Port)" @click="manageMonitor(monitor)">添加管理连接</button>
    <p>添加管理连接后，可以使用文件、服务、终端和部署。连接期间同样有历史和告警。</p></template>
    <p v-else>该主机已移除</p>
   </section>
  <form v-else @submit.prevent="submit(true)" autocomplete="off">
   <section v-if="selected" class="summary" :key="selected.ID">
    <div class="bar"><h1>{{selected.Name}}</h1><span class="grow"/><span class="state">{{selected.Blocked?'指纹冲突':'未连接'}}</span></div>
    <p class="endpoint">{{selected.User}}@{{selected.Address}} · {{selected.Port}}</p>
    <dl>
     <dt>认证方式</dt><dd>{{selected.Method==='agent'?'Windows SSH Agent':'单次密码'}}</dd>
     <dt>连接路径</dt><dd>{{selected.SOCKS?'本机 SOCKS5 · '+selected.ProxyPort:'直连'}}</dd>
     <dt>主机身份</dt><dd>{{selected.Blocked?'已隔离':selected.Fingerprint?'指纹已核验':selected.Imported?'已从备份导入，首次连接时比对':'待首次核对'}}</dd>
     <template v-if="selected.Group"><dt>分组</dt><dd>{{selected.Group}}</dd></template>
    </dl>
    <p>连接后可查看实时资源、文件目录和服务状态。</p>
    <details class="access"><summary>连接详情与档案管理</summary>
     <p v-if="selected.Fingerprint">主机指纹　{{selected.Fingerprint}}</p>
     <p v-if="selected.Identity">登录公钥　{{selected.Identity}}</p>
     <div class="extras">
      <label>名称<input v-model="label.Name" :disabled="busy" maxlength="96" @keydown.enter.prevent="rename"></label>
      <label>分组<input v-model="label.Group" :disabled="busy" maxlength="96" placeholder="可选" @keydown.enter.prevent="rename"></label>
     </div>
     <button type="button" :disabled="busy||!label.Name.trim()||label.Name.trim()===selected.Name&&label.Group.trim()===selected.Group" @click="rename">保存名称与分组</button>
     <button type="button" :disabled="busy" @click="remove">{{confirmRemove?'确认移除档案与指纹':'移除档案'}}</button>
    </details>
   </section>
   <template v-else>
   <button type="button" v-if="!selected" @click="legacy(undefined,true)">使用监控与双账户模式</button>
   <h1>添加服务器</h1>
   <p>连接后查看资源、文件目录和服务状态。切换标签保留连接，{{balanced?'锁定界面时也保持连接':'锁定工作区会结束全部管理会话'}}。</p>
   <p v-if="!selected&&!total" class="hint">用过旧版？<button type="button" :disabled="busy" @click="emit('migrate')">从旧版导入主机</button></p>
   <fieldset :disabled="busy">
    <label class="wide">主机地址<input v-model="draft.Address" required placeholder="主机名或 IP 地址" maxlength="253" spellcheck="false"></label>
    <label>端口<input v-model.number="draft.Port" type="number" min="1" max="65535" required></label>
    <label>用户名<input v-model="draft.User" @input="root=false" required placeholder="建议使用普通账户" maxlength="32" spellcheck="false"></label>
    <label class="wide">认证方式<select v-model="draft.Method" @change="draft.Identity='';draft.Method==='agent'&&loadKeys()"><option value="password">单次密码 · 核对主机后输入</option><option value="agent">Windows SSH Agent</option></select></label>
    <label v-if="draft.Method==='agent'" class="full">指定公钥指纹<select required v-model="draft.Identity"><option value="">选择已加载的公钥</option><option v-for="k in keys" :key="k">{{k}}</option><option v-if="draft.Identity&&!keys.includes(draft.Identity)" :value="draft.Identity">{{draft.Identity}} · 当前不可用</option></select></label>
    <details class="full" :open="draft.SOCKS||!!draft.Group"><summary>名称、分组与代理　·　{{draft.SOCKS?'本机 SOCKS5':'直连'}}</summary>
     <div class="extras"><label>名称<input v-model="draft.Name" placeholder="默认使用地址"></label><label>分组<input v-model="draft.Group" placeholder="可选"></label>
     <label>连接路径<select v-model="draft.SOCKS" @change="draft.ProxyPort=draft.SOCKS?10808:0"><option :value="false">直接连接</option><option :value="true">本机 SOCKS5</option></select></label>
     <label v-if="draft.SOCKS">127.0.0.1 端口<input v-model.number="draft.ProxyPort" type="number" required min="1" max="65535"></label></div>
    </details>
   </fieldset>
   <p class="hint"><ShieldCheck/> 首次连接请准备服务商提供的 ED25519 指纹，在原生窗口核对后完成 Windows Hello 验证。</p>
   </template>
   <label v-if="draft.User==='root'" class="risk"><input v-model="root" :disabled="busy" type="checkbox"> 我确认本次使用 root，此账户可以修改整台服务器。</label>
   <p v-if="selected?.Blocked" class="risk">指纹冲突，已隔离。请先通过独立渠道确认主机身份和变更原因。</p>
   <p v-if="phase" class="loginStage" role="status">{{phases[phase]}}</p>
   <p v-if="!busy&&draft.Method==='agent'&&!keys.includes(draft.Identity)" class="hint">{{selected?'对应密钥尚未加载，请在 Windows SSH Agent 加载后刷新。':'请选择已加载的密钥。'}}<button type="button" @click="loadKeys">刷新密钥</button></p>
   <div class="actions">
    <button v-if="!selected" type="button" :disabled="busy" @click="submit(false)">仅保存配置</button>
    <button class="primary" :disabled="busy||selected?.Blocked||draft.User==='root'&&!root||draft.Method==='agent'&&!keys.includes(draft.Identity)">{{busy?(connecting?'连接中…':'处理中…'):selected&&quick(selected)?'连接':'核对并连接'}} <ArrowRight/></button>
   </div>
  </form>
  </main>
  <ManagedSession v-for="s in cards" :inert="busy||active!==s.ID||!visible" v-show="active===s.ID&&visible" :key="s.Relaxed?s.Instance:s.Instance+':'+!!s.Admin"
   :relaxed="!!s.Relaxed" :recovering="!!s.Recovering" :settling="!!s.Settling" :terminals="s.Terminals??0"
   :ref="el=>{if(el)pages.set(s.ID,el as InstanceType<typeof ManagedSession>);else pages.delete(s.ID)}"
   :admin="!!s.Admin" :remote="!!remoteEnd" :local-only="s.AdminLocalOnly??!!remoteEnd" :has-sudo="!!s.HasSudo" @admin="toggleAdmin(s.ID,$event)"
   :navigating="busy" :online="s.host" :token="active===s.ID?token:''" :until="s.Until" :visible="active===s.ID&&visible&&!covered&&!s.Recovering"
   @disconnect="closeTab(s.host,true)" @sample="samples[s.ID]=$event"/>
 </div>
</div>
</template>
<style scoped>
@import './management-workspace.css';
form:has(.summary){margin:0;max-width:770px}
.summary{overflow-wrap:anywhere}
.summary h1{margin:0;font-size:24px}
.summary .state{flex-shrink:0;font-size:13px;color:#bbc2d2}
.endpoint{margin:8px 0;color:#a7b6d6}
dl{display:grid;grid-template-columns:100px minmax(0,1fr);gap:15px;padding:22px 0;margin:22px 0;border-block:1px solid #303644;font-size:14px}
dt,.access{color:#a7b1c3}
dd{margin:0}
.access{margin:14px 0 24px;font-size:13px}
.access button{color:#ffa894}
.dashboard h1{flex-shrink:0}
.inventory small{display:block}
.inventory{margin-top:24px;display:grid;grid-template-columns:repeat(auto-fit,minmax(min(305px,100%),1fr));gap:14px}
.inventory button{display:grid;justify-content:stretch;grid-template-columns:minmax(0,1fr);gap:12px;min-width:0;text-align:left;border:1px solid #373f50;background:#1c2029;padding:18px;border-radius:9px;overflow-wrap:anywhere;white-space:normal}
.inventoryItem{position:relative;min-width:0}
.inventoryItem>button:first-child{width:100%;height:100%}
.inventoryItem .quick{padding-right:72px}
.inventoryItem .details{position:absolute;bottom:11px;right:10px;border:0;background:transparent;padding:6px 8px;color:#b0baff;font-size:12px}
.host-pages .sharing-notice{display:flex;flex:0 0 auto;align-items:center;gap:8px;font-size:12px;line-height:18px;color:#e2c497;margin:0;padding:6px 18px;background:#27231f;border-bottom:1px solid #403529}
.sharing-notice svg{flex:none}
@media(max-height:740px){
 main:has(.summary){padding-block:14px}
 .summary dl{margin:10px 0;padding:12px 0;gap:9px}
 .summary .access{margin:8px 0}
 .summary p{margin-block:6px}
}
.loginStage{color:#b6c3ff}
.inventory button:hover{background:#242a38;border-color:#8796ec}
.inventory strong{font-size:16px}
.inventory svg{color:#97a8ff}
.inventory .row small{flex-shrink:0}
.inventory .alarm{color:#ffc18a;margin-right:8px}
.snapshot,.good{color:#76debc;font-size:12px}
.risk.row{display:flex;align-items:center;gap:10px;padding:10px 16px;background:#332920;color:#ffcb9e}
.host-pages>p{margin:6px 20px}
</style>
