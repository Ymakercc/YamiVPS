<script setup lang="ts">
import {computed,ref} from 'vue'
import {X,ArrowRight,FileText} from '@lucide/vue'
import {type Action,type Host,type Listing} from './types'
const p=defineProps<{initial:Action,host:Host,source?:Listing,error?:string}>()
const emit=defineEmits<{ask:[v:Action],close:[],reload:[]}>()
const names:Record<string,string>={new:'新建文本文件',edit:'编辑与对比',rename:'重命名文件',upload:'上传文件'}
const editing=p.initial.Action==='edit',showContent=editing||p.initial.Action==='new'
const raw=editing?p.source?.Text||'':''
const crlf=raw.includes('\r\n')
const original=raw.replaceAll('\r\n','\n')
const mixed=crlf&&original.split('\n').length!==raw.split('\r\n').length||original.includes('\r')
const value=ref(original),name=ref(p.initial.Name||''),discard=ref(false)
const changes=computed(()=>{
 const a=original.split('\n'),b=value.value.split('\n')
 let start=0,tail=0
 while(start<Math.min(a.length,b.length)&&a[start]===b[start])start++
 while(tail<Math.min(a.length,b.length)-start&&a[a.length-1-tail]===b[b.length-1-tail])tail++
 return {first:start+1,minus:a.length-start-tail,plus:b.length-start-tail}
})
const output=computed(()=>crlf?value.value.replaceAll('\n','\r\n'):value.value)
const size=computed(()=>new TextEncoder().encode(output.value).length)
function dismiss(){if(value.value!==original&&!discard.value){discard.value=true;return}emit('close')}
function submit(){emit('ask',{...p.initial,Name:name.value,Content:output.value,Revision:editing?p.source?.Revision:''})}
</script>
<template>
<div class="backdrop" @keydown.esc.stop="dismiss"><section class="dialog" :class="{editor:showContent}" role="dialog">
<div class="dialoghead"><span>{{names[initial.Action]}}</span><button class="icon" @click="dismiss"><X/></button></div>
<div class="dialogbody">
<div class="target-card"><FileText/><div class="ellipsis">{{host.Name}} · {{host.Admin}}@{{host.Address}}<small>{{initial.Target}}</small></div></div>
<label>{{editing?'副本文件名':'目标文件名'}}<input v-model.trim="name" :placeholder="initial.Action==='upload'?'留空使用原文件名':'请输入文件名'" maxlength="150"></label>
<template v-if="showContent">
<div class="row"><small>UTF-8 · {{crlf?'CRLF':'LF'}} · {{size}} / 65536 字节</small><span class="grow"/><small v-if="editing">首处差异在第 {{changes.first}} 行 · 变更区间 −{{changes.minus}} / +{{changes.plus}} 行</small></div>
<div class="editor-grid"><label v-if="editing">原稿 · 只读<textarea :value="original" readonly spellcheck="false"/></label><label>草稿<textarea v-model="value" spellcheck="false" @input="discard=false"/></label></div>
<p class="warn" v-if="mixed">混合换行格式暂不支持编辑，请下载处理。</p>
<p v-else>保留原件，保存前复核版本。检测到冲突时请取消并重新读取文件。</p>
</template>
<p v-else-if="initial.Action==='upload'">下一步通过 Windows 选择本地文件。最多 1 GiB，传输完成后回读核对摘要。遇到同名文件会停止。</p>
<p v-if="error" class="warn">{{error}}</p>
<div class="actions"><span v-if="discard" class="warn">草稿尚未保存</span><button @click="dismiss">{{discard?'丢弃草稿':'取消'}}</button><button :disabled="mixed||(!name&&initial.Action!=='upload')||size>65536||(editing&&original===value)" class="primary" @click="submit">下一步 <ArrowRight/></button></div>
</div></section></div>
</template>
