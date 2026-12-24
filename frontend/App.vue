<script setup lang="ts">
import {computed,onMounted,ref,shallowRef,nextTick} from 'vue'
import {Plus,Search,LockKeyhole,Settings,Minus,Square,X,ShieldCheck,ChevronRight,Star,Server,SquareTerminal,History,Fingerprint,KeyRound,Unplug,Ellipsis,Trash2,Pencil,Copy,ArrowRight,Check,ShieldAlert} from '@lucide/vue'
import ManagementPanel from './ManagementPanel.vue'
import {preview87,buildLabel,currentBuild,hasRootAccount,legacyRootNotice,blank,bridge,native,routeName,type Report,commands,date,type Host,type State} from './types'
import Onboarding from './Onboarding.vue'
import SafetyCenter from './SafetyCenter.vue'
import Preferences from './Preferences.vue'
import Grip from './Grip.vue'
import FleetOverview from './FleetOverview.vue'
import AlertCenter from './AlertCenter.vue'
const alerts=ref<InstanceType<typeof AlertCenter>>()
import Billing from './Billing.vue'
import Performance from './Performance.vue'
import {ChartNoAxesCombined} from '@lucide/vue'
const eventTime=ref(0)
function viewHistory(id:string,at:number){
 if(observed.value.some(x=>x.ID===id)){show('历史分析');watched.value=id;eventTime.value=at}
}
const billing=ref<InstanceType<typeof Billing>>()
const removal=ref<{Revision:string,HasBill:boolean,Transfers:number,Alerts:number}>()
import {LayoutGrid,Bell,Wallet} from '@lucide/vue'
import type {Fleet,Observed} from './types'
import {defaults,type Prefs,type ViewCache} from './types'
import {PanelLeft,PanelBottomClose} from '@lucide/vue'

import Workspace from './Workspace.vue'
const state=shallowRef<State>(),locked=computed(()=>!state.value||state.value.Locked)
const pendingCount=computed(()=>(state.value?.Changes||[]).filter(r=>r.Status==='结果未知').length)
const override=ref<Prefs>(),collapsed=ref(window.innerWidth<1000)
const settings=computed(()=>override.value||state.value?.Settings||defaults())
function adjust(key:keyof Prefs,n:number){override.value={...settings.value,[key]:n}}
let saving=Promise.resolve()
function persist(){
 const updated=override.value,g=generation
 if(!updated)return
 saving=saving.then(async()=>{
 if(g!==generation)return
 try{await bridge().SavePreferences({...updated});await refresh()}catch(e){if(g===generation)error.value=String(e)}
 finally{if(override.value===updated)override.value=undefined}
 })
}
function safeLeave(){
 if(!workspace.value?.hasPending())return true
 if(!window.confirm('离开将关闭终端、丢弃未发送的输入与未保存草稿。已送达远端的任务可能继续。确定离开吗？'))return false
 // Stop both input buffers before waiting for the asynchronous tab change.
 workspace.value.leaveTerminal()
 return true
}
async function tray(){
 if(!safeLeave())return
 lock();await nextTick()
 try{await bridge().SendToTray()}catch(e){error.value=String(e)}
}
const views=new Map<string,ViewCache>()
function remember(id:string,cache:ViewCache){
 if(!locked.value&&tabs.value[id]?.Status==='在线'&&id!==live.value?.ID)views.set(id,cache)
}
const hosts=computed(()=>state.value?.Hosts||[]),tabs=computed(()=>state.value?.Tabs||{})
const live=computed(()=>hosts.value.find(x=>x.ID===state.value?.Current))
const current=computed(()=>tabs.value[state.value?.Current||''])
const fleet=shallowRef<Fleet>()
const due=computed(()=>fleet.value?.Due??state.value?.Due)
const dueCount=computed(()=>due.value?due.value.Upcoming+due.value.Overdue+due.value.Review:0)
async function dismissDue(){
 const notice=due.value?.Notice
 if(!notice)return
 try{await bridge().DismissDue(notice);await refresh()}catch{if(!locked.value)await refresh()}
}
const fleetStatuses=computed(()=>new Map(fleet.value?.Rows.map(r=>[r.ID,r.Status])||[]))
const statusOf=(id:string)=>fleetStatuses.value.get(id)||tabs.value[id]?.Status
const inFleet=computed(()=>!!hosts.value.length&&!live.value&&!locked.value)
const search=ref(''),selected=ref(''),modal=ref(''),error=ref(''),busy=ref(false),pass=ref(false),filter=ref(''),keyNotice=ref('')
const keys=ref<string[]>([]),draft=ref(blank()),target=ref(blank()),fingerprint=ref(''),typed=ref('')
const fold=ref<string[]>([]),workspace=ref<InstanceType<typeof Workspace>>(),palette=ref<HTMLInputElement>()
const library=computed(()=>[
 {name:'收藏',items:commands.filter(q=>state.value?.Favorites?.includes(q[0]))},
 {name:'系统',items:commands.filter(q=>['health','process','disk','memory','updates'].includes(q[0]))},
 {name:'服务与会话',items:commands.filter(q=>['services','logs','failed','tmux'].includes(q[0]))}
])
const cursor=ref(0)
function move(by:number){
 const n=results.value.length
 if(!n)return
 cursor.value=(cursor.value+by+n)%n
 nextTick(()=>document.querySelector('.match-active')?.scrollIntoView({block:'nearest'}))
}
const visible=computed(()=>hosts.value.filter(x=>[x.Name,x.Address,x.Group].join(' ').toLowerCase().includes(filter.value.trim().toLowerCase())))
const groups=computed(()=>[...new Set(visible.value.map(x=>x.Group||'未分组'))].map(s=>({label:s,items:visible.value.filter(x=>(x.Group||'未分组')===s)})))
const lists=computed(()=>[{label:'收藏',items:visible.value.filter(x=>x.Favorite)},...groups.value])
const savedQueries=computed(()=>(state.value?.Shortcuts||[]).filter(q=>q.Host===live.value?.ID))
const evidence=ref('')
function recheck(key:string){
 const h=live.value,t=current.value;if(!h||!t)return
 act(async()=>{const v=await bridge().Recheck(h.ID,t.Token,key);if(state.value?.Current===h.ID&&current.value?.Token===t.Token)evidence.value=v})
}
const results=computed(()=>[...managedCatalog.value.map(h=>({id:'managed-'+h.ID,label:h.Name+' · '+h.Address+' · 管理',act:()=>{close();void openManagement(h.ID)}})),...hosts.value.map(h=>({id:h.ID,label:h.Name+' · '+h.Address,act:()=>open(h)})),...commands.map(x=>({id:x[0],label:x[1],act:()=>quick(x[0])})),{id:'fleet',label:'全部主机 · 多机总览',act:()=>preview87?allHosts():goFleet()},{id:'memory-health',label:'内存健康诊断 · Swap / PSI / OOM',act:()=>quick('memory-health')},...['历史分析','事件中心','费用与到期','添加服务器','密钥管理','命令库','安全中心','连接诊断','接入帮助','安全巡检','连接历史','设置'].map(label=>({id:label,label,act:()=>label==='添加服务器'?addHost():show(label)}))].filter(x=>x.label.toLowerCase().includes(search.value.trim().toLowerCase())))
let generation=0,fetchID=0,applied=0,lastActivity=0
const keyPending=ref(false)
const inSetup=computed(()=>['接入向导','密钥管理'].includes(modal.value))
const report=ref<Report>(),runningCheck=ref(false)
let probeID=0
function clearCheck(){probeID++;report.value=undefined;runningCheck.value=false}
function routeChange(){draft.value.ProxyPort=draft.value.SOCKS?10808:0}
const rootDraft=computed(()=>hasRootAccount(draft.value))
async function checkRoute(){
 if(rootDraft.value)return
 if(runningCheck.value||busy.value)return
 const id=++probeID
 runningCheck.value=true;error.value=''
 try{
  const result=await bridge().Preflight({...draft.value})
  if(id!==probeID)return
  report.value=result
  await nextTick()
  document.querySelector('.hostDialog .dialogbody')?.scrollTo(0,0)
 }catch(e){if(id===probeID)error.value=String(e)}
 finally{if(id===probeID)runningCheck.value=false}
}
const management=ref(preview87)
const managementPanel=ref<InstanceType<typeof ManagementPanel>>()
const nav=computed(()=>managementPanel.value?.navigation)
const managedCatalog=computed(()=>nav.value?.hosts??[])
const homeActive=computed(()=>management.value&&nav.value?.home)
// History and alerts cover both kinds of profiles.
const observed=computed<Observed[]>(()=>[...managedCatalog.value.map(h=>({ID:h.ID,Name:h.Name+(hosts.value.some(m=>m.Name===h.Name)?'（管理）':''),Address:h.Address,Port:h.Port,Managed:true})),...hosts.value])
const watched=ref('')
const focusHost=computed(()=>watched.value||target.value.ID||(management.value?nav.value?.current||nav.value?.selected||nav.value?.monitor:live.value?.ID||selected.value)||'')
const managedCurrent=computed(()=>managedCatalog.value.find(h=>h.ID===nav.value?.current))
async function enterMonitoring(){
 if(!management.value)return true
 if(!await managementPanel.value?.park()||locked.value)return false
 management.value=false
 return true
}
async function monitorDetails(h:Host){
 if(!preview87){selected.value=h.ID;return}
 if(live.value?.ID===h.ID||busy.value||modal.value||!safeLeave())return
 const id=live.value?.ID,t=current.value?.Token
 if(id&&t)await act(()=>bridge().EnterFleet(id,t))
 if(locked.value||live.value)return
 management.value=true
 await nextTick()
 managementPanel.value?.viewMonitor(h)
}
function searchFirst(){
 const h=shownManaged.value[0]
 if(h)void openManagement(h.ID)
 else if(visible.value[0]){if(preview87)void monitorDetails(visible.value[0]);else open(visible.value[0])}
}
function allHosts(){close();filter.value='';void openManagement()}
function addHost(){close();if(preview87)void openManagement(undefined,true);else show('接入向导')}
const shownManaged=computed(()=>managedCatalog.value.filter(h=>[h.Name,h.Group,h.Address].join(' ').toLowerCase().includes(filter.value.trim().toLowerCase())))
async function showMonitoring(id?:string,connect=false){
 if(locked.value)return
 if(!id&&connect){show('接入向导');return}
 management.value=false
 await nextTick()
 if(locked.value)return
 const h=hosts.value.find(x=>x.ID===id)
 if(h&&connect)fleetOpen(h)
}
async function openManagement(profileID?:string,add=false,connect=false){
 if(busy.value||keyPending.value||modal.value||!safeLeave())return
 const id=live.value?.ID,token=current.value?.Token
 if(id&&token)await act(()=>bridge().EnterFleet(id,token))
 if(!locked.value&&!live.value){
  close();management.value=true
  await nextTick()
  if(add)managementPanel.value?.add()
  else if(profileID&&connect)managementPanel.value?.connectByID(profileID)
  else managementPanel.value?.openProfile(profileID)
 }
}
function reset(){
 management.value=preview87
 workspace.value?.leaveTerminal()
 keyPending.value=false;clearCheck()
 generation++;removal.value=undefined;fleet.value=undefined;views.clear();override.value=undefined;evidence.value='';state.value=undefined;selected.value='';filter.value='';modal.value='';error.value='';search.value='';fold.value=[]
 keys.value=[];draft.value=blank();target.value=blank();fingerprint.value='';typed.value='';busy.value=false
}
let polling=false
async function poll(){
 if(polling||busy.value||pass.value)return
 polling=true
 try{
  if(modal.value==='费用与到期'&&billing.value){await billing.value.poll()}
  if(modal.value==='事件中心'&&alerts.value){await alerts.value.load();return}
  if(!inFleet.value||modal.value){await refresh();return}
  const g=generation,n=++fetchID
  try{
   const f:Fleet=await bridge().FleetSnapshot()
   if(g!==generation||n!==fetchID||!inFleet.value)return
   if(f.Locked){reset();return}
   if(f.Current||f.Rows.length!==hosts.value.length||f.Rows.some(r=>r.Status==='身份异常'&&!fleet.value?.Rows.some(o=>o.ID===r.ID&&o.Status===r.Status))){await refresh();return}
   applied=n
   fleet.value=f
   for(const row of f.Rows)if(!row.Fresh)views.delete(row.ID)
  }catch{if(g===generation&&n===fetchID)lock()}
 }finally{polling=false}
}
async function refresh(){
 const g=generation,n=++fetchID
 try{
  const s:State=await bridge().DesktopState()
  const summary:Fleet|undefined=!s.Locked&&!s.Current&&(s.Hosts?.length||nav.value?.connected)?await bridge().FleetSnapshot():undefined
  if(g!==generation||n<applied)return
  if(summary?.Locked){reset();return}
  fleet.value=summary
  applied=n
  if(s.Locked&&!locked.value)reset()
  else {
   const latest=s.History?.[0]
   if(latest&&latest.At!==state.value?.History?.[0]?.At&&[latest.Action,latest.Result].some(v=>v.includes('指纹异常')||v.includes('指纹变化'))){
    const h=s.Hosts?.find(h=>h.ID===latest.Target)
    if(h)show('主机指纹异常',h)
   }
   for(const id of views.keys())if(s.Tabs?.[id]?.Status!=='在线')views.delete(id)
   state.value=s
  }
 }catch{if(g===generation&&n>=applied&&!locked.value){lock()}}
}
async function act(fn:()=>Promise<any>){
 if(busy.value)return
 const g=generation;busy.value=true;error.value=''
 try{await fn();if(g===generation)await refresh()}catch(e){if(g===generation)error.value=String(e)}
 finally{if(g===generation)busy.value=false}
}
function unlockMessage(e:unknown){
 const message=(e instanceof Error?e.message:String(e)).replace(/^(?:Error:\s*)+/,'').trim()
 if(message==='验证已取消或不可用，权限保持不变')return '验证已取消或不可用，工作区仍已锁定。'
 if(message.startsWith('目录或文件的所有者'))return '无法确认工作区权限。请检查当前 Windows 账户与数据目录权限，原档案已保留。'
 if(message.startsWith('无法打开本地加密档案。'))return '无法打开本机加密档案。请检查当前 Windows 账户和数据文件，原档案已保留。'
 return '未能解锁工作区。请检查 Windows 登录选项后重试。'
}
async function unlock(){if(pass.value)return;pass.value=true;error.value=''
 try{await bridge().Unlock();await refresh()}catch(e){error.value=unlockMessage(e)}finally{pass.value=false}}
// Balanced mode keeps the connections behind the lock screen. Strict mode ends them.
function lock(){reset();void bridge().LockScreen().catch(()=>bridge().Lock()).then(refresh)}
function disconnectAll(){reset();void bridge().Lock().then(refresh)}
function touch(e:Event){if(e.isTrusted&&!locked.value&&Date.now()-lastActivity>800){lastActivity=Date.now();void bridge().Touch()}}
function toggle(s:string){fold.value=fold.value.includes(s)?fold.value.filter(x=>x!==s):[...fold.value,s]}
function close(){if(keyPending.value)return;clearCheck();evidence.value='';modal.value='';error.value='';search.value='';typed.value='';fingerprint.value='';target.value=blank();draft.value=blank();keys.value=[]}
function show(name:string,h?:Host){
 if(keyPending.value)return
 close();eventTime.value=0;watched.value='';cursor.value=0;modal.value=name
 if(name==='费用与到期')void dismissDue()
 if(name==='移除档案'&&h){
  removal.value=undefined
  const g=generation
  bridge().RemovalPreview(h.ID).then((v:any)=>{if(g===generation&&modal.value===name&&target.value.ID===h.ID)removal.value=v}).catch((e:unknown)=>{if(g===generation&&modal.value===name)error.value=String(e)})
 }
 if(h)target.value={...h}
 if(name==='添加服务器'||name==='编辑服务器'){
  draft.value=h?{...h}:blank();keyNotice.value='正在检测SSH 密钥代理…'
  const g=generation
  bridge().Keys().then((v:string[])=>{if(g!==generation)return;keys.value=v||[];keyNotice.value=v?.length?'已找到 '+v.length+' 个可用公钥':'SSH 密钥代理中没有可用密钥'}).catch((e:unknown)=>{if(g===generation)keyNotice.value=String(e)})
 }
 if(name==='快速查找')nextTick(()=>palette.value?.focus())
}
async function finishSetup(h:Host,connect:boolean){
 if(busy.value||keyPending.value)return
 if((connect||h.ID===live.value?.ID)&&!safeLeave())return
 const g=generation
 let saved=''
 await act(async()=>{
  const id=await bridge().Save(h)
  if(g!==generation||!inSetup.value)return
  saved=id;selected.value=id;close()
 })
 const fresh=hosts.value.find(v=>v.ID===saved)
 if(connect&&fresh&&g===generation&&!modal.value)open(fresh)
}
function save(){if(rootDraft.value)return;act(async()=>{const id=await bridge().Save({...draft.value,Port:Number(draft.value.Port)});if(locked.value)return;selected.value=id;close()})}
function star(h:Host){act(()=>bridge().Save({...h,Favorite:!h.Favorite}))}
async function goFleet(){
 if(busy.value||keyPending.value||!safeLeave())return
 if(management.value&&!await enterMonitoring())return
 const id=live.value?.ID,token=current.value?.Token
 close();selected.value=''
 if(id&&token)act(()=>bridge().EnterFleet(id,token))
}
function atCapacity(h:Host){
 if(!tabs.value[h.ID]&&Object.keys(tabs.value).length>=5){
  show('会话已满',h);return true
 }
 return false
}
function fleetOpen(h:Host){
 if(busy.value)return
 const row=fleet.value?.Rows.find(r=>r.ID===h.ID)
 if(row?.Occupied&&row.Status!=='已停止'){active(h.ID);return}
 open(h)
}
function extend(h:Host){
 if(atCapacity(h))return
 show('扩展采集',h)
}
function startExtended(){
 const h=target.value
 if(atCapacity(h))return
 close();selected.value=h.ID
 act(()=>bridge().ConnectExtended(h.ID))
}
async function measure(id:string,connection:number){
 const g=generation
 try{await bridge().MeasureSSH(id,connection)}
 catch(e){if(g===generation&&inFleet.value)error.value=String(e)}
 finally{if(g===generation&&inFleet.value)await refresh()}
}
async function open(h:Host){
 if(busy.value||atCapacity(h)||h.ID!==live.value?.ID&&!safeLeave())return
 close()
 if(management.value&&!await enterMonitoring())return
 selected.value=h.ID
 if(!state.value?.Trust[h.ID]||fleet.value?.Rows.some(r=>r.ID===h.ID&&r.Status==='身份异常')){
  show('核对主机指纹',h)
  act(async()=>{const v=await bridge().Inspect(h.ID);if(target.value.ID===h.ID)fingerprint.value=v})
 }else act(()=>bridge().Connect(h.ID))
}
function trust(){const h=target.value
 act(async()=>{await bridge().Trust(h.ID,typed.value.trim());if(locked.value||target.value.ID!==h.ID)return;close();await bridge().Connect(h.ID)})}
function quick(k:string){close();if(!workspace.value||current.value?.Status!=='在线'){error.value='请先连接一台服务器';return};workspace.value.run(k)}
function remove(){
 const v=removal.value
 if(!v)return
 act(async()=>{await bridge().RemoveReviewed(target.value.ID,v.Revision);close()})
}
function disconnect(id:string){if(id===live.value?.ID&&!safeLeave())return;act(()=>bridge().Disconnect(id))}
async function active(id:string){if(id!==live.value?.ID&&!safeLeave())return;close();if(management.value&&!await enterMonitoring())return;selected.value=id;act(()=>bridge().Select(id))}
function navSelect(e:KeyboardEvent){
 if(keyPending.value||busy.value||document.querySelector('.shield-layer'))return
 if(e.key==='Escape')close()
 if(e.ctrlKey&&e.key.toLowerCase()==='k'&&!locked.value){e.preventDefault();show('快速查找')}
}
onMounted(()=>{
 const init=async()=>{
  if(!(window as any).go?.main?.Backend||!(window as any).runtime){setTimeout(init,100);return}
  native().EventsOn('locked',reset)
  await refresh()
  setInterval(poll,1250)
  const announce=()=>{if(locked.value)native().EventsEmit('locked-ready')}
  window.addEventListener('desktop-ready',announce)
  setTimeout(announce,600)
 }
 window.addEventListener('keydown',navSelect)
 for(const n of ['pointerdown','pointermove','keydown','wheel'])window.addEventListener(n,touch,{passive:true})
 init()
})
</script>
<template>
<header class="frame">
 <strong class="brand"><svg viewBox="0 0 32 32" width="24" height="24" fill="#96a0ff"><path d="M2 6l5-3 9 5 9-5 5 3-14 8zM2 9l12 7v13l-5-3v-7l-7-4zm28 0-12 7v13l5-3v-7l7-4z"/></svg>YamiVPS</strong>
 <button v-if="!locked" class="find" :disabled="keyPending||busy" @click="show('快速查找')"><Search/>搜索主机、命令、设置…<kbd>Ctrl + K</kbd></button>
 <span class="grow"></span>
 <template v-if="!locked"><button aria-label="费用与到期" title="费用与到期" :disabled="keyPending||busy" @click="show('费用与到期')"><Wallet :size="16"/><b v-if="dueCount" style="color:#ffc18a">{{dueCount}}</b></button><button aria-label="事件中心" title="事件中心" class="icon" :disabled="keyPending||busy" @click="show('事件中心')"><Bell/><b v-if="fleet?.AlertCount??state?.AlertCount" style="color:#ffc18a">{{fleet?.AlertCount??state?.AlertCount}}</b></button><button class="icon" title="锁定工作区" @click="lock"><LockKeyhole/></button><button class="icon" title="设置" :disabled="keyPending||busy" @click="show('设置')"><Settings/></button><i class="divider"></i></template>
 <button class="icon" title="锁定并收至托盘" :disabled="pass" @click="tray"><PanelBottomClose/></button>
 <button class="win" title="最小化" @click="native().WindowMinimise()"><Minus/></button><button class="win" title="最大化或还原" @click="native().WindowToggleMaximise()"><Square :size="13"/></button><button class="win quit" title="退出" @click="safeLeave()&&native().Quit()"><X/></button>
</header>
<section v-if="locked" class="lock" :class="{withHelp:!!error}">
 <div class="unlock">
  <div class="seal"><Fingerprint :size="45" stroke-width="1.5"/></div>
  <h1>工作区已锁定</h1>
  <p>通过 Windows Hello 验证身份后，查看你的服务器。</p>
  <button class="primary" :disabled="pass||!state" @click="unlock"><LockKeyhole/>{{pass?'等待系统验证…':'解锁工作区'}}</button>
  <p v-if="state?.Held" class="held" role="status">管理连接、终端和监控仍在运行，管理员授权已撤销。<button :disabled="pass" @click="disconnectAll"><Unplug/>断开全部并锁定</button></p>
  <p v-if="error" class="warn" role="status">{{error}}</p>
  <details v-if="error"><summary>无法解锁或需要恢复配置</summary>
   <p>请在 Windows 设置中检查“账户 → 登录选项”，再重试 Windows Hello。</p>
   <p>能解锁时，请在“设置 → 备份与恢复”中选择本机当前 Windows 账户的加密备份。</p>
   <p v-if="preview87">此版本只使用本机 Preview-M90 目录。请勿覆盖正式工作区。</p>
   <p v-else-if="currentBuild">若仍无法解锁，请退出应用，保留 <code>%LOCALAPPDATA%\YamiVPS\Stable</code> 下的 Workspace、History 和 Backups。请勿用旧版文件覆盖这些目录。</p>
   <p v-else>若仍无法解锁，请退出应用，保留原工作区和备份，不要覆盖原文件。</p>
  </details>
 </div>
 <small><ShieldCheck/> 本机加密存储　·　{{buildLabel}} 本机测试版</small>
</section>
<template v-if="!locked">
<div class="layout" :inert="!!modal" :class="[settings.Accent,{collapsed}]" :style="{'--side':settings.Side+'px'}">
 <aside v-show="!collapsed">
  <div class="sidehead">
   <div class="input"><Search/><input v-model="filter" aria-label="搜索所有主机" placeholder="搜索主机或分组" @keydown.enter="searchFirst" @keydown.esc="filter=''"></div>
   <button class="primary" @click="addHost"><Plus/>添加服务器</button>
  </div>
  <button v-if="preview87" class="fleetEntry" :aria-pressed="homeActive" @click="allHosts"><LayoutGrid/>全部主机<span class="grow"/>{{hosts.length+managedCatalog.length}}</button>
  <button v-if="!preview87||hosts.length" class="fleetEntry" :aria-pressed="!management&&inFleet" @click="goFleet"><LayoutGrid/>{{preview87?'持续监控':'全部主机'}}<span class="grow"/>{{hosts.length}}</button>
  <button class="fleetEntry" aria-label="历史分析" @click="show('历史分析')"><ChartNoAxesCombined/>历史分析</button>
  <button class="fleetEntry" aria-label="打开费用清单" @click="show('费用与到期')"><Wallet/>费用与到期<span class="grow"/><small v-if="dueCount" style="color:#f3c371">{{dueCount}} 待核对</small></button>
  <div class="tree grow">
   <section v-if="shownManaged.length">
    <div class="group managedGroup">管理主机 <small>{{shownManaged.length}}</small></div>
    <div class="hostlist">
     <button v-for="h in shownManaged" :key="'m'+h.ID" class="server managedRow"
      :class="{selected:management&&nav?.selected===h.ID}" :title="h.User+'@'+h.Address+' · '+h.Port"
      @click="$event.detail<2&&openManagement(h.ID)" @dblclick="!h.quick&&openManagement(h.ID,false,true)" @keydown.enter.prevent="openManagement(h.ID,false,true)">
      <i class="dot" :class="{green:h.online,gold:h.blocked}"/><span class="grow ellipsis">{{h.Name}}<small>{{h.User}}@{{h.Address}}</small></span>
      <span v-if="h.blocked" class="warn">隔离</span>
     </button>
    </div>
   </section>
   <section v-for="(group,j) in (preview87&&!hosts.length?[]:lists)" :key="j+group.label">
    <button class="group" @click="toggle(j+group.label)"><ChevronRight :class="{down:!fold.includes(j+group.label)}"/><Star v-if="j===0" class="gold"/><Server v-else/>{{group.label}}<small>{{group.items.length}}</small></button>
    <template v-if="!fold.includes(j+group.label)">
     <div v-for="h in group.items" :key="h.ID" class="server" :class="{selected:(management?nav?.monitor:(selected||live?.ID))===h.ID}" tabindex="0" @keydown.enter.self="open(h)" @click="$event.detail<2&&monitorDetails(h)" @dblclick="open(h)" @contextmenu.prevent="show('服务器选项',h)">
      <i class="dot" :class="{green:statusOf(h.ID)==='在线',gold:statusOf(h.ID)&&!['在线','未连接'].includes(statusOf(h.ID)!)}"></i>
      <div class="grow ellipsis">{{h.Name}}<small>{{h.Address}} · {{h.Port}}</small></div>
      <button class="icon" :title="'管理 '+h.Name" @click.stop="show('服务器选项',h)"><Ellipsis/></button>
     </div>
    </template>
   </section>
   <p class="muted hint" v-if="!visible.length&&!shownManaged.length">{{filter?'没有匹配的主机':'添加后，双击主机即可连接。'}}</p>
  </div>
  <nav class="links">
   <button @click="show('命令库')"><SquareTerminal/>命令库</button>
   <button @click="show('密钥管理')"><KeyRound/>密钥管理</button>
   <button @click="show('安全中心')"><ShieldCheck/>安全中心<small class="warn" v-if="pendingCount>=450">待核实 {{pendingCount}}/500</small></button>
   <button @click="show('连接历史')"><History/>连接历史</button>
  </nav>
  <div class="identity"><span>Y</span> 本机工作区 <span class="grow"></span><button class="icon" title="锁定" @click="lock"><LockKeyhole/></button></div>
 </aside>
 <Grip v-if="!collapsed" label="调整服务器栏宽度" :min="190" :max="355" :value="settings.Side" @move="adjust('Side',$event)" @save="persist"/>
 <section class="main">
  <nav class="tabs">
   <button class="icon" :title="collapsed?'展开服务器栏':'折叠服务器栏'" @click="collapsed=!collapsed"><PanelLeft/></button>
   <template v-if="preview87">
    <button class="tab homeTab" :class="{active:homeActive}" @click="allHosts"><LayoutGrid/>首页</button>
    <div class="tab" v-for="h in nav?.tabs" :key="'managed-'+h.ID" :class="{active:management&&nav?.selected===h.ID}">
     <button role="tab" :disabled="nav?.busy" :aria-selected="management&&nav?.selected===h.ID" :title="h.title" @click="openManagement(h.ID)"><i class="dot" :class="{green:h.online}"/><span class="ellipsis">{{h.Name}}</span></button>
     <button :aria-label="'关闭标签 '+h.Name" :disabled="nav?.busy" @click="managementPanel?.closeByID(h.ID)"><X :size="14"/></button>
    </div>
    <button v-if="hosts.length" class="tab" :class="{active:!management&&inFleet}" @click="goFleet">持续监控</button>
   </template>
   <button v-else-if="collapsed" class="tab" :class="{active:inFleet}" @click="goFleet"><LayoutGrid/>全部主机</button>
   <button v-else-if="!Object.keys(tabs).length" class="tab active" @click="goFleet"><Server/>服务器</button>
   <div class="tab" v-for="(_,id) in tabs" :key="id" :class="{active:state?.Current===id}">
    <button @click="active(String(id))"><i class="dot" :class="statusOf(String(id))==='在线'?'green':'gold'"></i>{{hosts.find(h=>h.ID===id)?.Name}}</button>
    <button title="断开并关闭" @click="inFleet?show('断开会话',hosts.find(h=>h.ID===id)):disconnect(String(id))"><X :size="14"/></button>
   </div>
   <button class="icon" title="添加服务器" :aria-label="preview87?'新建主机标签':'添加服务器'" @click="addHost"><Plus/></button>
  </nav>
  <div v-if="preview87" id="managed-confirmation"></div>
  <ManagementPanel v-if="preview87" v-show="management" ref="managementPanel" :visible="management" :covered="!!modal" :filter="filter" :monitors="hosts" :readings="[...fleet?.Rows||[],...fleet?.Managed||[]]" :status="statusOf" :balanced="state?.Settings?.Mode==='balanced'" @legacy="showMonitoring" @lock="lock" @migrate="show('迁移旧版配置')"/>
  <template v-if="!management">
  <Workspace v-if="live&&current" :key="live.ID+current.Token" :host="live" :tab="current" :cached="views.get(live.ID)" @remember="remember" @consumed="views.delete($event)" :settings="settings" @adjust="adjust" @persist="persist" :transfers="state?.Transfers||[]" :changes="state?.Changes||[]" ref="workspace" @disconnect="disconnect(live.ID)" @retry="open(live)" @error="error=$event"/>
  <FleetOverview v-else-if="inFleet&&fleet" :fleet="fleet" :monitor-only="preview87" :hosts="hosts" :trust="state?.Trust||{}" :busy="busy"
   @alerts="show('事件中心',$event)" @open="fleetOpen" @diagnose="show('连接诊断',$event)" @disconnect="show('断开会话',$event)" @measure="measure" @extend="extend"/>
  <div v-else class="empty">
   <div class="emptyinner">
    <div class="rack"><Server :size="42" stroke-width="1.4"/></div>
    <h1>{{hosts.length?'选择一台服务器':'添加第一台服务器'}}</h1>
    <p>{{hosts.length?'双击左侧主机，或使用 Ctrl + K 快速查找。':'使用 SSH 密钥连接 Linux 主机，首次连接前会核对主机指纹。'}}</p>
    <button v-if="hosts.length" class="primary" @click="show('快速查找')"><Search/>查找服务器</button>
    <button v-else class="primary" @click="addHost"><Plus/>开始接入</button>
    <button v-if="!hosts.length" class="text" @click="show('接入帮助')">接入帮助</button>
    <button v-if="!hosts.length" class="text" @click="show('迁移旧版配置')">从旧版迁移</button>
    <button class="text" @click="show('密钥管理')"><KeyRound/>检查本机密钥</button>
   </div>
  </div>
  </template>
 </section>
</div>
<footer v-if="management"><ShieldCheck/> Windows Hello 已验证 <i/> {{managedCurrent?managedCurrent.Name+' · 管理连接':'本地工作区'}}<span class="grow"/><i class="dot" :class="{green:nav?.connected}"/>管理连接 {{nav?.connected??0}} / 4 <i/> {{buildLabel}} 本机测试版</footer>
<footer v-else><ShieldCheck/> Windows Hello 已验证 <i/> {{current?.Until?'临时管理':'默认只读'}} <i/> UTF-8 <span class="grow"></span><i class="dot" :class="{green:current?.Status==='在线'}"></i>{{inFleet?'监控 '+(fleet?.Rows.filter(r=>r.Fresh).length||0)+' 台':current?.Status||'未连接'}}<i/>{{inFleet?(preview87?'持续监控':'全部主机'):live?.Name||'本地工作区'}}<i/> {{buildLabel}} 本机测试版</footer>
<div class="backdrop" v-if="modal" @mousedown.self="!busy&&!inSetup&&close()">
 <section class="dialog" :class="{perfDialog:modal==='历史分析',costDialog:modal==='费用与到期',alertDialog:modal==='事件中心',safetyDialog:['安全中心','连接诊断','接入帮助','安全巡检'].includes(modal),setupDialog:inSetup,hostDialog:modal==='添加服务器'||modal==='编辑服务器'}" role="dialog" :aria-label="modal">
 <div class="dialoghead">{{modal}}<div class="row"><button v-if="inSetup||modal==='事件中心'||modal==='费用与到期'||modal==='历史分析'" class="icon" title="锁定工作区" aria-label="立即锁定工作区" @click="lock"><LockKeyhole/></button><button class="icon" aria-label="关闭对话框" :disabled="keyPending||busy" @click="close"><X/></button></div></div>
 <div class="dialogbody">
 <Performance v-if="modal==='历史分析'" :initial="focusHost" :hosts="observed" :at="eventTime"/>
 <Billing v-else-if="modal==='费用与到期'" ref="billing" :key="target.ID" :initial="target.ID" :hosts="hosts" @updated="refresh" @lock="lock"/>
 <AlertCenter v-else-if="modal==='事件中心'" @history="viewHistory" ref="alerts" :key="target.ID" :initial="target.ID" :hosts="observed" @lock="lock"/>
 <Onboarding v-else-if="inSetup" :key="modal+target.ID" :manager="modal==='密钥管理'" :initial="target" :hosts="hosts" :busy="busy"
  @pending="keyPending=$event" @close="close" @save="finishSetup" @advanced="show($event.ID?'编辑服务器':'添加服务器',$event)" @edit="show('接入向导',$event)"/>
 <form v-else-if="modal==='添加服务器'||modal==='编辑服务器'" @submit.prevent="!runningCheck&&!report&&save()">
  <div v-if="report" class="routeReport">
   <h3>连接前检查</h3>
   <div class="reportTarget">{{report.Endpoint}}<small>{{report.Route}}</small></div>
   <div v-for="r in report.Checks" class="reportLine" :key="r.Label">
    <Check v-if="r.OK" aria-label="通过"/><ShieldAlert v-else class="amber" aria-label="需关注"/>
    <span>{{r.Label}}</span><span>{{r.Detail}}</span>
   </div>
   <template v-if="report.Fingerprint"><p>ED25519 候选指纹</p><code>{{report.Fingerprint}}</code></template>
   <p class="muted">检查未登录服务器，也未保存档案或新增信任。</p>
   <div class="actions"><button type="button" class="primary" @click="clearCheck">返回编辑</button></div>
  </div>
  <fieldset v-else :disabled="runningCheck">
  <div class="row"><label>名称<input v-model.trim="draft.Name" required maxlength="48" placeholder="例如 东京开发机"></label><label>分组<input v-model.trim="draft.Group" maxlength="48" placeholder="未分组"></label></div>
  <div class="row"><label style="flex:3">主机名或 IP<input v-model.trim="draft.Address" required placeholder="server.example.com"></label><label>端口<input required v-model.number="draft.Port" type="number" min="1" max="65535"></label></div>
  <div class="routeBox">
   <div class="row">
    <label>网络路径<select v-model="draft.SOCKS" aria-label="网络路径" @change="routeChange"><option :value="false">直连</option><option :value="true">本机 SOCKS5</option></select></label>
    <template v-if="draft.SOCKS">
     <label>代理地址<input value="127.0.0.1" readonly></label>
     <label>代理端口<input v-model.number="draft.ProxyPort" aria-label="代理端口" type="number" required min="1" max="65535"></label>
    </template>
   </div>
   <small v-if="draft.SOCKS">通过指定代理连接。代理不可用时停止连接，禁止回退直连。</small>
  </div>
  <label>日常账户<input v-model.trim="draft.User" required placeholder="普通 Linux 用户，不允许 root"></label>
  <label>日常公钥指纹<input v-model.trim="draft.Identity" list="keys" required placeholder="SHA256:…" autocomplete="off"></label>
  <datalist id="keys"><option v-for="key in keys" :key="key">{{key}}</option></datalist>
  <p class="muted">{{keyNotice}}。仅保存公钥指纹，请勿粘贴私钥。</p>
  <details :open="!!draft.FilesUser"><summary>独立只读文件身份（可选，默认使用日常账户）</summary>
   <label>文件账户<input v-model.trim="draft.FilesUser" placeholder="只读 SFTP 账户"></label>
   <label>文件公钥指纹<input v-model.trim="draft.FilesKey" list="keys" placeholder="独立密钥 SHA256 指纹"></label>
  </details>
  <details :open="!!draft.Admin"><summary>交互终端使用的独立管理身份（可选）</summary>
   <label>管理账户<input v-model.trim="draft.Admin" placeholder="建议使用受限 sudo 账户"></label>
   <label>管理公钥指纹<input v-model.trim="draft.AdminKey" list="keys" placeholder="不同于日常密钥"></label>
   <label>允许管理的服务<input v-model.trim="draft.ServiceAccess" placeholder="例如 my-app.service，留空仅查询"></label>
   <label>允许管理的容器<input v-model.trim="draft.ContainerAccess" placeholder="填写容器名称，留空仅查询"></label>
   <p class="muted">多个名称用英文逗号分隔。只对明确列入的目标开放单次变更，服务器权限仍需独立配置。</p>
  </details>
  <p class="warn" role="alert" v-if="rootDraft">所有登录身份均禁止使用 root。请改用独立普通账户和密钥，或同时清空可选账户与公钥指纹。</p>
  <p class="warn" v-if="draft.ID">更换地址、端口、终端账户或终端密钥后，服务和容器名单将清空，需重新设置。</p>
  <div class="actions"><button type="button" @click="close">取消</button><button type="button" class="line" @click="checkRoute" :disabled="rootDraft||busy||!draft.Address||!draft.Port||(draft.SOCKS&&!draft.ProxyPort)"><ShieldCheck/>{{runningCheck?'正在检查…':'连接前检查'}}</button><button class="primary" :disabled="busy||rootDraft"><Check/>保存档案</button></div>
  </fieldset>
 </form>
 <template v-else-if="modal==='会话已满'">
  <p>当前已打开 5 个会话。要连接「{{target.Name}}」，请先从下方选择一个会话并确认断开，再手动连接目标。</p>
  <button v-for="h in hosts.filter(x=>tabs[x.ID])" :key="h.ID" class="item" @click="show('断开会话',h)"><Unplug/>{{h.Name}} · {{h.Address}} · {{h.Port}}</button>
 </template>
 <template v-else-if="modal==='断开会话'">
  <p>确认断开「{{target.Name}}」 · {{target.Address}} · {{target.Port}}？将停止采集和自动重连，关闭该主机的终端并撤销授权。已交付的远端任务可能继续。</p>
  <div class="actions"><button @click="close">取消</button><button class="danger" @click="disconnect(target.ID);close()">确认断开</button></div>
 </template>
 <template v-else-if="modal==='扩展采集'">
  <div class="details">{{target.Name}} · {{target.Address}} · {{target.Port}}<small>{{routeName(target)}} · 日常只读账户</small></div>
  <p>本次连接将改用扩展监控脚本，额外读取 Swap 容量、换页计数、内存 PSI 和 OOM kill 计数，约每 30 秒更新根分区。不会读取进程或日志。受限账户如未允许该脚本，采集会停止。</p>
  <p>仅在本次会话和其网络重连中生效。锁定或断开后恢复基础采集。</p>
  <div class="actions"><button @click="close">取消</button><button class="primary" :disabled="busy" @click="startExtended">连接并启用扩展</button></div>
 </template>
 <template v-else-if="modal==='服务器选项'">
  <div class="details">{{target.Name}}<small>{{target.User}}@{{target.Address}} · {{target.Port}} · {{routeName(target)}}</small></div>
  <button class="item" @click="open(target)"><ArrowRight/>连接服务器</button>
  <button class="item" @click="show('连接诊断',target)"><ShieldCheck/>连接诊断</button>
  <button class="item" @click="show('接入向导',target)"><KeyRound/>身份与密钥</button>
  <button class="item" @click="show('历史分析',target)"><ChartNoAxesCombined/>历史分析</button>
  <button class="item" @click="show('费用与到期',target)"><Wallet/>费用与到期</button>
  <button class="item" @click="show('编辑服务器',target)"><Pencil/>编辑档案</button>
  <p class="warn" v-if="target.Admin==='root'">{{legacyRootNotice}}</p>
  <button class="item" :disabled="hasRootAccount(target)" @click="star(target);close()"><Star/>{{target.Favorite?'取消收藏':'添加到收藏'}}</button>
  <button class="item" @click="show('移除档案',target)"><Trash2/>移除本地档案</button>
 </template>
 <template v-else-if="modal==='移除档案'">
  <p>移除「{{target.Name}}」并断开现有连接？本地信任记录将清除，服务器及系统密钥不受影响。</p>
  <p v-if="removal" class="warn">{{removal.HasBill?'将一并清除本机账单及提醒。':'没有关联账单。'}}同步移除 {{removal.Transfers}} 条传输记录、{{removal.Alerts}} 条活动告警、单机规则、巡检基准与本机性能历史。已有备份不受影响。</p>
  <div class="actions"><button @click="close">取消</button><button class="danger" :disabled="busy||!removal" @click="remove">移除档案</button></div>
 </template>
 <template v-else-if="modal==='核对主机指纹'">
  <div class="details">{{target.Name}} · {{target.Address}}:{{target.Port}}<small>{{routeName(target)}} · ED25519</small></div>
  <code>{{fingerprint|| (busy?'正在读取候选公钥…':'未取得指纹')}}</code>
  <button v-if="fingerprint" class="line" @click="native().ClipboardSetText(fingerprint)"><Copy/>复制候选指纹</button>
  <p>请通过服务商控制台等独立渠道获取主机指纹。确认指纹一致后再建立连接。</p>
  <label>独立核对的指纹<input autocomplete="off" v-model.trim="typed" placeholder="SHA256:…"></label>
  <p class="warn" v-if="typed&&typed!==fingerprint">指纹不一致，连接已阻止。</p>
  <div class="actions"><button @click="close">取消</button><button :disabled="!fingerprint||typed!==fingerprint||busy" class="primary" @click="trust">验证指纹并连接</button></div>
 </template>
 <template v-else-if="modal==='主机指纹异常'">
  <p class="warn">已中止该地址的连接。请通过服务商控制台检查主机身份，原信任记录仍保留。</p>
  <div class="details">{{target.Name}} · {{target.Address}}:{{target.Port}}<small>原 ED25519 指纹</small><code>{{state?.Trust[target.ID]}}</code></div>
  <div class="actions"><button @click="native().ClipboardSetText(state?.Trust[target.ID])"><Copy/>复制原指纹</button><button @click="close">关闭</button></div>
 </template>
 <SafetyCenter v-else-if="state&&['安全中心','连接诊断','接入帮助','安全巡检'].includes(modal)" :key="modal" :state="state" :initial="modal" :selected="target.ID||live?.ID||selected" @open="show"/>
 <Preferences v-else-if="modal==='设置'||modal==='迁移旧版配置'" :migrate="modal==='迁移旧版配置'" :settings="settings" @security="show('安全中心')" @changed="override=undefined;close();refresh()"/>
 <template v-else-if="modal==='连接历史'">
  <h3>操作记录</h3>
  <p v-if="evidence" class="notice">{{evidence}}</p>
  <p v-if="!state?.Changes?.length">尚无管理操作。</p>
  <div v-for="r in state?.Changes" :key="r.ID" class="item">
   <div class="grow ellipsis"><span :class="{warn:r.Status==='结果未知'}">{{r.Action}} · {{r.Status}}</span>
    <small>{{hosts.find(h=>h.ID===r.Host)?.Name||'已移除'}} · {{date(r.At)}}</small>
    <small class="ellipsis" :title="r.Target">{{r.Target}} {{r.Destination?' → '+r.Destination:''}}</small></div>
   <button :disabled="busy||live?.ID!==r.Host||current?.Status!=='在线'" class="line" @click="recheck(r.ID)">只读核实</button>
  </div><h3>连接与授权</h3>
  <div v-for="(x,i) in state?.History" :key="i" class="item"><div class="grow">{{x.Action}} · {{x.Result}}<small>{{x.Target?(hosts.find(h=>h.ID===x.Target)?.Name||'已移除的主机'):'工作区'}}</small></div><small>{{date(x.At)}}</small></div>
 </template>
 <template v-else-if="modal==='命令库'">
  <p>当前目标　{{live?.Name||'未选择'}} · {{current?.Status||'未连接'}}</p>
  <button class="line" :disabled="current?.Status!=='在线'" @click="close();live&&workspace?.jump({ID:'',Host:live.ID,Name:'',Kind:'journal',Target:'',Level:'',Period:'',Lines:50})"><Plus/>配置日志查询</button>
  <h3 v-if="savedQueries.length">本机快捷命令</h3>
  <div v-for="q in savedQueries" class="row" :key="q.ID"><span class="grow ellipsis">{{q.Name}}<small>{{q.Target||'系统日志'}} {{q.Kind==='service'?'状态':' · '+q.Lines+' 行'}}</small></span>
   <button v-if="q.Disabled" class="line" @click="act(()=>bridge().EnableShortcut(q.Host,q.ID))">启用</button>
   <button v-else class="line" @click="close();workspace?.jump(q)" :disabled="current?.Status!=='在线'">运行</button>
   <button @click="act(()=>bridge().RemoveShortcut(q.Host,q.ID))" title="移除快捷命令"><Trash2/></button></div>
  <template v-for="group in library" :key="group.name">
   <h3 v-if="group.items.length">{{group.name}}</h3>
   <div class="row" v-for="q in group.items" :key="q[0]">
    <button class="icon" :title="'切换收藏 '+q[1]" @click="act(()=>bridge().FavoriteCommand(q[0]))"><Star :class="{gold:state?.Favorites?.includes(q[0])}"/></button>
    <details class="grow"><summary>{{q[1]}} · {{q[2]}}</summary><code style="white-space:pre-wrap">{{state?.Commands?.[q[0]]}}</code></details>
    <button class="line" :disabled="current?.Status!=='在线'" @click="quick(q[0])">运行<ArrowRight/></button>
   </div>
  </template>
 </template>
 <template v-else-if="modal==='快速查找'">
  <input ref="palette" placeholder="输入主机、命令或功能名称" v-model="search" @input="cursor=0" @keydown.down.prevent="move(1)" @keydown.up.prevent="move(-1)" @keydown.enter.prevent="results[cursor]?.act()">
  <button class="item" v-for="(o,i) in results" :class="{'match-active':i===cursor}" :key="o.id" @click="o.act"><Search/>{{o.label}}</button>
  <p v-if="!results.length">未找到匹配项</p>
 </template>
 <div v-if="error" class="warn">{{error}}</div>
 </div>
 </section>
</div>
<div v-if="!modal&&!error&&due?.Notice" class="toast" role="status" style="background:#222738;border-color:#444c68;color:#dee4fc"><Wallet/>账单到期提醒 · 30 天内 {{due.Upcoming}} 台，已逾期 {{due.Overdue}} 台<button @click="show('费用与到期')">查看清单</button><button aria-label="关闭到期提醒" @click="dismissDue"><X/></button></div>
<div class="toast" v-if="error&&!modal"><ShieldAlert/>{{error}}<button @click="error=''"><X/></button></div>
</template>
</template>

<style scoped>
.managedGroup{display:flex;align-items:center;padding:6px 9px}
.managedRow{width:100%;text-align:left;padding:8px 10px;justify-content:flex-start}
.managedRow small{display:block;font-size:11px;margin-top:3px}
.tabs>.tab{flex-shrink:0}
#managed-confirmation:empty{display:none}
.homeTab{padding:5px 12px}
.fleetEntry[aria-pressed="true"]{background:#282e40;color:#c8ceff}

.lock.withHelp{grid-template-rows:1fr auto;min-height:0;overflow:auto;padding:16px 20px 20px;gap:12px}
.withHelp .unlock{margin:0}
.withHelp small{position:static}
.held button{margin:10px auto 0}
.unlock details{max-width:440px;margin:auto}
.unlock details p{font-size:12px;text-align:left;max-width:none;margin:8px 0;overflow-wrap:anywhere}
.unlock details code{color:var(--ink)}
@media(max-width:1240px){.frame .find{position:static;transform:none;margin-left:18px;width:min(31vw,340px);min-width:0;overflow:hidden;white-space:nowrap}}
</style>
