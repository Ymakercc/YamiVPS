<script setup lang="ts">
import {nextTick,computed,onBeforeUnmount,ref,shallowRef,watch} from 'vue'
import {Wallet,ShieldCheck,CalendarClock,ArrowRight,ArrowLeft,Plus,Pencil,Trash2,RefreshCw,CalendarDays,Server,TriangleAlert} from '@lucide/vue'
import {bridge,type Host,type DueSummary} from './types'
type Form={Provider:string,Region:string,Route:string,Purchase:string,Due:string,Zone:string,Currency:string,Months:number,Amount:string}
type Bill=Form&{ID:string,Days:number,Stage:number,Review:boolean,UnknownZone:boolean,Next:string}
type Page={Summary:DueSummary,Digits:Record<string,number>,Available:string[]|null,Providers:string[]|null,Revisions:Record<string,string>,Bills:Bill[]|null,Totals:{Currency:string,Monthly:string,Annual:string,Due:string,Overdue:string,Count:number}[]|null,Missing:number,Free:number,PendingReview:number}
const p=defineProps<{hosts:Host[],initial:string}>()
const emit=defineEmits<{updated:[],lock:[]}>()
const today=new Date()
const month=ref(String(today.getFullYear())+'-'+String(today.getMonth()+1).padStart(2,'0'))
const zone=Intl.DateTimeFormat().resolvedOptions().timeZone||'UTC'
const zones=Array.from(new Set([zone,'UTC','Asia/Shanghai','Asia/Hong_Kong','Asia/Tokyo','Asia/Singapore','America/Los_Angeles','America/New_York','Europe/London',...((Intl as any).supportedValuesOf?.('timeZone')||[])]))
const periods:Record<number,string>={1:'月付',3:'季付',12:'年付'}
const blank=():Form=>({Provider:'',Region:'',Route:'',Purchase:'',Due:'',Zone:zone,Months:1,Currency:'USD',Amount:''})
const page=shallowRef<Page>(),provider=ref(''),code=ref(''),busy=ref(false),message=ref(''),error=ref('')
const form=ref(blank()),selected=ref(''),mode=ref<'list'|'edit'|'renew'>('list'),date=ref('')
const hosts=computed(()=>new Map(p.hosts.map(h=>[h.ID,h])))
const title=(id:string)=>{const h=hosts.value.get(id);return h?h.Name+' · '+h.Address+':'+h.Port:'档案不可用'}
const rows=computed(()=>page.value?.Bills||[])
const original=computed(()=>rows.value.find(r=>r.ID===selected.value))
const currencies=computed(()=>Object.keys(page.value?.Digits||{}).sort())
const precision=computed(()=>page.value?.Digits[form.value.Currency])
const allowed=computed(()=>p.hosts.filter(h=>page.value?.Available?.includes(h.ID)))
const level=(r:Bill)=>r.Review||r.UnknownZone?'check':r.Days<0?'late':r.Days<=7?'soon':r.Days<=30?'near':'later'
const remaining=(r:Bill)=>r.Review?'待复核':r.UnknownZone?'时区无效':r.Days===0?'今天到期':r.Days<0?'逾期 '+(-r.Days)+' 天':'剩 '+r.Days+' 天'
let seq=0,last=0,initial=p.initial
onBeforeUnmount(()=>seq++)
function clear(){error.value=message.value=''}
async function load(silent=false){
 if(busy.value||mode.value!=='list')return
 if(silent&&Date.now()-last<30000)return
 if(!silent){seq++;clear();page.value=undefined}
 if(!/^\d{4}-\d\d$/.test(month.value)){error.value='请选择有效月份';return}
 const n=++seq
 try{
  const result:Page=await bridge().Billing(month.value,provider.value,code.value)
  if(n!==seq)return
  last=Date.now();page.value=result
  if(initial){const id=initial;initial='';edit(id)}
 }catch(e){if(seq===n){error.value=String(e);if(error.value.includes('锁定'))emit('lock')}}
}
defineExpose({poll:()=>load(true)})
watch([month,provider,code],()=>void load(),{immediate:true})
function edit(id:string,renew=false){
 if(!page.value?.Revisions[id])return
 seq++;clear();selected.value=id
 const r=original.value
 form.value=r?{Provider:r.Provider,Region:r.Region,Route:r.Route,Purchase:r.Purchase,Due:r.Due,Zone:r.Zone,Months:r.Months,Currency:r.Currency||'USD',Amount:r.Amount}:blank()
 mode.value=renew?'renew':'edit'
 void nextTick(()=>document.querySelector('.costDialog .dialogbody')?.scrollTo(0,0))
 date.value=r?.Next||''
}
function add(){
 if(allowed.value[0])edit(allowed.value[0].ID)
 else message.value='所有档案都已登记账单，可直接编辑。'
}
function back(){clear();mode.value='list';selected.value='';form.value=blank();date.value='';void load()}
async function submit(kind:'edit'|'renew'|'clear'){
 const r=original.value,id=selected.value,rev=page.value?.Revisions[id]
 if(!rev||busy.value)return
 const input={...form.value}
 if(input.Amount==='')input.Currency=''
 const detail=kind==='renew'?'确认已自行续费，将到期日从 '+r?.Due+' 改为 '+date.value+'？':kind==='clear'?'清除该档案的账单和本期提醒？已有离线备份不受影响。':(r?.Review?'已核对新端点，确认账单仍属于该主机？':'保存到本机加密档案？')+'\n'+input.Due+' · '+input.Zone+' · '+(input.Amount===''?'仅登记日期':input.Amount+' '+input.Currency+' '+periods[input.Months])
 if(!window.confirm(title(id)+'\n'+detail+'\n不会登录服务器、付款或自动续费。'))return
 const n=++seq;busy.value=true;clear()
 try{
  if(kind==='renew')await bridge().RenewBill(id,rev,date.value)
  else if(kind==='clear')await bridge().ClearBill(id,rev)
  else await bridge().SaveBill(id,rev,JSON.stringify(input))
  if(n!==seq)return
  busy.value=false;mode.value='list';selected.value='';date.value='';form.value=blank()
  emit('updated')
  if(provider.value||code.value){provider.value=code.value='';await nextTick()}
  await load()
  if(!error.value)message.value=kind==='clear'?'账单已清除':kind==='renew'?'新到期日已登记':'账单已保存到本机'
 }catch(e){if(n===seq){error.value=String(e);if(error.value.includes('锁定'))emit('lock')}}
 finally{busy.value=false}
}
</script>
<template>
<section class="costs">
 <template v-if="mode==='list'">
  <div class="controls">
   <label><CalendarDays/>待付月份<input type="month" v-model="month" aria-label="待付月份" min="0001-01" max="9999-12"></label>
   <select v-model="provider" aria-label="按服务商筛选"><option value="">全部服务商</option><option v-for="v in page?.Providers" :key="v">{{v}}</option></select>
   <select v-model="code" aria-label="按币种筛选"><option value="">全部币种</option><option v-for="v in currencies" :key="v">{{v}}</option></select>
   <span class="grow"/>
   <button class="line" title="刷新账单" aria-label="刷新账单" @click="load()"><RefreshCw/></button>
   <button class="primary" :disabled="!hosts.size||!page" @click="add"><Plus/>登记账单</button>
  </div>
  <template v-if="page">
   <p class="warn" v-if="page.Summary.SaveFailed">提醒进度保存失败，可能再次显示。请检查本机存储。</p>
   <div class="moneyTable" v-if="page.Totals?.length">
    <div class="money header"><span>原币种</span><span>月均估算</span><span>年化估算</span><span>当月待付</span><span>全部逾期</span></div>
    <div v-for="t in page.Totals" :key="t.Currency" class="money">
     <b><Wallet/>{{t.Currency}} <small>{{t.Count}} 台</small></b><strong>{{t.Monthly}}</strong><strong>{{t.Annual}}</strong><strong class="positive">{{t.Due}}</strong><strong :class="{late:!/^0(\.0+)?$/.test(t.Overdue)}">{{t.Overdue}}</strong>
    </div>
   </div>
   <div class="facts"><span>未填金额 {{page.Missing}} 台</span><span>免费 {{page.Free}} 台</span><span>待复核 {{page.PendingReview}} 台</span><span class="grow"/>原币分别汇总 · 待付按登记到期日计算，逾期单列</div>
   <div class="sectionTitle"><b>到期清单</b><span>{{rows.length}} 台 · 全部月份</span><span class="grow"/><ShieldCheck/>仅保存在本机</div>
   <div class="billList" v-if="rows.length">
    <div class="bill tableHeader"><span>主机 / 服务商</span><span>到期日 / 时区</span><span>费用 / 周期</span><span>状态</span><span>操作</span></div>
    <div v-for="r in rows" :key="r.ID" class="bill" :data-bill="r.ID">
     <div><b :title="title(r.ID)">{{hosts.get(r.ID)?.Name}}</b><small>{{hosts.get(r.ID)?.Address}} · {{hosts.get(r.ID)?.Port}}</small><small>{{[r.Provider,r.Region,r.Route].filter(Boolean).join(' · ')||'未填服务商'}}</small></div>
     <div>{{r.Due}}<small>{{r.Zone}}</small></div>
     <div>{{r.Amount===''?'未填金额':r.Currency+' '+r.Amount}}<small>{{periods[r.Months]}}</small></div>
     <div><span class="duePill" :class="level(r)"><CalendarClock/>{{remaining(r)}}</span></div>
     <div class="buttons">
      <button class="icon" :aria-label="'编辑账单 '+title(r.ID)" title="编辑账单" @click="edit(r.ID)"><Pencil/></button>
      <button class="line" @click="edit(r.ID,!r.Review&&!r.UnknownZone)">{{r.Review||r.UnknownZone?'复核':'登记续费'}}</button>
     </div>
    </div>
   </div>
   <div v-else class="noBills"><CalendarClock/><b>{{!hosts.size?'先添加服务器档案':provider||code?'没有匹配的账单':'还没有账单'}}</b><span>仅填写到期日即可开始提醒，无需连接 VPS。</span></div>
   <p v-if="rows.some(r=>r.Days<0&&!r.UnknownZone&&!r.Review)" class="warn">账单记录已到期，服务状态未核实。请在服务商处确认续费情况。</p>
   <p v-if="page.PendingReview">端点发生变更或时区无法识别。复核前暂停该项提醒和费用汇总。</p>

   <p class="foot">按账单地自然日提前 30、7、3、1 天，到期当天及首次逾期在应用内提醒。关闭或锁定期间暂停，下次解锁补算。</p>
  </template>
 </template>
 <template v-else>
  <div class="controls"><button class="line" :disabled="busy" @click="back"><ArrowLeft/>返回清单</button><h3>{{mode==='renew'?'登记续费':original?'编辑账单':'登记账单'}}</h3><span class="grow"/><ShieldCheck/>本机加密 · 手动登记</div>
  <div class="target" v-if="original"><Server/>{{title(selected)}}</div>
  <form v-if="mode==='renew'&&original" @submit.prevent="submit('renew')">
   <div class="renew">
    <div><small>原到期日 · {{periods[original.Months]}}</small><strong>{{original.Due}}</strong></div>
    <ArrowRight/>
    <label>新到期日<input type="date" required max="9999-12-31" v-model="date"></label>
   </div>
   <p>账单时区为 {{original.Zone}}。按周期预览 {{original.Next||'超出日期范围'}}，请根据服务商记录更正。此操作只更新本机日期，付款请自行完成。</p>
   <div class="actions"><button type="button" @click="back" :disabled="busy">取消</button><button class="primary" :disabled="busy||date<=original.Due">确认新到期日</button></div>
  </form>
  <form v-else @submit.prevent="submit('edit')" autocomplete="off">
   <p v-if="original?.Review" class="warn"><TriangleAlert/> 主机地址或端口已更改。核实账单归属后再保存。</p>
   <label v-if="!original">关联主机<select v-model="selected" required aria-label="关联主机"><option v-for="h in allowed" :key="h.ID" :value="h.ID">{{title(h.ID)}}</option></select></label>
   <div class="fields">
    <label>下一到期日<input v-model="form.Due" required type="date" min="0001-01-01" max="9999-12-31"></label>
    <label>账单时区<input list="costZones" v-model.trim="form.Zone" required maxlength="64" placeholder="Asia/Shanghai"><datalist id="costZones"><option v-for="v in zones" :key="v" :value="v"/></datalist></label>
    <label>购买日（选填）<input v-model="form.Purchase" type="date" min="0001-01-01" :max="form.Due||'9999-12-31'"></label>
    <label>服务商<input maxlength="64" v-model.trim="form.Provider" placeholder="选填"></label>
    <label>机房<input maxlength="64" v-model.trim="form.Region" placeholder="选填"></label>
    <label>线路<input maxlength="64" v-model.trim="form.Route" placeholder="选填"></label>
    <label>付款周期<select v-model="form.Months"><option v-for="n in [1,3,12]" :key="n" :value="n">{{periods[n]}}</option></select></label>
    <label>每期金额（选填）<input type="text" v-model.trim="form.Amount" inputmode="decimal" maxlength="24" :placeholder="'免费填 0，最多 '+precision+' 位小数'"></label>
    <label>币种<select v-model="form.Currency" aria-label="账单币种"><option v-for="v in currencies" :key="v">{{v}}</option></select></label>
   </div>
   <div class="safety"><ShieldCheck/>只在本机记录。留空金额不计入估算，请勿填写密码、密钥或令牌。不会付款或自动续费。</div>
   <div class="actions"><button v-if="original" type="button" class="danger" :disabled="busy" @click="submit('clear')"><Trash2/>清除账单</button><span class="grow"/><button type="button" @click="back" :disabled="busy">取消</button><button class="primary" :disabled="busy">保存账单</button></div>
  </form>
 </template>
 <div v-if="message||error" role="status" :class="error?'warn':'positive'">{{error||message}}</div>
</section>
</template>
<style scoped>
:global(.dialog.costDialog){width:min(990px,94vw)}
.costs{font-variant-numeric:tabular-nums;font-size:13px;color:#dbe0eb;overflow-wrap:anywhere}
.controls,.sectionTitle,.facts,.buttons,.target,.renew,.safety,.money b,.duePill,.controls label{display:flex;align-items:center;gap:9px}
.controls{margin-bottom:17px;color:var(--dim);flex-wrap:wrap}
.controls label{margin:0;flex:none}
.costs .controls input,.controls select{margin:0;padding:5px 9px;height:32px;width:auto;max-width:175px}
.controls h3{margin:0;font-size:15px;color:var(--ink)}
svg{width:15px;height:15px;flex-shrink:0}
.moneyTable,.billList{border:1px solid #333946;background:#16191f;border-radius:8px;overflow:hidden}
.money,.bill,.fields{display:grid;gap:12px;align-items:center}
.money{grid-template-columns:1.05fr repeat(4,minmax(0,1fr));padding:12px 16px;text-align:right}
.money>span:first-child{text-align:left}
.money b svg,.near,.later{color:#a5afff}
.money strong{font-size:17px;line-height:1.25;font-weight:600}
.bill{grid-template-columns:minmax(0,1.45fr) minmax(0,1.1fr) minmax(0,1fr) minmax(108px,1fr) 120px;padding:12px 15px}
.bill+.bill,.money+.money{border-top:1px solid #2c313b}
.bill:not(.tableHeader):hover{background:#1f242e}
.header,.tableHeader{background:#22262e;color:var(--dim);padding-block:9px;font-size:12px}
.facts,.sectionTitle,.safety,.foot,small{font-size:12px;color:var(--dim);flex-wrap:wrap}
.facts{gap:14px;margin:12px 0 20px}
.sectionTitle{margin-bottom:10px}
.sectionTitle b{font-size:14px;color:var(--ink)}
.bill small{display:block;margin-top:3px}
.bill b,.money b{color:var(--ink);font-weight:600}
.bill .buttons,.tableHeader span:last-child{justify-content:flex-end;text-align:right;gap:5px}
.positive{color:var(--green)}
.late,.check{color:#ff9088}
.soon{color:#f3c371}
.later{color:var(--dim)}
.duePill{font-size:12px;gap:5px}
.duePill svg{width:14px}
.noBills{text-align:center;display:grid;justify-items:center;gap:12px;color:var(--dim);padding:50px 10px}
.noBills svg{height:28px;width:28px}
.target,.safety{padding:12px 14px;background:#232837;border-radius:7px;color:#c8d1ef;margin-bottom:16px}
.fields{grid-template-columns:repeat(3,minmax(0,1fr));row-gap:0}
form input,form select{display:block;margin-top:5px;width:100%;height:36px;background:#13161d;min-width:0}
.renew{justify-content:center;gap:52px;padding:24px 18px;background:#16181d;border-radius:7px}
.renew label{flex:0 1 210px;margin:0}
.renew strong{display:block;font-size:23px;font-weight:500}
.renew svg{color:var(--blue);width:24px;height:24px}
[role=status]{margin-top:10px}
</style>
