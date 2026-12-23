<script setup lang="ts">
import {computed,ref} from 'vue'
import {Activity,ArrowUpRight,LayoutGrid,List,Search,Star,HeartPulse,Unplug,Server,ShieldAlert,Clock3,RefreshCw,ChevronDown,Radio} from '@lucide/vue'
import {bytes,type Fleet,type FleetRow,type Host} from './types'
const p=defineProps<{monitorOnly?:boolean,fleet:Fleet,hosts:Host[],trust:Record<string,string>,busy:boolean}>()
const emit=defineEmits<{alerts:[h:Host],open:[h:Host],diagnose:[h:Host],disconnect:[h:Host],extend:[h:Host],measure:[id:string,n:number]}>()
const layout=ref<'cards'|'list'>('cards'),keyword=ref(''),group=ref(''),fav=ref(false),status=ref(''),order=ref('异常优先')
const groups=computed(()=>Array.from(new Set(p.hosts.map(h=>h.Group||'未分组'))))
const showTime=(t:number)=>t?new Date(t).toLocaleString('zh-CN',{hour12:false,month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit'}):'暂无采样'
const pct=(n:number)=>n<0?'—':(n>99.9&&n<100?'>99.9':Number(n.toFixed(1)))+'%'
const rate=(n:number,fresh:boolean)=>n<0?(fresh?'采集中':'—'):bytes(n)+'/s'
function metric(key:string,r:FleetRow,n:number){
 if(n>=0)return pct(n)
 if(!r.Fresh)return '—'
 if(key==='Swap')return r.Swap?.Total===0?'未启用':r.Extended?'不可用':'未采集'
 return key==='磁盘'?'已过期':'采集中'
}
function reason(r:FleetRow){
 if(['身份异常','数据过期','等待重连','重连中','已停止'].includes(r.Status))return r.Status
 if(r.Level>=2)return r.Alerts+' 条告警'
 if(!r.Fresh)return ''
 return [r.CPU>=90?'CPU':'',r.Memory>90?'内存':'',r.Disk>=85?'磁盘':''].filter(Boolean).join('、')
}
const items=computed(()=>{
 const map=new Map(p.hosts.map(h=>[h.ID,h]))
 return p.fleet.Rows.flatMap(r=>{
  const h=map.get(r.ID)
  if(!h)return []
  const why=reason(r),swap=r.Swap?.Total?100*r.Swap.Used/r.Swap.Total:-1
  const level=r.Status==='身份异常'||r.Status==='已停止'||r.Level===3||r.Disk>=95?'严重':why?'提醒':r.Fresh?'正常':'未观测'
  const priority=level==='严重'?0:why?1:r.Fresh?2:r.Occupied?3:4
  const measured=r.Fresh&&r.MeasuredAt>0&&p.fleet.At>=r.MeasuredAt&&p.fleet.At-r.MeasuredAt<=60000
  const latency=measured?r.Latency:-1
  const value:Record<string,number>={'CPU':r.CPU,'内存':r.Memory,'磁盘':r.Disk,'Swap':swap,'SSH 耗时':latency,'下行':r.Down,'上行':r.Up}
  return [{r,h,why,level,priority,latency,value}]
 })
})
const totals=computed(()=>({
 fresh:items.value.filter(x=>x.r.Fresh).length,
 focus:items.value.filter(x=>x.why).length,
 normal:items.value.filter(x=>x.level==='正常').length,
 occupied:items.value.filter(x=>x.r.Occupied).length,
 last:Math.max(0,...items.value.map(x=>x.r.At))
}))
const frozen=ref<string[]>([])
function freeze(){
 if(!frozen.value.length)frozen.value=rows.value.map(x=>x.h.ID)
}
function thaw(e:FocusEvent){
 if(!(e.currentTarget as HTMLElement).contains(e.relatedTarget as Node|null))frozen.value=[]
}
const rows=computed(()=>{
 const q=keyword.value.toLowerCase().trim()
 const fixed=new Map(frozen.value.map((k,i)=>[k,i]))
 return items.value.filter(({h,r,why,level})=>
  (!fav.value||h.Favorite)&&(!group.value||(h.Group||'未分组')===group.value)&&
  (!q||[h.Name,h.Group,h.Address,String(h.Port)].some(s=>s?.toLowerCase().includes(q)))&&
  (!status.value||status.value===r.Status||status.value===level||status.value==='需关注'&&why))
 .sort((a,b)=>{
  if(fixed.size)return (fixed.get(a.h.ID)??201)-(fixed.get(b.h.ID)??201)
  const k=order.value
  const diff=k==='异常优先'?a.priority-b.priority:k==='名称'?0:b.value[k]-a.value[k]
  return diff||a.h.Name.localeCompare(b.h.Name,'zh-CN')||a.h.ID.localeCompare(b.h.ID)
 })
})
function clear(){keyword.value=group.value=status.value='';fav.value=false}
const fields=['CPU','内存','磁盘','Swap']
const expanded=ref('')
function probe(r:FleetRow,h:Host){
 if(window.confirm('对「'+h.Name+'」 '+h.Address+' · '+h.Port+' 发起一次额外的 SSH 只读请求？耗时包含认证和通道建立。每个会话每分钟限一次。'))emit('measure',h.ID,r.Connection)
}
</script>
<template>
<div class="fleet" :class="{compact:layout==='list'}">
 <div class="fhead">
  <div><h1>{{monitorOnly?'持续监控':'全部主机'}} <span>{{hosts.length}}</span></h1><small><Clock3/>最近采样　{{showTime(totals.last)}}</small></div>
  <div class="mode"><button aria-label="卡片视图" :aria-pressed="layout==='cards'" @click="layout='cards'"><LayoutGrid/>卡片</button><button aria-label="列表视图" :aria-pressed="layout==='list'" @click="layout='list'"><List/>列表</button></div>
 </div>
 <div class="counters">
  <button @click="status=''" :aria-pressed="!status"><Server/><span>会话占用</span><strong>{{totals.occupied}}<em> / 5</em></strong></button>
  <button @click="status='在线'" :aria-pressed="status==='在线'"><Radio/><span>正在采样</span><strong>{{totals.fresh}}</strong></button>
  <button @click="status='需关注'" :aria-pressed="status==='需关注'" title="身份或连接异常、数据过期、当前 CPU ≥90%、内存 >90% 或磁盘 ≥85%。包括持续告警与当前读数提示。"><ShieldAlert/><span>需关注</span><strong>{{totals.focus}}</strong></button>
  <button @click="status='未观测'" :aria-pressed="status==='未观测'" title="没有当前样本且没有明确异常的档案。连接异常计入需关注。"><Clock3/><span>未观测</span><strong>{{hosts.length-totals.normal-totals.focus}}</strong></button>
 </div>
 <div class="filters">
  <div class="searchBox"><Search/><input v-model="keyword" placeholder="搜索名称、地址或分组" aria-label="搜索全部主机"></div>
  <select aria-label="主机分组" v-model="group"><option value="">所有分组</option><option v-for="g in groups" :key="g">{{g}}</option></select>
  <select aria-label="连接状态筛选" v-model="status"><option value="">所有状态</option><option v-for="s in ['需关注','严重','提醒','正常','未观测','在线','连接中','重连中','等待重连','数据过期','已停止','未连接','身份异常']" :key="s">{{s}}</option></select>
  <button class="onlyFav" :aria-pressed="fav" aria-label="仅看收藏" title="仅看收藏" @click="fav=!fav"><Star :fill="fav?'currentColor':'none'"/></button>
  <select aria-label="主机排序" v-model="order"><option v-for="k in ['异常优先','名称',...fields,'下行','上行','SSH 耗时']" :key="k" :value="k">{{k}}{{k==='异常优先'||k==='名称'?'':' ↓'}}</option></select>
 </div>
 <div class="result"><span>显示 {{rows.length}} 台　·　正常 {{totals.normal}} 台</span><span>仅展示已连接会话的数据 · 超过 10 秒未更新标为过期</span></div>
 <div class="grid" @focusin="freeze" @focusout="thaw">
  <article v-for="{r,h,why,level,latency,value} in rows" :key="h.ID" :data-host="h.ID" :class="{attention:!!why,offline:!r.Fresh}">
   <div class="top">
    <div class="machine"><b :title="h.Name"><Star v-if="h.Favorite" fill="currentColor"/>{{h.Name}}</b>
     <small :title="h.Address+' · '+h.Port+' / '+(h.Group||'未分组')">{{h.Address}} · {{h.Port}}　{{h.Group||'未分组'}}</small></div>
    <span class="pill" :class="{ok:r.Fresh,bad:!!why,critical:level==='严重'}"><i/>{{why?level+' · ':''}}{{r.Status}}</span>
   </div>
   <div class="metrics">
    <div v-for="key in fields" :key="key" :title="key==='磁盘'&&r.DiskAt?'根分区 · '+showTime(r.DiskAt):key==='Swap'&&!r.Extended?'基础采集未读取 Swap':key">
     <label>{{key}}</label>
     <b :class="{minor:value[key]<0,hot:key==='内存'?value[key]>90:value[key]>=(key==='磁盘'?85:90)}">{{metric(key,r,value[key])}}</b>
     <div class="track"><i :style="{width:Math.max(0,Math.min(100,value[key]))+'%'}"/></div>
    </div>
   </div>
   <div class="traffic"><span>↓ {{rate(r.Down,r.Fresh)}}</span><span>↑ {{rate(r.Up,r.Fresh)}}</span><span :title="r.MeasuredAt?'SSH 请求 · '+showTime(r.MeasuredAt):'手动测量，含认证和通道建立'">SSH {{latency<0?'—':latency+' ms'}}</span></div>
   <div class="bottom">
    <small :title="showTime(r.At)">{{r.Alerts?r.Alerts+' 条'+(r.Level===3?' · 需立即核实':r.Level===2?' · 需关注':' · 信息'):why&&r.Fresh?why+' 偏高':r.At?showTime(r.At):'暂无采样'}}</small>
    <button class="detailsBtn" :aria-expanded="expanded===h.ID" :aria-label="'更多操作 '+h.Name" @click="expanded=expanded===h.ID?'':h.ID">更多<ChevronDown/></button>
    <button class="jump" :disabled="busy" @click="emit('open',h)">{{r.Status==='身份异常'?'核对身份':r.Occupied&&r.Status!=='已停止'?'查看':r.Status==='已停止'?'重新连接':'连接'}}<ArrowUpRight/></button>
   </div>
   <div class="more" v-if="expanded===h.ID">
    <small>{{h.Name}} · {{h.Address}} · {{h.Port}} · {{h.Group||'未分组'}}</small>
    <small v-if="r.Swap?.Total">Swap 已用 {{bytes(r.Swap.Used*1024)}} / {{bytes(r.Swap.Total*1024)}} · 占用率需结合换页和内存压力判断。</small>
    <small v-if="r.Occupied">{{r.Extended?'扩展采集':'基础采集，未读取 Swap'}} · {{showTime(r.At)}}<template v-if="r.MeasuredAt"> · 上次 SSH 请求 {{r.Latency}} ms（{{showTime(r.MeasuredAt)}}）</template></small>
    <small v-else-if="!trust[h.ID]&&r.Status!=='身份异常'">请先完成主机指纹核对。建立信任后可在断开状态选择扩展采集。</small>
    <small v-else-if="r.Status==='身份异常'">请通过服务商控制台独立核对主机指纹。</small>
    <div>
     <button @click="emit('alerts',h)"><ShieldAlert/>事件中心</button>
     <button @click="emit('diagnose',h)"><HeartPulse/>连接诊断</button>
     <button v-if="r.Fresh" :disabled="busy||r.Measuring||r.NextProbe>fleet.At" @click="probe(r,h)"><Activity/>{{r.Measuring?'测量中':r.NextProbe>fleet.At?Math.ceil((r.NextProbe-fleet.At)/1000)+' 秒后可测':'测量 SSH 耗时'}}</button>
     <button v-if="r.Occupied" :disabled="busy" @click="emit('disconnect',h)"><Unplug/>断开</button>
     <button v-else-if="trust[h.ID]&&r.Status!=='身份异常'" :disabled="busy" @click="emit('extend',h)"><RefreshCw/>扩展采集</button>
    </div>
   </div>
  </article>
 </div>
 <div class="noRows" v-if="!rows.length">没有匹配的主机 <button @click="clear">清除筛选</button></div>
</div>
</template>
<style scoped>
:global(.fleetEntry){justify-content:flex-start;margin:9px 10px 0;padding:9px 11px;color:#bec5d6;flex-shrink:0}
:global(.fleetEntry[aria-pressed=true]){background:#272c3d;color:var(--blue)}
.fleet{flex:1;min-height:0;overflow:auto;container-type:inline-size;padding:19px 20px 30px}
.fhead,.mode,.counters button,.filters,.searchBox,.result,.top,.traffic,.bottom,.more>div,.noRows{display:flex;align-items:center;gap:9px}
.fhead,.top,.result,.traffic{justify-content:space-between}
h1{font-size:20px;font-weight:600;line-height:1.4;margin:0 0 4px}h1 span{font-size:13px;color:var(--dim);font-weight:400}
.fhead small{display:flex;align-items:center;gap:6px}
.fleet svg{height:15px;width:15px}.fhead small svg,.bottom svg{width:13px;height:13px}
.mode{border:1px solid var(--line);padding:3px;gap:3px;background:#181b21;border-radius:7px}
.mode button{padding:5px 12px;color:var(--dim)}
.mode button[aria-pressed=true],.onlyFav[aria-pressed=true]{color:var(--ink);background:#33394b}
.counters{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:12px;margin:17px 0}
.counters button{background:var(--panel);border:1px solid var(--line);border-radius:7px;justify-content:flex-start;padding:14px;color:#b9c1d1}
.counters button[aria-pressed=true]{border-color:var(--blue)}
.counters svg{color:var(--blue);height:18px;width:18px}
.counters button:nth-child(2) svg{color:var(--green)}.counters button:nth-child(3) svg{color:#e9b669}.counters button:last-child svg{color:var(--dim)}
strong{font-size:21px;font-weight:600;color:var(--ink);margin-left:auto;font-variant-numeric:tabular-nums}
em{font-size:12px;color:var(--dim);font-style:normal;font-weight:400}
.filters{flex-wrap:wrap;gap:8px}.filters>*{min-height:33px;background:var(--panel);border:1px solid #333946;border-radius:5px;color:#c9d0df}
.filters select{max-width:150px;flex:none}
.searchBox{padding:0 10px;flex:1;min-width:145px}.searchBox:focus-within{border-color:var(--blue)}.searchBox input{background:none;min-width:0;flex:1;outline:none}
.searchBox svg,.result{color:var(--dim)}
.result{font-size:12px;margin:15px 0 10px}
.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(360px,100%),1fr));gap:13px;align-items:start}
.grid article{border:1px solid #323743;border-radius:9px;min-width:0;padding:15px 16px 11px;background:var(--panel);font-variant-numeric:tabular-nums}
.grid article:only-child{max-width:630px}
.grid article:focus-within,.grid article:hover,.counters button:hover{border-color:#565f78}
.machine{min-width:0}.machine b,.machine small,.bottom small{display:block;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.machine b{font-size:15px;font-weight:600}.machine svg{width:13px;height:13px;margin-right:6px;color:#edbf69;vertical-align:baseline}
.machine small{margin-top:2px}
.pill{display:flex;align-items:center;gap:6px;flex-shrink:0;color:#afb8ca;font-size:11.5px;border-radius:14px;padding:3px 9px;background:#282e37}
.pill i{height:6px;width:6px;border-radius:50%;background:currentColor}
.pill.ok{background:#183932;color:#66d7af}.pill.bad{background:#392e23;color:#efc07d}
.pill.critical{background:#46282e;color:#ffaca4}
.metrics{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:14px;margin:17px 0 13px}
.metrics label{display:block;font-size:12px;color:#abb3c3}
.metrics b{display:block;font-size:16px;font-weight:500;margin:3px 0 6px}
.metrics b.minor{font-size:12px;line-height:24px;color:var(--dim)}.metrics .hot,.attention .bottom small{color:#f2bd7e}
.track{height:4px;background:#303643;border-radius:2px;overflow:hidden}.track i{display:block;height:100%;background:var(--blue)}
.metrics>div:nth-child(2) i{background:var(--green)}.metrics>div:nth-child(3) i{background:#66bad0}.metrics>div:nth-child(4) i{background:#b494ed}
.offline .metrics b,.offline .traffic{color:#8690a4}
.traffic{font-size:12px;color:#c3cbda;gap:6px;flex-wrap:wrap}
.bottom{border-top:1px solid var(--line);margin-top:13px;padding-top:10px;gap:5px}
.bottom small{margin-right:auto}.bottom button,.more button{font-size:12px;gap:4px;padding:4px 8px}
.detailsBtn{color:#b0b9ca}.jump{background:#2c3144;color:#c4caff;border:1px solid #404967}
.more{border-top:1px solid var(--line);margin-top:10px;padding-top:9px;overflow-wrap:anywhere}
.more>div{gap:5px;margin-top:8px;flex-wrap:wrap}.more button{background:#282e38;color:#dce1ed}
.noRows{padding:64px 0;justify-content:center;color:var(--dim)}.noRows button{color:var(--blue)}
.compact .grid{grid-template-columns:minmax(0,1fr);gap:7px}
.compact .grid article{max-width:none;padding:10px 14px;display:grid;grid-template-columns:minmax(190px,1fr) minmax(250px,1.4fr) minmax(156px,auto);gap:6px 22px;align-items:center}
.compact .metrics,.compact .bottom{margin:0;padding:0;border:0}.compact .top,.compact .metrics{grid-row:1/3}
.compact .traffic,.compact .bottom{grid-column:3}
.compact .metrics b{font-size:13px;line-height:20px}.compact .traffic{font-size:11px}.compact .more{grid-column:1/-1}
@container(max-width:820px){
 .counters{gap:6px}.counters button{padding:10px;gap:6px;font-size:12px}.counters svg{width:14px}strong{font-size:17px}
 .compact .grid article{grid-template-columns:minmax(0,1fr) minmax(0,1fr);gap:9px 22px}.compact .top,.compact .metrics{grid-row:1}
 .compact .traffic{grid-column:1}.compact .bottom{grid-column:2}
}
@container(max-width:630px){
 .counters{grid-template-columns:1fr 1fr}.compact .grid article{display:block}.compact .metrics,.compact .bottom{margin-top:9px}
 .compact .metrics{margin-bottom:8px}.filters select{max-width:120px}.searchBox{flex-basis:100%}
}
</style>
