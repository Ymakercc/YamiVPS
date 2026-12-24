import {computed,onBeforeUnmount,onMounted,ref} from 'vue'

export type Copy={Slot:string,Size:number,At:number}
export type Plan={Ticket:string,Op:string,Path:string,Old:string,New:string,Hash:string,Size:number,Until:number,Verify:boolean,Confirm?:boolean}
export const desk=()=>(window as any).go.main.FileDesk
export const reason=(e:unknown)=>String(e).replace(/^Error:\s*/,'')
export const size=(n:number)=>n<1024?n+' B':n<1048576?(n/1024).toFixed(1)+' KiB':(n/1048576).toFixed(1)+' MiB'

// One change at a time: prepare it, let the person look, then apply it once.
export function useChange<T extends Plan>(props:{id:string,token:string,relaxed?:boolean}){
 const args=()=>[props.id,props.token]
 const busy=ref(''),error=ref(''),notice=ref(''),plan=ref<T>(),now=ref(Date.now())
 const left=computed(()=>Math.max(0,Math.ceil(((plan.value?.Until||0)-now.value)/1000)))
 let disposed=false,timer=0
 async function run(label:string,fn:()=>Promise<void>){
  if(disposed||busy.value)return
  error.value='';notice.value='';busy.value=label
  try{await fn()}catch(e){if(!disposed)error.value=reason(e)}
  finally{busy.value=''}
 }
 function show(p:T){now.value=Date.now();plan.value=p}
 function abandon(lost=false){
  if(!plan.value||busy.value)return
  plan.value=undefined
  void run('正在取消',async()=>{await desk().Cancel(...args());if(lost)error.value='窗口已离开前台，请重新核对。'})
 }
 // Call inside run. The plan is used up whatever the result is.
 async function apply(p:T,label:string){
  busy.value=p.Verify?'请在系统窗口中核对并验证，随后'+label:p.Confirm===false?'正在'+label:'请在系统窗口中确认，随后'+label
  try{await desk().Apply(...args(),p.Ticket)}finally{plan.value=undefined}
 }
 // Strict mode ties a review to an unbroken foreground window.
 const blur=()=>{if(!props.relaxed)abandon(true)}
 onMounted(()=>{window.addEventListener('blur',blur);timer=window.setInterval(()=>now.value=Date.now(),500)})
 onBeforeUnmount(()=>{
  disposed=true;clearInterval(timer);window.removeEventListener('blur',blur)
  if(busy.value||plan.value)void desk().Cancel(...args()).catch(()=>{})
 })
 return {args,busy,error,notice,plan,left,run,show,abandon,apply,gone:()=>disposed}
}
