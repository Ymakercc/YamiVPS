<script setup lang="ts">
import {computed,ref,onBeforeUnmount,watch} from 'vue'
import {Bell,BellOff,Activity,History,SlidersHorizontal,Radio,Check,ShieldAlert,Clock3,ChevronLeft,ChevronRight,Info} from '@lucide/vue'
import {bridge,type Observed} from './types'

type Rule={Off:boolean,High:number,Low:number,Hold:number,Clear:number,Severe:number,Lower:number,Urgent:number}
type Incident={ID:string,Host:string,Rule:string,Object:string,Evidence:string,State:string,Action:string,Level:number,Count:number,Seconds:number,First:number,Last:number,Changed:number,Muted:number,Peak:number,Ack:boolean}
type Panel={Isolated:string[]|null,Revision:string,Status:string,Delivery:string,Rules:Record<string,Rule>,Overrides:string[]|null,Plan:{Services:string[]|null,Containers:string[]|null,SSH:boolean},Enabled:boolean,Notify:boolean,Fresh?:boolean,Connection:number,Unknown:string[]|null,Entries:Incident[]|null,Total:number,Active:number,Merged:number}
const p=defineProps<{hosts:Observed[],initial:string}>()
const emit=defineEmits<{lock:[],history:[id:string,at:number]}>()
const tabs=['当前告警','事件记录','告警规则','定期探测']
const modes=[Activity,History,SlidersHorizontal,Radio]
const levels=['未知','信息','需关注','需立即核实']
const meta:Record<string,string[]>={
 cpu:['CPU 持续过高','对照单机负载、进程和近期任务。','使用率 ≥','低于'],
 mem:['可用内存偏低','在单机内存健康诊断中查看可用内存与压力。','可用占比 <','恢复至 ≥'],
 disk:['根分区空间','查看根分区占用，先核实增长来源。','使用率 ≥','低于'],
 swap:['Swap 余量','占满只表示余量低，请结合换页与 PSI 判断。','使用率 ≥'],
 pressure:['内存压力','持续换页且压力达标才触发。查看内存健康诊断了解详情。','PSI some avg10 ≥'],
 oom:['内核 OOM','计数增加时记录一次。手动核实时间和影响范围。'],
 link:['连接中断','非主动丢失后提醒一次。重连后两个有效样本才确认恢复。'],
 ssh:['SSH 响应偏慢','连续三次超过阈值提醒，连续三次低于恢复阈值解除。包含认证耗时。','耗时 >','低于'],
 flow:['流量突增','同时高于前 15 分钟中位数的 3 倍，至少需 12 个完整分钟。多接口合计不代表计费流量。','速率 ≥'],
 object:['服务与容器','预期运行的对象连续两次异常，或 10 分钟内重启至少 3 次。检查状态与健康检查配置。']
}
const scope=ref(p.initial),tab=ref(0),page=ref(0),data=ref<Panel>(),draft=ref<Rule>(),rule=ref('cpu'),busy=ref(false),error=ref(''),hint=ref('')
const ssh=ref(false),services=ref(''),containers=ref(''),expanded=ref('')
const chosen=computed(()=>p.hosts.find(h=>h.ID===scope.value))
const name=(id:string)=>{const h=p.hosts.find(h=>h.ID===id);return h?h.Name+' · '+h.Address+':'+h.Port:'档案已移除'}
const who=computed(()=>scope.value?name(scope.value):'全局默认 · '+p.hosts.length+' 个档案，保留已有单机覆盖')
const unit=computed(()=>rule.value==='ssh'?'毫秒':rule.value==='flow'?'MiB/s':'%')
const clock=(t:number)=>new Date(t).toLocaleString('zh-CN',{hour12:false,month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit'})
const nums=(s:string)=>s.split(/[\s,，]+/).filter(Boolean)
const label=(e:Incident)=>meta[e.Rule]?.[0]||e.Rule
const unknown=(s:string)=>{const [k,n,d]=s.split('|');return [meta[k]?.[0],n,d].filter(Boolean).join(' · ')}
let seq=0
onBeforeUnmount(()=>{seq++})
async function load(reset=false){
 if(busy.value)return
 const n=++seq
 try{
  const next:Panel=await bridge().AlertPanel(scope.value,page.value,tab.value===1)
  if(n!==seq)return
  if(!reset&&data.value&&data.value.Revision!==next.Revision){hint.value='配置刚刚更新，已重新加载。';reset=true}
  data.value=next
  if(reset){
   draft.value={...next.Rules[rule.value]}
   services.value=next.Plan.Services?.join(', ')||'';containers.value=next.Plan.Containers?.join(', ')||''
   ssh.value=next.Plan.SSH
  }
  if(page.value&&page.value*100>=next.Total)page.value=0
 }catch{if(n===seq)emit('lock')}
}
defineExpose({load})
watch([scope,tab],()=>{page.value=0;error.value=hint.value=expanded.value='';data.value=undefined;void load(true)},{immediate:true})
watch(page,()=>void load(!data.value))
watch(rule,()=>{if(data.value)draft.value={...data.value.Rules[rule.value]};error.value=hint.value=''})
async function apply(fn:()=>Promise<unknown>,message:string,reset=false){
 if(busy.value)return
 const n=++seq
 busy.value=true;error.value=hint.value=''
 try{await fn();if(n===seq)hint.value=message}
 catch(e){if(n===seq)error.value=String(e)}
 finally{busy.value=false;if(n===seq)await load(reset)}
}
function action(e:Incident,a:string){
 void apply(()=>bridge().AlertAction(e.Host,e.ID,a,e.Changed),a+' · '+label(e))
}
function save(inherit=false){
 const d=data.value,r=draft.value
 if(!d||!r)return
 if(!window.confirm((inherit?'恢复继承':'保存规则')+'「'+meta[rule.value][0]+'」？\n'+who.value+'\n变更只影响后续观测，受影响的旧记录将关闭。SSH 或对象规则变更后需重新启用定期探测。'))return
 void apply(()=>bridge().SaveRule(scope.value,rule.value,d.Revision,{...r},inherit),'规则已更新',true)
}
function watchPlan(enable:boolean){
 const d=data.value
 if(!d||!scope.value)return
 const plan={SSH:ssh.value,Services:nums(services.value),Containers:nums(containers.value)}
 const list=[...(plan.SSH?['SSH 响应']:[]),...plan.Services,...plan.Containers]
 if(enable&&(!list.length||plan.Services.length+plan.Containers.length>10)){error.value='请选择探测内容，服务和容器合计最多 10 个。';return}
 if(enable&&!window.confirm('对 '+who.value+' 启用每分钟额外只读请求？\n'+list.join('\n')+'\n仅使用日常身份。锁定或断开后停止，选择保留在本机。'))return
 void apply(()=>bridge().SetWatch(scope.value,d.Revision,d.Connection,enable?plan:{},enable),enable?'已启用本次会话的定期探测':'已停止探测',true)
}
function notify(){
 const d=data.value;if(!d)return
 if(!d.Notify&&!window.confirm('允许对所有主机发送 Windows 通用提示？不显示主机、地址、账号和具体读数。系统可能隐藏通知。'))return
 void apply(()=>bridge().SetNotifications(d.Revision,!d.Notify),'系统通知设置已保存')
}
</script>
<template>
<section class="eventPane">
 <div class="rail">
  <button v-for="(title,n) in tabs" :key="title" :disabled="busy" :aria-pressed="n===tab" @click="tab=n"><component :is="modes[n]"/>{{title}}</button>
  <span class="grow"/>
  <select v-model="scope" aria-label="告警范围" :disabled="busy"><option value="">全部主机</option><option v-for="h in hosts" :value="h.ID" :key="h.ID">{{name(h.ID)}}</option></select>
 </div>
 <div v-if="error||hint" role="status" :class="{warn:error}" class="feedback">{{error||hint}}</div>
 <template v-if="data">
 <div v-if="data.Isolated?.length" class="detail warn" role="alert">主机身份异常，已阻断连接。请独立核对指纹。<p v-for="id in data.Isolated" :key="id">{{name(id)}}</p></div>
 <div class="sub" v-if="tab<2">
  <b>{{tab===0?'当前风险与提醒':'本次解锁以来的记录'}} · {{data.Total}}</b>
  <span>{{tab===0?'确认后仍跟踪风险':'最多保留最近 500 条'}} · 锁定后清除</span>
  <span class="grow"/>
  <button class="line" @click="notify" :disabled="busy"><Bell v-if="data.Notify"/><BellOff v-else/>系统通知{{data.Notify?'已开':'已关'}}</button>
 </div>
 <p v-if="data.Notify&&tab<2" class="note">{{data.Delivery||'仅发送通用提示，实际显示由 Windows 决定'}} · 已合并 {{data.Merged}} 条</p>
 <template v-if="tab<2">
  <article v-for="(e,n) in data.Entries" :key="tab===0?e.ID:e.ID+':'+n+':'+e.Changed" :class="'severity'+e.Level">
   <div class="line1"><span class="tagged"><ShieldAlert v-if="e.Level>1"/><Info v-else/>{{levels[e.Level]}}</span><b>{{label(e)}}</b><span class="subject">{{name(e.Host)}}</span><span class="grow"/><span>{{tab===0?e.State:e.Action}} {{e.Ack?' · 已确认':''}}</span></div>
   <p v-if="e.Object" class="obj">{{e.Object}}</p>
   <div class="readout">{{e.Evidence}}</div>
   <div class="line2"><Clock3/>{{clock(tab===0?e.Last:e.Changed)}} <span v-if="e.Seconds">· 越界 {{e.Seconds}} 秒</span> <span v-if="e.Muted>Date.now()">· 静默至 {{clock(e.Muted)}}</span>
    <span class="grow"/><button @click="emit('history',e.Host,tab===0?e.Last:e.Changed)">查看当时曲线</button><button @click="expanded=expanded===e.ID+n?'':e.ID+n">{{expanded===e.ID+n?'收起':'查看依据'}}</button>
    <template v-if="tab===0">
     <button v-if="e.Muted>Date.now()" @click="action(e,'解除静默')" :disabled="busy">解除静默</button>
     <template v-else-if="e.Rule!=='oom'"><button @click="action(e,'静默15分钟')" :disabled="busy">静默 15 分钟</button><button @click="action(e,'静默1小时')" :disabled="busy">静默 1 小时</button></template>
     <button class="line" :disabled="e.Ack||busy" @click="action(e,'确认')"><Check/>确认</button>
    </template>
   </div>
   <div class="detail" v-if="expanded===e.ID+n">首次触发 {{clock(e.First)}} · 最近观测 {{clock(e.Last)}} · {{e.Count}} 次有效观测<br>{{meta[e.Rule]?.[1]}}</div>
  </article>
  <div class="empty62" v-if="!data.Total"><Activity/>{{tab===0?'当前没有已触发的告警':'本次解锁后暂无事件记录'}}<small>没有新样本的主机无法判定健康状态。选择单台主机查看采集缺口。</small></div>
  <div class="pages" v-if="data.Total>100"><button :disabled="busy||!page" @click="page--"><ChevronLeft/>上一页</button>{{page+1}} / {{Math.ceil(data.Total/100)}}<button :disabled="busy||(page+1)*100>=data.Total" @click="page++">下一页<ChevronRight/></button></div>
  <div v-if="scope&&tab===0" class="gaps"><b>未知与未观测</b><p v-if="!data.Fresh">暂无新鲜基础样本，请核对连接状态。</p><p v-for="s in data.Unknown" :key="s">{{unknown(s)}}</p><p v-if="data.Fresh&&!data.Unknown?.length">已采集的指标暂无缺口。未授权的探测不会运行。</p></div>

 </template>
 <div v-if="tab===2&&draft" class="rules">
  <nav><button v-for="(v,k) in meta" :key="k" :aria-pressed="k===rule" :disabled="busy" @click="rule=String(k)">{{v[0]}}<span>{{data.Rules[k]?.Off?'关闭':data.Overrides?.includes(String(k))?'单机':' '}}</span></button></nav>
  <form @submit.prevent="save()">
   <h3>{{meta[rule][0]}}</h3>
   <p>{{meta[rule][1]}}</p>
   <label class="toggle"><input type="checkbox" v-model="draft.Off">停用此规则</label>
   <div class="fields" v-if="!draft.Off">
    <label v-if="data.Rules[rule].High">{{meta[rule][2]}}（{{unit}}）<input v-model.number="draft.High" type="number" min="1" :max="rule==='ssh'?9999:rule==='flow'?1048576:100" required></label>
    <label v-if="data.Rules[rule].Low">{{meta[rule][3]}}（{{unit}}）<input v-model.number="draft.Low" type="number" min="1" :max="rule==='ssh'?9998:100" required></label>
    <label v-if="data.Rules[rule].Hold">持续时间（秒）<input v-model.number="draft.Hold" type="number" min="30" max="1800" required></label>
    <label v-if="data.Rules[rule].Clear">恢复时间（秒）<input v-model.number="draft.Clear" type="number" min="30" max="1800" required></label>
    <template v-if="rule==='disk'">
     <label>严重 ≥（%）<input v-model.number="draft.Severe" type="number" min="1" max="100" required></label>
     <label>降级低于（%）<input v-model.number="draft.Lower" type="number" min="1" max="99" required></label>
     <label>严重持续（秒）<input v-model.number="draft.Urgent" type="number" min="30" max="1800" required></label>
    </template>
   </div>
   <div class="detail">应用范围　{{who}}<br>{{scope?(data.Overrides?.includes(rule)?'当前使用单机设置':'当前继承全局，保存后单独生效'):'设置仅在本机生效'}} · 只影响后续观测</div>
   <div class="actions"><button v-if="scope" :disabled="busy||!data.Overrides?.includes(rule)" type="button" @click="save(true)">恢复继承</button><button :disabled="busy" class="primary">保存规则</button></div>
  </form>
 </div>
 <div v-if="tab===3" class="schedule">
  <h3><Radio/>按主机授权只读探测</h3>
  <p v-if="!chosen">请先在右上角选择一台已连接的主机。没有授权时，不会发起额外请求。</p>
  <p v-else-if="chosen.Managed">管理连接已有资源、断线和流量告警。定期探测 SSH 耗时、服务和容器暂时只用于持续监控档案。</p>
  <template v-else>
   <p>{{who}}　·　{{data.Enabled?'已启用':'未启用'}}　{{data.Status}}</p>
   <label class="toggle"><input v-model="ssh" type="checkbox">测量 SSH 响应耗时（含通道建立和认证）</label>
   <label>预期运行的 systemd 服务<input v-model="services" placeholder="例如 nginx.service, redis.service" maxlength="1200"></label>
   <label>预期运行的容器完整 ID<input v-model="containers" placeholder="64 位小写十六进制 ID，多个用英文逗号分隔" maxlength="720"></label>
   <div class="detail">服务与容器合计最多 10 个，每分钟一次。仅查询状态、健康和重启计数。通道忙时跳过，容器更换后需重新选择。仅在本次会话生效，锁定或断开后停止。上次选择保存在本机加密档案中。</div>
   <div class="actions"><button v-if="data.Enabled" :disabled="busy" @click="watchPlan(false)">停止探测</button><button class="primary" :disabled="busy||!data.Connection" @click="watchPlan(true)">{{data.Connection?'确认探测范围':'等待在线样本'}}</button></div>
  </template>
 </div>
 </template>
</section>
</template>
<style scoped>
:global(.dialog.alertDialog){width:min(940px,94vw)}
:global(.alertDialog .dialogbody){padding:0 20px 18px;min-height:min(530px,65vh)}
.eventPane{font-size:13px;overflow-wrap:anywhere}
.rail,.line1,.line2,.sub,.pages,h3,.toggle{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
.rail{position:sticky;top:0;z-index:1;background:var(--panel);padding:14px 0 12px;border-bottom:1px solid var(--line);gap:5px}
.rail select{min-width:120px;max-width:32%;margin:0}
.rail button,nav button{padding:7px 10px;color:#b4bbcb}
button[aria-pressed=true]{color:#c5caff;background:#31364e}
svg{width:15px;height:15px;flex-shrink:0}
.sub{margin:14px 0}
.sub,.line2,.note,.feedback,small,.line1 span{color:var(--dim);font-size:12px}
.sub b,.line1 b{color:var(--ink);font-size:13px}
.feedback{color:var(--green);margin-top:12px}
.feedback.warn{color:#ffb18e}
article,.gaps,.schedule{margin-top:10px;background:#16191f;border:1px solid #303540;border-radius:8px;padding:14px 16px}
article{--tone:#98a8ff;border-left:3px solid var(--tone)}
.severity2{--tone:#eaba66}
.severity3{--tone:#ff958b}
.line1 .tagged{display:flex;align-items:center;gap:6px;color:var(--tone);font-weight:600}
.line1 .subject{padding-left:10px;border-left:1px solid #393e48;color:#c9cfdf}
.readout{margin:10px 0 6px;font-variant-numeric:tabular-nums}
.line2{gap:4px}
.line2 button{padding:5px 8px}
.obj{user-select:text}
.detail{padding:10px 12px;line-height:1.85;background:#232734;color:#b9c3df;font-size:12px;border-radius:6px;margin:10px 0}
.rules{display:grid;grid-template-columns:192px 1fr;margin-top:18px;gap:24px}
nav{display:flex;flex-direction:column;gap:3px;border-right:1px solid var(--line);padding-right:16px}
nav button{width:100%;justify-content:space-between}
nav span{font-size:11px}
.fields{display:grid;grid-template-columns:1fr 1fr;gap:0 14px}
.fields label,form{min-width:0}
.eventPane .toggle{display:flex;margin:15px 0;color:var(--ink)}
.eventPane input[type=checkbox]{width:15px;height:15px;margin:0;accent-color:var(--blue)}
h3{margin:0;font-size:16px}
.empty62{display:grid;justify-items:center;gap:12px;padding:66px 10px;color:var(--dim)}
.empty62 svg{width:28px;height:28px}
.pages{justify-content:center;margin-top:15px}
.gaps p{margin:6px 0;font-size:12px}
</style>
