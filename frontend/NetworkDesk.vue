<script setup lang="ts">
import {computed,ref,onMounted,onBeforeUnmount} from 'vue'
import {Network,Radio,ShieldCheck,ClipboardList,RefreshCw,Search,LockKeyhole,ArrowDown,ArrowUp} from '@lucide/vue'

type Port={Protocol:'TCP'|'UDP',Address:string,Port:number,Pid:number,Process:string}
type Link={Name:string,Received:string,Sent:string,RxErrors:string,TxErrors:string}
type Chain={Family:string,Table:string,Chain:string,Hook:string,Policy:string,Rules:number,Accept:number,Drop:number,Reject:number}
type Snapshot={Kind:string,Partial:boolean,Interfaces:Link[]|null,Sockets:Port[]|null,Chains:Chain[]|null}
type Scope='interfaces'|'listeners'|'firewall'|'plan'
type API={
 Inspect(id:string,t:string,k:Exclude<Scope,'plan'>):Promise<Snapshot>
 Cancel(id:string,t:string):Promise<void>
}
const api=():API=>(window as any).go.main.OpsDesk
const {id,token,host,port}=defineProps<{id:string,token:string,host:string,port:number}>()
const tabs=[
 {key:'interfaces',name:'接口流量',icon:Network},
 {key:'listeners',name:'监听端口',icon:Radio},
 {key:'firewall',name:'防火墙',icon:ShieldCheck},
 {key:'plan',name:'变更计划',icon:ClipboardList}
] as const
const scope=ref<Scope>('interfaces'),snap=ref<Snapshot>(),search=ref(''),protocol=ref('全部')
const busy=ref(false),error=ref(''),stamp=ref('')
const ports=computed(()=>(snap.value?.Sockets||[]).filter(r=>
 (protocol.value==='全部'||r.Protocol===protocol.value)&&
 [r.Address,r.Port,r.Process,r.Pid||''].join(' ').toLowerCase().includes(search.value.trim().toLowerCase()))
 .sort((a,b)=>a.Port-b.Port))
function bytes(n:string){
 let value=Number(n),i=0
 while(value>=1024&&i<6){value/=1024;i++}
 return value.toFixed(i?2:0)+' '+['B','KiB','MiB','GiB','TiB','PiB','EiB'][i]
}
function scopeLabel(addr:string){
 if(addr==='::'||addr==='0.0.0.0')return '通配地址'
 if(addr==='::1'||addr.startsWith('127.'))return '本机回环'
 return '指定地址'
}
const choices={deny:'拒绝入站',allow:'允许入站',reboot:'重启系统',shutdown:'关闭系统'}
type Draft=keyof typeof choices
const draft=ref<Draft>('deny'),transport=ref('TCP'),target=ref(String(port))
const rule=computed(()=>draft.value==='deny'||draft.value==='allow')
const valid=computed(()=>!rule.value||(/^[1-9][0-9]{0,4}$/.test(target.value)&&Number(target.value)<=65535))
const ssh=computed(()=>rule.value&&transport.value==='TCP'&&Number(target.value)===port)
const plan=ref('')
function reset(){
 plan.value='';draft.value='deny';transport.value='TCP';target.value=String(port)
}
function preview(){
 if(!valid.value)return
 plan.value=choices[draft.value]+(rule.value?' · '+transport.value+' / '+target.value:'')
}
let disposed=false,serial=0,request:Promise<void>|undefined
async function leave(){
 ++serial
 reset()
 snap.value=undefined
 const prior=request
 if(prior){await api().Cancel(id,token);await prior}
}
function refresh(){
 const key=scope.value
 if(key==='plan'||busy.value||disposed)return
 const seq=++serial
 busy.value=true;error.value='';snap.value=undefined;stamp.value=''
 request=api().Inspect(id,token,key).then(data=>{
  if(seq!==serial||disposed)return
  if(data.Kind!==key)throw Error('诊断范围不符，已丢弃结果')
  snap.value=data
  stamp.value=new Date().toLocaleTimeString()
 }).catch(e=>{if(seq===serial&&!disposed)error.value=String(e).replace(/^Error:\s*/,'')})
 .finally(()=>{busy.value=false;request=undefined})
}
function change(key:Scope,row?:Port){
 if(busy.value||disposed)return
 reset();snap.value=undefined;scope.value=key;error.value='';stamp.value=''
 search.value='';protocol.value='全部'
 if(row){target.value=String(row.Port);transport.value=row.Protocol}
 refresh()
}
onMounted(refresh)
onBeforeUnmount(()=>{disposed=true;serial++;snap.value=undefined;reset()})
defineExpose({leave,refresh})
</script>
<template>
<section class="net">
 <div class="strip">
  <button v-for="t in tabs" :key="t.key" :aria-pressed="scope===t.key" :disabled="busy" @click="scope!==t.key&&change(t.key)"><component :is="t.icon"/>{{t.name}}</button>
  <i/>
  <small v-if="stamp">快照　{{stamp}}</small>
  <button v-if="scope!=='plan'" :disabled="busy" @click="refresh"><RefreshCw/>刷新</button>
 </div>
 <div v-if="scope==='plan'" class="draft">
  <div>
   <h3>本地计划</h3>
   <small>草稿仅在此页有效。离开即清除。</small>
   <label>拟议操作<select v-model="draft" @change="plan=''"><option v-for="(name,key) in choices" :key="key" :value="key">{{name}}</option></select></label>
   <template v-if="rule">
    <label>传输协议<select v-model="transport" @change="plan=''"><option>TCP</option><option>UDP</option></select></label>
    <label>端口<input v-model="target" inputmode="numeric" maxlength="5" autocomplete="off" @input="plan=''"/></label>
    <p v-if="!valid" class="warning" role="alert">请输入 1 至 65535 的整数。</p>
   </template>
   <div class="strip"><button class="preview" :disabled="!valid" @click="preview">生成本地计划</button><button @click="reset">清空</button></div>
  </div>
  <div class="review" aria-live="polite">
   <h3><LockKeyhole/> 仅供评估，执行已禁用</h3>
   <code>{{host}}　·　SSH {{port}}</code>
   <template v-if="plan">
    <h3>{{plan}}</h3>
    <p v-if="ssh" class="warning">与当前 SSH 目标端口相同，可能导致管理连接中断或扩大暴露范围。</p>
    <p v-if="rule">{{draft==='deny'?'可能中断依赖此端口的业务及管理路径。':'可能向非预期来源开放服务。'}} 需另行核实来源范围、规则顺序、端口映射及云端策略。</p>
    <p v-else class="warning">{{draft==='shutdown'?'关机将中断所有服务，需独立的开机途径。':'重启将中断当前连接，服务可能无法恢复。'}} 需先确认业务维护窗口、数据落盘及恢复步骤。</p>
   </template>
   <p v-else>选择操作，查看影响和恢复条件。不会发送请求或生成可执行命令。</p>
   <h4>尚未核实的恢复条件</h4>
   <ul><li>独立于当前 SSH 的救援控制台</li><li>变更前快照和可验证的恢复流程</li><li>服务端超时恢复与独立连通性检查</li></ul>
   <small>目标端口可能经代理或转发。即使端口不同，也无法排除锁死风险。</small>
  </div>
 </div>
 <p v-else-if="busy" role="status">正在读取此页所需的快照…</p>
 <p v-else-if="error" class="warning" role="alert">{{error}}</p>
 <template v-else-if="snap">
  <p v-if="snap.Partial" class="warning">仅显示部分结果，权限、系统能力或读取上限可能影响完整性。</p>
  <template v-if="scope==='interfaces'">
   <h3>网络接口　<small>{{snap.Interfaces?.length}} 项 · 接口累计计数</small></h3>
   <div class="scroll"><table><thead><tr><th>接口</th><th><ArrowDown/> 接收</th><th><ArrowUp/> 发送</th><th>接收错误</th><th>发送错误</th></tr></thead>
    <tbody><tr v-for="r in snap.Interfaces" :key="r.Name"><td><code>{{r.Name}}</code></td><td class="down" :title="r.Received+' B'">{{bytes(r.Received)}}</td><td class="up" :title="r.Sent+' B'">{{bytes(r.Sent)}}</td><td>{{r.RxErrors}}</td><td>{{r.TxErrors}}</td></tr></tbody></table></div>
   <p>{{snap.Interfaces?.length?'接口重建后计数可能重置。虚拟接口与物理接口的流量可能重复。':'未读到可显示的接口。'}}</p>
  </template>
  <template v-if="scope==='listeners'">
   <div class="strip">
    <label class="search"><Search/><input aria-label="筛选端口" v-model="search" placeholder="查找端口、地址、进程或 PID" maxlength="80" spellcheck="false" autocomplete="off"/></label>
    <select v-model="protocol" aria-label="协议筛选"><option>全部</option><option>TCP</option><option>UDP</option></select>
    <small>{{ports.length}} 项</small>
   </div>
   <div class="scroll"><table><thead><tr><th>协议 / 端口</th><th>本地地址</th><th>可见进程 / PID</th><th>风险预览</th></tr></thead>
    <tbody><tr v-for="(r,i) in ports" :key="i"><td><code>{{r.Protocol}}　{{r.Port}}</code><small v-if="r.Protocol==='TCP'&&r.Port===port" class="warning">同 SSH 目标端口</small></td>
     <td>{{r.Address}}<small>{{scopeLabel(r.Address)}}</small></td><td>{{r.Process||'不可见'}}<small v-if="r.Pid">PID {{r.Pid}}</small></td>
     <td><button @click="change('plan',r)">拟定计划</button></td></tr></tbody></table></div>
   <p v-if="!ports.length">{{search||protocol!=='全部'?'当前筛选无匹配':'未读到可见的监听或绑定记录'}}</p>
   <p>显示 TCP 监听与 UDP 未连接绑定。绑定地址不能证明公网可达。权限、进程变化或采集上限会影响匹配，每项最多显示一个可见进程。</p>
  </template>
  <template v-if="scope==='firewall'">
   <h3>nftables　<small>规则链摘要 · 只读</small></h3>
   <div class="scroll"><table><thead><tr><th>协议族 / 表</th><th>链 / 挂载点</th><th>默认策略</th><th>规则数</th><th>允许 / 丢弃 / 拒绝</th></tr></thead>
    <tbody><tr v-for="(r,i) in snap.Chains" :key="i"><td>{{r.Family}} · {{r.Table}}</td><td><code>{{r.Chain}}</code><small>{{r.Hook||'普通链'}}</small></td>
     <td>{{r.Policy==='drop'?'丢弃':r.Policy==='accept'?'允许':'未标明'}}</td><td>{{r.Rules}}</td><td>{{r.Accept}}　/　{{r.Drop}}　/　{{r.Reject}}</td></tr></tbody></table></div>
   <p v-if="!snap.Chains?.length">未读到可显示的 nftables 链。主机可能仍受其他策略限制。</p>
   <p>仅统计显式动作，未展开匹配条件和跳转。不能据此判断端口放行情况，未检查云安全组及其他防火墙。</p>
  </template>
 </template>
</section>
</template>
<style scoped>
.net{font-size:13px;color:#dae2f1;overflow-wrap:anywhere;line-height:1.6;--line:#323948}
.strip,.net button,.net .search,.net h3{display:flex;align-items:center;gap:8px}
.strip{flex-wrap:wrap;margin:10px 0 16px}.strip i{flex:1}
.net svg{width:15px;height:15px;flex:none;vertical-align:middle}
.net button{font:inherit;line-height:1.25;padding:8px 11px;white-space:normal;border-radius:6px}
.net button[aria-pressed=true]{background:#2c3452;color:#c8cfff}
.net input,.net select,.search{background:#141820;color:inherit;padding:7px 10px;border:1px solid var(--line);font:inherit;border-radius:6px;min-width:0}
.search{padding:0 12px;flex:1}.search input{border:none;flex:1;padding-left:0}
.net small,.net p{color:#aebbd2;font-size:12px;font-weight:400}.net .warning{color:#ffc19c}
.scroll{max-height:clamp(235px,calc(100vh - 408px),740px);overflow:auto;border-radius:8px;border:1px solid var(--line)}
table{width:100%;border-collapse:collapse;text-align:left;font-variant-numeric:tabular-nums;background:#191e27;table-layout:fixed}
th,td{padding:11px 14px}th{position:sticky;top:0;background:#232a37;color:#b6c1da;font-weight:500}td{border-top:1px solid #2c3341}
tr:hover td{background:#1c2331}td small{display:block}code,.down{color:#b8c6ff}.up{color:#75dcc1}
.draft{display:grid;grid-template-columns:minmax(210px,1fr) minmax(0,2fr);border-radius:8px;overflow:hidden;border:1px solid var(--line);background:#191e27}
.draft>div{padding:18px}.review{border-left:1px solid var(--line);background:#1d2330}
.draft h3{font-size:15px;margin:0 0 8px}.review code{display:block;margin-bottom:20px}.review h4{margin:16px 0 6px}
.draft label{display:grid;gap:5px;margin:14px 0}.draft ul{padding-left:18px;color:#b7c6df;margin:6px 0 12px}
.net button.preview{background:#a5afff;color:#13172a;font-weight:600}
@media(max-width:1040px){th,td,.draft>div{padding:9px}.net button{padding:7px 8px}}
@media(forced-colors:active){button[aria-pressed=true]{outline:2px solid Highlight}}
</style>
