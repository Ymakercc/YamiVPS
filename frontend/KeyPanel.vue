<script setup lang="ts">
import {computed,onBeforeUnmount,ref,watch} from 'vue'
import {KeyRound,Copy,ShieldCheck,Plus,RefreshCw,Check,ShieldAlert} from '@lucide/vue'
import {bridge,native,type Host,type Setup,type PublicIdentity} from './types'

const props=defineProps<{setup:Setup,hosts:Host[],modelValue:string,role:string,blocked:string[],waiting:boolean}>()
const emit=defineEmits<{'update:modelValue':[value:string],refresh:[],pending:[value:boolean],added:[key:PublicIdentity]}>()
const generating=ref(false),confirming=ref(false),consent=ref(false),message=ref(''),uncertain=ref(false),copied=ref('')
let alive=true
onBeforeUnmount(()=>{alive=false})
const keyboard=computed(()=>props.setup.Keys||[])
const selected=computed(()=>keyboard.value.find(k=>k.Fingerprint===props.modelValue))
const uses=computed(()=>props.hosts.flatMap(h=>[
  {fp:h.Identity,role:'日常',name:h.Name},{fp:h.FilesKey,role:'文件',name:h.Name},{fp:h.AdminKey,role:'终端',name:h.Name}
]).filter(row=>row.fp&&row.fp===props.modelValue))
const restricted=computed(()=>(props.role==='终端'?'restrict,pty ':'restrict ')+(selected.value?.PublicKey||''))
function choose(fp:string){message.value='';copied.value='';emit('update:modelValue',fp)}
function prompt(){message.value='';consent.value=false;confirming.value=true}
function cancel(){if(!generating.value){consent.value=false;confirming.value=false}}
watch(()=>props.setup,()=>{uncertain.value=false;copied.value='';message.value='';cancel()})
async function generate(){
 if(!consent.value||!confirming.value||generating.value||props.waiting||uncertain.value||!props.setup.Agent)return
 generating.value=true;emit('pending',true);message.value=''
 try{
  const key:PublicIdentity=await bridge().GenerateIdentity()
  if(!alive)return
  choose(key.Fingerprint);emit('added',key)
  message.value='公钥已在 Agent 回读。下一步请在服务器登记，取消向导也会保留这把密钥。'
 }catch(e){
  if(!alive)return
  message.value=String(e);uncertain.value=message.value.includes('无法确认密钥')
 }finally{
  if(alive){generating.value=false;emit('pending',false);cancel()}
 }
}
async function copy(value:string,title:string){
 try{
  const ok=await native().ClipboardSetText(value)
  if(!ok)throw Error()
  copied.value=title
 }catch{message.value='剪贴板不可用，请选中公钥后手动复制。'}
}
</script>
<template>
<div class="keyPanel">
 <div v-if="!confirming" class="keyBar">
  <label class="grow">{{role||'系统'}}公钥
   <select :value="modelValue" :aria-label="(role||'系统')+'公钥'" :disabled="waiting||!setup.Agent" @change="choose(($event.target as HTMLSelectElement).value)">
    <option value="">{{keyboard.length?'请选择已加载的公钥':'暂无可用公钥'}}</option>
    <option v-if="modelValue&&!selected" :value="modelValue" disabled>未加载 · {{modelValue}}</option>
    <option v-for="k in keyboard" :key="k.Fingerprint" :value="k.Fingerprint" :disabled="blocked.includes(k.Fingerprint)">
     {{k.Algorithm.replace('ssh-','').toUpperCase()}} · {{k.Fingerprint.slice(7,19)}}…{{k.Fingerprint.slice(-8)}}{{blocked.includes(k.Fingerprint)?' · 其他身份已用':''}}
    </option>
   </select>
  </label>
  <button type="button" class="line" :disabled="waiting||!setup.Agent||uncertain" @click="prompt"><Plus/>生成密钥</button>
  <button type="button" class="line" :disabled="waiting" @click="emit('refresh')" title="重新检测公钥" aria-label="重新检测公钥"><RefreshCw/></button>
 </div>
 <section v-if="confirming" class="consentBox">
  <strong><ShieldCheck/> 将新建一把 ED25519 密钥</strong>
  <p>验证后，私钥在内存中生成并交给当前 Windows 账户的 SSH Agent。同一账户下的其他程序也可能调用它。</p>
  <p>应用不导出私钥，也不生成私钥备份。换机或丢失密钥后，需用其他管理入口重新登记公钥。此操作不修改服务器。</p>
  <label class="ack"><input type="checkbox" v-model="consent" :disabled="generating">我已保留其他登录方式，了解密钥无法从应用恢复</label>
  <div class="actions"><button type="button" :disabled="generating" @click="cancel">暂不生成</button>
   <button type="button" class="primary" :disabled="!consent||generating" @click="generate"><KeyRound/>{{generating?'等待 Windows Hello…':'验证并生成'}}</button>
  </div>
 </section>
 <div role="status" v-if="message" class="setupNote">{{message}}</div>
 <template v-if="!confirming">
  <p class="caution" v-if="!setup.Agent">{{setup.Detail}}</p>
  <div v-if="modelValue" class="keyInfo">
   <div class="monoID">{{modelValue}}</div>
   <p class="caution" v-if="!selected"><ShieldAlert/> Agent 中没有此密钥，请重新加载或选择其他公钥。</p>
   <p v-if="uses.length" class="keyRefs">本机引用 · {{uses.map(v=>v.name+'（'+v.role+'）').join('、')}}</p>
   <p v-else class="keyRefs">当前工作区暂无引用。其他应用或主机仍可能使用这把密钥。</p>
   <template v-if="selected">
    <code class="publicLine">{{selected.PublicKey}}</code>
    <div class="row keyCopy">
     <button class="line" type="button" @click="copy(selected.PublicKey,'公钥')"><Copy/>复制公钥</button>
     <button v-if="role" class="line" type="button" @click="copy(restricted,'受限公钥行')"><ShieldCheck/>复制受限公钥行</button>
     <small v-if="copied" role="status"><Check/>已复制{{copied}}</small>
    </div>
    <small v-if="role" class="keyRefs">受限行使用 {{role==='终端'?'restrict,pty':'restrict'}}。请由管理员核实 OpenSSH 支持情况，仍须单独配置文件权限。</small>
   </template>
  </div>
 </template>
</div>
</template>
