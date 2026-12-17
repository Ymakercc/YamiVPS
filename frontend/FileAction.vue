<script setup lang="ts">
import {computed,ref,watch} from 'vue'
import {X,ArrowRight,FileText} from '@lucide/vue'
import {type Action,type Host,type Listing,type Change,date} from './types'
const p=defineProps<{initial:Action,host:Host,source?:Listing,backup?:Change,reading:boolean,error?:string}>()
const emit=defineEmits<{ask:[v:Action],close:[],reload:[]}>()
const names:Record<string,string>={new:'新建文本文件',edit:'编辑与对比',rename:'重命名文件',upload:'上传文件'}
const editing=p.initial.Action==='edit',showContent=editing||p.initial.Action==='new'
const raw=computed(()=>editing?p.source?.Text||'':'')
const crlf=computed(()=>raw.value.includes('\r\n'))
const original=computed(()=>raw.value.replaceAll('\r\n','\n'))
const mixed=computed(()=>crlf.value&&original.value.split('\n').length!==raw.value.split('\r\n').length||original.value.includes('\r'))
const value=ref(original.value),name=ref(p.initial.Name||''),discard=ref(false)
const mode=ref(p.initial.Action),exclusive=ref(false)
const writing=computed(()=>mode.value==='replace'||mode.value==='rollback')
function choose(action:string){mode.value=action;exclusive.value=false;discard.value=false}
const restoring=computed(()=>mode.value==='rollback')
watch(()=>p.source,()=>choose('edit'))
const changes=computed(()=>{
 const a=original.value.split('\n'),b=value.value.split('\n')
 let start=0,tail=0
 while(start<Math.min(a.length,b.length)&&a[start]===b[start])start++
 while(tail<Math.min(a.length,b.length)-start&&a[a.length-1-tail]===b[b.length-1-tail])tail++
 return {first:start+1,minus:a.length-start-tail,plus:b.length-start-tail}
})
const output=computed(()=>crlf.value?value.value.replaceAll('\n','\r\n'):value.value)
const size=computed(()=>new TextEncoder().encode(output.value).length)
function dismiss(){if(value.value!==original.value&&!discard.value){discard.value=true;return}emit('close')}
function submit(){emit('ask',{...p.initial,Action:mode.value,Name:writing.value?'':name.value,Content:restoring.value?'':output.value,Revision:editing?p.source?.Revision:'',Exclusive:writing.value&&exclusive.value,Ref:restoring.value?p.backup?.ID:''})}
</script>
<template>
<div class="backdrop" @keydown.esc.stop="dismiss"><section class="dialog" :class="{editor:showContent}" role="dialog">
<div class="dialoghead"><span>{{names[initial.Action]}}</span><button class="icon" @click="dismiss"><X/></button></div>
<div class="dialogbody">
<div class="target-card"><FileText/><div class="ellipsis">{{host.Name}} · {{host.Admin}}@{{host.Address}}<small>{{initial.Target}}</small></div></div>
<div class="modes" v-if="editing">
<button :aria-pressed="mode==='edit'" @click="choose('edit')">另存副本</button>
<button :aria-pressed="mode==='replace'" @click="choose('replace')">原地保存</button>
<button v-if="backup" :aria-pressed="restoring" @click="choose('rollback')" :disabled="original!==value" title="有草稿时请先保存或丢弃草稿">恢复备份</button></div>
<template v-if="writing">
<p class="warn" v-if="restoring">恢复到 {{backup?date(backup.At):'上次保存'}} 操作前的版本。将先备份当前文件。</p>
<label class="exclusive"><input type="checkbox" v-model="exclusive">我确认只有此客户端会写入这个文件，文件不依赖硬链接、ACL 或扩展属性。</label>
</template>
<label v-else>{{editing?'副本文件名':'目标文件名'}}<input v-model.trim="name" :placeholder="initial.Action==='upload'?'留空使用原文件名':'请输入文件名'" maxlength="150"></label>
<template v-if="showContent&&!restoring">
<div class="row"><small>UTF-8 · {{crlf?'CRLF':'LF'}} · {{size}} / 65536 字节</small><span class="grow"/><small v-if="editing">首处差异在第 {{changes.first}} 行 · 变更区间 −{{changes.minus}} / +{{changes.plus}} 行</small></div>
<div class="editor-grid"><label v-if="editing">原稿 · 只读<textarea :value="original" readonly spellcheck="false"/></label><label>草稿<textarea v-model="value" spellcheck="false" @input="discard=false"/></label></div>
<p class="warn" v-if="mixed">混合换行格式暂不支持编辑，请下载处理。</p>
<p v-else-if="writing">先备份并回读核验，再替换原件。其他程序可能同时写入时，请另存副本。</p>
<p v-else>保留原件，保存前复核版本。检测到冲突时请取消并重新读取文件。</p>
</template>
<p v-else-if="initial.Action==='upload'">下一步通过 Windows 选择本地文件。最多 1 GiB，传输完成后回读核对摘要。遇到同名文件会停止。</p>
<p v-if="error" class="warn">{{error}}</p>
<button v-if="editing&&!restoring" @click="emit('reload')" :disabled="reading">{{reading?'正在读取…':'验证并重读原稿，保留草稿'}}</button>
<div class="actions"><span v-if="discard" class="warn">草稿尚未保存</span><button @click="dismiss">{{discard?'丢弃草稿':'取消'}}</button><button :disabled="reading||(writing&&!exclusive)||(restoring?(!backup||value!==original):mixed||(!writing&&!name&&initial.Action!=='upload')||size>65536||(editing&&original===value))" class="primary" @click="submit">下一步 <ArrowRight/></button></div>
</div></section></div>
</template>
