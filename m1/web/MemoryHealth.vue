<script setup lang="ts">
import {computed,ref,onMounted,onBeforeUnmount} from 'vue'
import {Activity,ArrowDownLeft,ArrowUpRight,ChartNoAxesColumn,Clock3,MemoryStick,RefreshCw,ShieldCheck,TriangleAlert,Info,HardDrive} from '@lucide/vue'
import {bridge,date} from './types'
interface Report {
 At:number; Total:number; Available:number; SwapTotal:number; SwapFree:number
 Seconds:number; InKiB:number; OutKiB:number; Some:number[]|null; Full:number[]|null
 OOM:number; OOMDelta:number; JournalLines:number; Kills:number[]|null
 Owners:{Name:string;Count:number;KiB:number}[]|null; Scanned:number; Skipped:number; Capped:boolean
}
const p=defineProps<{id:string,token:string}>()
const r=ref<Report>(),busy=ref(false),error=ref('')
let alive=true
async function load(){
 if(busy.value)return
 busy.value=true;error.value='';r.value=undefined
 try{
  const report:Report=await bridge().MemoryHealth(p.id,p.token)
  if(alive)r.value=report
 }catch(e){if(alive)error.value=String(e)}
 finally{if(alive)busy.value=false}
}
onMounted(load)
onBeforeUnmount(()=>{alive=false})
const size=(n:number)=>n<0?'不可用':n>=1048576?(n/1048576).toFixed(2)+' GiB':n>=1024?(n/1024).toFixed(1)+' MiB':n.toFixed(n%1?2:0)+' KiB'
const speed=(n:number)=>n<0?'不可用':size(n)+'/s'
const pc=(n:number)=>n>99.9&&n<100?'>99.9%':n.toFixed(1)+'%'
const swap=computed(()=>r.value?.SwapTotal?100*(1-r.value.SwapFree/r.value.SwapTotal):0)
const assessment=computed(()=>{
 const x=r.value!
 const unknown=x.InKiB<0||x.OutKiB<0||x.Available<0||!x.Some||!x.Full
 const activity=x.InKiB>0||x.OutKiB>0
 const pressure=(x.Some?.[0]||0)>0||(x.Full?.[0]||0)>0
 const low=x.Available>=0&&x.Available/x.Total<0.1
 if(x.OOMDelta>0)return ['dangerous','采样期间发生内存不足终止','请优先检查负载突增和服务内存上限，并核对下方 OOM 记录。']
 if(pressure)return ['attention','最近 10 秒存在内存等待',activity?'同时检测到换页。请复测，并结合进程排行排查负载。':'请对照 60 秒和 300 秒的压力，确认等待是否持续。']
 if(low)return ['attention','可用内存低于 10%','建议查看业务负载并复测，确认可用内存能否回升。']
 if(unknown)return ['partial','部分指标不可用','权限或系统支持有限。请结合可见指标判断，缺失值不按零计算。']
 if(swap.value>=90)return ['attention','Swap 余量不足',activity?'本次有换页。请复测换入、换出和内存压力，观察是否持续。':'本次未检测到换页。Swap 中可能还保留着较少访问的数据，建议观察负载高峰，暂时无需清空。']
 if(activity)return ['partial','本次有换页活动','请结合压力和可用内存复测，单次换页不能说明存在性能问题。']
 return ['stable','当前未见明显内存压力',x.SwapTotal?'采样期间未检测到换页，最近 10 秒未见内存等待。':'此主机未启用 Swap，请关注负载高峰时的可用内存。']
})
</script>
<template>
<div class="memoryPage" aria-label="内存健康诊断">
 <div class="titleRow">
  <MemoryStick/><h2>内存健康诊断</h2><span class="readMark"><ShieldCheck/>只读</span>
  <span class="grow"/><small v-if="r">{{date(r.At)}} · 快照</small>
  <button class="line" :disabled="busy" @click="load"><RefreshCw/>{{busy?'采样中…':'重新诊断'}}</button>
 </div>
 <div v-if="busy" class="empty" role="status"><Activity/>正在采集两次内存数据，间隔约 2 秒…</div>
 <div v-else-if="error" class="empty" role="alert"><TriangleAlert/>{{error}}</div>
 <template v-else-if="r">
  <section class="verdict" :class="assessment[0]" role="status">
   <component :is="assessment[0]==='stable'?ShieldCheck:assessment[0]==='partial'?Info:TriangleAlert"/>
   <div><strong>{{assessment[1]}}</strong><p>{{assessment[2]}}</p></div>
  </section>
  <div class="stats">
   <section><h3><MemoryStick/>可用内存</h3><b>{{size(r.Available)}}</b>
    <div class="track"><i v-if="r.Available>=0" :style="{width:r.Available/r.Total*100+'%'}"/></div>
    <small>总计 {{size(r.Total)}}</small>
   </section>
   <section><h3><HardDrive/>Swap 占用</h3><b :class="{amber:swap>=90}">{{r.SwapTotal?pc(swap):'未启用'}}</b>
    <div class="track"><i :class="{hot:swap>=90}" :style="{width:swap+'%'}"/></div>
    <small v-if="r.SwapTotal">剩余 {{size(r.SwapFree)}} / {{size(r.SwapTotal)}}</small><small v-else>系统未配置交换空间</small>
   </section>
   <section class="rates"><h3><Activity/>换页速度<span class="grow"/><small>{{r.Seconds.toFixed(1)}} 秒均值</small></h3>
    <div><ArrowDownLeft/>换入<strong>{{speed(r.InKiB)}}</strong></div>
    <div><ArrowUpRight/>换出<strong>{{speed(r.OutKiB)}}</strong></div>
   </section>
  </div>
  <div class="memGrid">
   <section class="owners">
    <h3><ChartNoAxesColumn/>Swap 占用进程<span class="grow"/><small>按名称合计 · 前 10</small></h3>
    <div v-if="r.Owners?.length" class="rankList">
     <div class="rank" v-for="o in r.Owners" :key="o.Name">
      <span class="ellipsis" :title="o.Name">{{o.Name}}</span><small>× {{o.Count}}</small>
      <div class="track"><i :style="{width:o.KiB/r.Owners[0].KiB*100+'%'}"/></div><strong>{{size(o.KiB)}}</strong>
     </div>
    </div>
    <p v-else>{{r.Scanned?'可见进程中未发现 Swap 占用。':'未取得可用的进程信息。'}}</p>
    <small>已读 {{r.Scanned}} 个进程<span v-if="r.Skipped"> · 跳过 {{r.Skipped}} 个</span><span v-if="r.Capped"> · 已达扫描上限</span>。仅统计可见进程的私有换出页，合计可能与系统用量不同。</small>
   </section>
   <div class="rightStack">
    <section><h3><Activity/>内存压力 PSI</h3>
     <div class="psi"><small>等待占比</small><small v-for="s in [10,60,300]" :key="s">{{s}} 秒</small>
      <template v-for="(row,i) in [r.Some,r.Full]" :key="i"><span>{{i?'全部任务':'部分任务'}}</span><span v-for="n in 3" :key="n">{{row?row[n-1].toFixed(2)+'%':'—'}}</span></template>
     </div>
     <small v-if="!r.Some||!r.Full">部分 PSI 数据不可用，系统可能未启用该功能。</small>
     <small v-else>因内存不足而等待的时间占比，越高表示等待越多。</small>
    </section>
    <section><h3><Clock3/>内存不足终止记录 <small>OOM</small></h3>
     <div class="oom"><span>本次开机累计 <strong>{{r.OOM<0?'未知':r.OOM+' 次'}}</strong></span><span>采样新增 <strong>{{r.OOMDelta<0?'未知':r.OOMDelta+' 次'}}</strong></span></div>
     <div v-for="(at,i) in r.Kills" :key="i" class="kill">{{date(at)}} · 内核终止进程</div>
     <small v-if="!r.JournalLines">无可读内核日志。可能是权限受限、日志为空或系统不支持。</small>
     <small v-else>本次开机最近 {{r.JournalLines}} 条可读内核日志中{{r.Kills?.length?'仅列出最近的匹配时间。':'未匹配到终止记录。'}}</small>
    </section>
   </div>
  </div>
  <small>按需采样 · 时间按本机时区显示 · 诊断结果仅在本页显示，不修改服务器设置。</small>
 </template>
</div>
</template>
