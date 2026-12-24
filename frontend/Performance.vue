<script setup lang="ts">
import {ref,computed,watch,shallowRef,onBeforeUnmount} from 'vue'
import {RefreshCw,Database,ChartNoAxesCombined,Clock3,ShieldCheck,TriangleAlert} from '@lucide/vue'
import {bridge,date,type Observed} from './types'

type Point={From:number,To:number,Mean:number[],Peak:number[]}
type Gap={From:number,To:number,State:string,Recovered:boolean}
type Report={From:number,To:number,Online:number,Lost:number,Step:number,Days:number,Revision:string,Problem:string,
 Coverage:number,Availability:number,Peaks:number[],PeakTimes:number[],Points:Point[]|null,Gaps:Gap[]|null,
 Marks:{At:number,Rule:string,Level:number}[]|null,Forecast:{Days:number,From:number,To:number,Daily:number,Remaining:number,DaysLeft:number}|null}
const props=defineProps<{initial:string,hosts:Observed[],at:number}>()
const id=ref(props.hosts.find(h=>h.ID===props.initial)?.ID||props.hosts[0]?.ID||'')
const host=computed(()=>props.hosts.find(h=>h.ID===id.value))
const focus=ref(props.at),hours=ref(1),metric=ref(0),view=shallowRef<Report>()
const busy=ref(false),settings=ref(false),notice=ref(''),action=ref(''),days=ref(7),cursor=ref(-1)
const ranges=[1,24,168,720],labels=['1 小时','24 小时','7 天','30 天']
const metrics=['CPU','内存','根分区','上传','下载']
const colors=['#9a9eff','#48d7b1','#69c8e8','#e7ac73','#c098f5']
const categories:Record<string,string>={cpu:'CPU',mem:'内存',disk:'根分区',swap:'Swap',pressure:'内存压力',oom:'内存不足',link:'连接',ssh:'SSH',flow:'流量',object:'服务或容器'}
const duration=(n:number)=>n>=3600000?Math.floor(n/3600000)+' 小时 '+Math.floor(n%3600000/60000)+' 分':n>=60000?Math.floor(n/60000)+' 分 '+Math.floor(n%60000/1000)+' 秒':(n/1000).toFixed(1)+' 秒'
const percent=(v:number)=>v>=0?v.toFixed(2)+'%':'无可用数据'
const value=(n:number,k:number)=>n<0?'—':k<3?n.toFixed(1)+'%':n>1048576?(n/1048576).toFixed(2)+' MiB/s':(n/1024).toFixed(1)+' KiB/s'
const when=(at:number)=>new Date(at).toLocaleString('zh-CN',{month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit',hour12:false})
let seq=0
onBeforeUnmount(()=>++seq)
async function load(){
 const generation=++seq
 view.value=undefined;cursor.value=-1;notice.value='';action.value=''
 if(!host.value){busy.value=false;return}
 busy.value=true
 try{
  const result=await bridge().PerformanceHistory(id.value,hours.value,focus.value)
  if(seq!==generation)return
  view.value=result;days.value=result.Days||7
 }catch{if(seq===generation)notice.value='暂时无法读取，请检查工作区或返回最近时段重试。'}
 finally{if(seq===generation)busy.value=false}
}
watch([id,hours,focus],load,{immediate:true})
watch(()=>host.value?.ID,()=>{if(!host.value){++seq;view.value=undefined}})
async function change(){
 const v=view.value
 if(!action.value||!v||busy.value)return
 const generation=++seq
 busy.value=true
 try{
  await bridge().ChangeHistory(id.value,v.Revision,action.value,['policy','rebuild'].includes(action.value)?days.value:v.Days)
  if(seq===generation){settings.value=false;await load()}
 }catch{if(seq===generation){action.value='';notice.value='更改未完成。请刷新状态并核对本地存储。'}}
 finally{if(seq===generation)busy.value=false}
}
const confirmation=computed(()=>action.value==='one'?'清除当前主机的性能历史和历史告警标记':action.value==='all'?'清除所有主机的性能历史和历史告警标记':action.value==='rebuild'?'保留原文件，为所有主机创建新的加密历史库':days.value===0?'关闭记录并清除全部已保存的性能历史及告警标记':'所有主机启用本地加密历史，保留 '+days.value+' 天')
const scale=computed(()=>metric.value<3?100:Math.max(1,view.value?.Peaks[metric.value]||0,...(view.value?.Points||[]).map(p=>p.Mean[metric.value])))
const x=(at:number)=>{const v=view.value!;return (at-v.From)*1000/(v.To-v.From)}
const y=(n:number)=>144-136*n/scale.value
const bars=computed(()=>{
 const k=metric.value
 let avg='',peak=''
 for(const p of view.value?.Points||[]){
  if(p.Mean[k]<0)continue
  const l=x(p.From),r=x(p.To),top=y(p.Mean[k])
  avg+='M'+l+' 145V'+top+'H'+r+'V145Z'
  if(p.Peak[k]>p.Mean[k])peak+='M'+((l+r)/2)+' '+top+'V'+y(p.Peak[k])
 }
 return {avg,peak}
})
const readout=computed(()=>{
 const v=view.value;if(!v||cursor.value<0)return ''
 const at=Math.min(v.To-1,Math.round(v.From+(v.To-v.From)*cursor.value/1000))
 const p=v.Points?.find(r=>at>=r.From&&at<r.To)
 const k=metric.value
 return when(at)+'　'+(p?'均值 '+value(p.Mean[k],k)+' · 峰值 '+value(p.Peak[k],k):v.Gaps?.find(g=>at>=g.From&&at<g.To)?.State||'无观测')
})
const gaps=computed(()=>[...(view.value?.Gaps||[])].reverse())
const marks=computed(()=>view.value?.Marks||[])
function locate(at:number){hours.value=1;focus.value=at}
</script>
<template>
<div class="perf">
 <div class="strip">
  <select v-model="id" :disabled="busy||!!action" aria-label="历史主机" @change="focus=0;settings=false">
   <option v-for="h in hosts" :key="h.ID" :value="h.ID">{{h.Name}} · {{h.Address}}:{{h.Port}}</option>
  </select>
  <div class="ranges"><button v-for="(r,i) in ranges" :key="r" :aria-pressed="hours===r" :disabled="busy||!!action" @click="hours=r;settings=false">{{labels[i]}}</button></div>
  <button class="line" aria-label="刷新历史" :disabled="busy||!!action" @click="load"><RefreshCw/></button>
  <button class="line" :disabled="busy||!!action||!view" @click="settings=!settings"><Database/>{{settings?'返回分析':'历史设置'}}</button>
 </div>
 <div v-if="focus" class="strip">定位事件 · {{date(focus)}}<button class="line" :disabled="busy||!!action" @click="focus=0">返回最近时段</button></div>
 <p v-if="!host">请先添加服务器档案，无需连接即可查看已有历史。</p>
 <p v-if="busy" role="status">正在处理本机数据…</p>
 <p v-if="notice||view?.Problem" class="caution" role="status"><TriangleAlert/> {{notice||view?.Problem}}</p>
 <template v-if="view">
  <section v-if="settings" class="box config">
   <h3><ShieldCheck/>本机加密历史 · {{view.Days?'保留 '+view.Days+' 天':'未开启'}}</h3>
   <p>所有主机共用保留期，仅保存持续监控和管理连接期间的聚合指标与告警类别、时间和级别。不会连接主机或恢复监控。锁定即停止，尚未提交的最后一分钟可能留空。</p>
   <p>使用独立加密库，预算 256 MiB。索引可见时间和记录量。配置备份不含性能历史，恢复配置会关闭并清理历史。</p>
   <div v-if="!action" class="strip">
    <select aria-label="保留天数" v-model="days"><option :value="0">关闭并清除</option><option v-for="d in [1,7,30]" :value="d" :key="d">{{d}} 天{{d===7?' · 推荐':''}}</option></select>
    <button class="primary" :disabled="days===view.Days||busy" @click="action='policy'">更改保留策略</button>
    <button class="line" :disabled="busy" @click="action='one'">清除当前主机历史</button>
    <button class="line" :disabled="busy" @click="action='all'">清除全部历史</button>
    <button class="line" v-if="view.Problem.includes('保留原库')" :disabled="!days||busy" @click="action='rebuild'">保留原库并重建</button>
   </div>
   <div v-else class="review">
    <strong>{{confirmation}}</strong>
    <p v-if="action==='one'">{{host?.Name}} · {{host?.Address}}:{{host?.Port}}</p>
    <p>缩短保留期会裁剪旧数据。逻辑清除后无法从应用恢复，不保证物理擦除。账单、审计、巡检、已有离线备份及当前监控不受影响。</p>
    <button class="line" :disabled="busy" @click="action=''">取消</button>
    <button class="primary" :disabled="busy" @click="change">确认更改</button>
   </div>
  </section>
  <template v-else>
   <div class="stats">
    <div><span>监控连接可用率</span><strong>{{percent(view.Availability)}}</strong><small>在线 {{duration(view.Online)}}</small></div>
    <div><span>观测覆盖率</span><strong>{{percent(view.Coverage)}}</strong><small>可判定 {{duration(view.Online+view.Lost)}}</small></div>
    <div><span>明确断线</span><strong>{{duration(view.Lost)}}</strong><small>限监控重连阶段</small></div>
    <div><span>根分区预计剩余</span><strong>{{view.Forecast?view.Forecast.DaysLeft.toFixed(1)+' 天':'暂不估算'}}</strong><small>{{view.Forecast?'日增 '+(view.Forecast.Daily/1048576).toFixed(2)+' GiB':'需稳定容量和有效增长'}}</small></div>
   </div>
   <section class="box">
    <div class="strip"><h3><ChartNoAxesCombined/>性能趋势</h3>
     <button v-for="(name,k) in metrics" :aria-pressed="metric===k" :key="name" @click="metric=k">{{name}}</button>
     <small class="push">{{view.Step===3000?'会话采样 / 分钟聚合':view.Step/60000+' 分钟聚合'}} · {{view.Days?'加密 '+view.Days+' 天':'仅当前解锁会话'}}</small>
    </div>
    <div class="caption">{{readout||('峰值 '+value(view.Peaks[metric],metric)+(view.PeakTimes[metric]?'　'+date(view.PeakTimes[metric]):''))}}<small>实色均值 · 亮线峰值 · 空白无观测</small></div>
    <div class="graph">
     <svg viewBox="0 0 1000 150" preserveAspectRatio="none" aria-hidden="true">

      <path d="M0 8H1000M0 42H1000M0 76H1000M0 110H1000M0 144H1000" stroke="#303746"/>
      <path :d="bars.avg" :fill="colors[metric]" opacity=".68"/>
      <path :d="bars.peak" :stroke="colors[metric]" fill="none" stroke-width="2"/>
      <line v-if="focus" :x1="x(focus)" :x2="x(focus)" y1="2" y2="145" stroke="#fec579" stroke-width="2"/>
      <line v-if="cursor>=0" :x1="cursor" :x2="cursor" y1="2" y2="145" stroke="#eee"/>
     </svg>
     <span v-if="!bars.avg">本时段无可用数据</span>
     <input type="range" aria-label="按时间查看历史指标" :aria-valuetext="readout" min="0" max="1000" v-model.number="cursor" @pointermove="cursor=Math.round(1000*$event.offsetX/($event.target as HTMLElement).clientWidth)" @pointerleave="cursor=-1" @blur="cursor=-1"/>
    </div>
    <div class="axis"><span>{{when(view.From)}}</span><span>{{when((view.From+view.To)/2)}}</span><span>{{when(view.To)}}</span></div>
   </section>
   <p v-if="host?.Managed">管理主机在连接期间每 3 秒采样一次，切换标签或锁定界面时继续。断开后不采样。</p>
   <p>可用率仅反映监控连接，不能代表 VPS 服务 SLA。{{!view.Days?'未开启持久化，仅显示本次解锁后最近约 1 小时。':'没有历史的时段不会补采。'}}</p>
   <div class="lower">
    <section class="box"><h3><Clock3/>断线与观测缺口 · {{gaps.length}}</h3>
     <div class="scroll" tabindex="0"><div v-for="g in gaps" :key="g.From" class="gap"><b>{{g.State}}</b><span>{{when(g.From)}} — {{when(g.To)}}</span><span>{{g.Recovered?'恢复用时 ':''}}{{duration(g.To-g.From)}}</span></div>
     <p v-if="!gaps.length">所选区间内无已知缺口。</p></div>
    </section>
    <section class="box"><h3>告警标记 · {{marks.length}}</h3>
     <div class="scroll" tabindex="0"><button v-for="(m,i) in marks" :key="i" @click="locate(m.At)">{{categories[m.Rule]||'监控'}} · {{when(m.At)}}　定位</button>
     <p v-if="!marks.length">本时段暂无可见告警。</p></div>
    </section>
   </div>
   <p v-if="view.Forecast">依据 {{view.Forecast.Days}} 个有效日 · {{date(view.Forecast.From)}} 至 {{date(view.Forecast.To)}} · 余量 {{(view.Forecast.Remaining/1048576).toFixed(2)}} GiB。按近期净增长估算，实际耗尽时间可能不同。</p>
   <p v-else>预测使用近期 7 天内至少 3 个完整 UTC 日，每日磁盘观测覆盖 ≥80%。容量变化、数据稀疏、非正增长或回看事件时不估算。</p>
  </template>
 </template>
</div>
</template>
<style scoped>
:global(.dialog.perfDialog){width:min(1010px,95vw)}
.perf{display:grid;grid-template-columns:minmax(0,1fr);gap:13px}
.strip,.ranges,.caption,h3,.axis,.gap,.caution{display:flex;align-items:center;gap:8px}
.strip,.caption,.gap{flex-wrap:wrap}.strip select{flex:1;min-width:180px;width:240px;background:#14181f;border:1px solid var(--line);border-radius:5px;color:var(--ink);padding:7px 9px}
.ranges{gap:2px;border-radius:6px;padding:2px;background:#12161d}
button[aria-pressed]{padding:5px 10px;color:var(--dim)}
button[aria-pressed=true]{background:#363e60;color:#e1e4ff}
.stats,.lower{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:10px}
.lower{grid-template-columns:1.7fr 1fr}.stats>div,.box{padding:12px 15px;background:#161a21;border:1px solid var(--line);border-radius:7px;min-width:0}
.stats span,p,small,.axis,.gap{color:#a6b1c1;font-size:12px}
.stats strong{display:block;font-size:20px;font-weight:550;margin:4px 0}
h3,p{margin:0;line-height:1.65}h3{font-size:13px;color:var(--ink)}.push{margin-left:auto}
.caption,.axis{justify-content:space-between}.caption{margin:10px 0 4px;color:#d1d7e6}
.graph{height:150px;position:relative;display:grid;place-items:center;color:var(--dim)}
.graph svg,.graph input{position:absolute;margin:0;inset:0;width:100%;height:100%;max-width:none}
.graph input{opacity:0;cursor:crosshair}.graph:focus-within{outline:1px solid var(--blue)}
.scroll{max-height:124px;overflow:auto;margin-top:6px}.scroll button{display:block;color:#b8c1ff}
.gap{border-top:1px solid var(--line);padding:7px 0;justify-content:space-between}.gap b{font-weight:500;color:#d9deed}
.config,.review{display:grid;gap:14px}.config p{font-size:13px}.review{display:block;background:#24222a;border:1px solid #574639;border-radius:5px;padding:14px;overflow-wrap:anywhere}
.review strong,.caution{color:#f1be82}.review p{margin:10px 0}.review button{margin-right:8px}
@media(max-width:800px){.stats{grid-template-columns:repeat(2,minmax(0,1fr))}.lower{grid-template-columns:minmax(0,1fr)}}
</style>
