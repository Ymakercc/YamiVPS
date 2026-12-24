// A small form over the text of an uncomplicated site. It only finds and
// replaces single lines. Nginx itself checks the result before it is kept.
export const fields=[
 {key:'server_name',title:'域名',hint:'多个域名用空格分开',pattern:/^[^\s;{}"'#$]+(?: +[^\s;{}"'#$]+)*$/,unit:''},
 {key:'client_max_body_size',title:'上传大小上限',hint:'MiB，留空则使用上级设置',pattern:/^\d{1,5}$/,unit:'m'},
 {key:'keepalive_timeout',title:'连接保持时间',hint:'秒，留空则使用上级设置',pattern:/^\d{1,4}$/,unit:'s'},
 {key:'client_body_timeout',title:'上传超时',hint:'秒，留空则使用上级设置',pattern:/^\d{1,4}$/,unit:'s'}
] as const
export type Key=typeof fields[number]['key']
type Found={line:number,value:string}
type Form={open:number,values:Record<Key,Found>}

const bare=(line:string)=>line.replace(/"[^"]*"|'[^']*'/g,'""').replace(/#.*$/,'')
const unitOf=(key:Key)=>fields.find(f=>f.key===key)!.unit

// Undefined when the file has several sites or a form could mislead.
export function readForm(text:string):Form|undefined{
 const values=Object.fromEntries(fields.map(f=>[f.key,{line:-1,value:''}])) as Record<Key,Found>
 let depth=0,open=-1
 for(const [i,line] of text.split('\n').entries()){
  const code=bare(line)
  if(depth===0&&/^\s*server\s*\{/.test(code)){
   if(open>=0||!/\{\s*$/.test(code))return
   open=i
  }else if(depth===0&&/\bserver\s*(\{|$)/.test(code))return
  const m=depth===1&&open>=0?/^\s*([a-z_]+)\s+([^;{}]+?)\s*;\s*$/.exec(code):null
  const found=m&&values[m[1] as Key]
  if(m&&found){
   const unit=unitOf(m[1] as Key),value=unit?new RegExp('^(\\d+)'+(unit==='s'?'s?':unit)+'$','i').exec(m[2])?.[1]:m[2]
   if(found.line>=0||value===undefined)return
   found.line=i;found.value=value
  }
  depth+=(code.match(/\{/g)?.length??0)-(code.match(/\}/g)?.length??0)
  if(depth<0)return
 }
 return depth===0&&open>=0?{open,values}:undefined
}
export function writeField(text:string,key:Key,value:string){
 const form=readForm(text)
 if(!form)return text
 const lines=text.split('\n'),at=form.values[key].line,end=lines[form.open].endsWith('\r')?'\r':''
 if(!value){if(at>=0)lines.splice(at,1);return lines.join('\n')}
 const line=key+' '+value+unitOf(key)+';'
 if(at>=0)lines[at]=lines[at].replace(new RegExp(key+'\\s+[^;]+;'),()=>line)
 else lines.splice(form.open+1,0,'    '+line+end)
 return lines.join('\n')
}

export const domain=/^(?:\*\.)?[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)+$/
export function template(kind:'proxy'|'static',names:string[],target:string){
 const head='server {\n    listen 80;\n    server_name '+names.join(' ')+';\n'
 if(kind==='static')return head+'    root '+target+';\n    index index.html;\n\n    location / {\n        try_files $uri $uri/ =404;\n    }\n}\n'
 return head+'\n    location / {\n        proxy_pass http://127.0.0.1:'+target+`;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
    }
}
`
}
