// Offline WebView layout checks. No production credentials or Wails bindings.
const {chromium}=require('playwright')
const path=require('path'),assert=require('node:assert/strict')
;(async()=>{
const b=await chromium.launch({headless:true,executablePath:process.env.YAMI_CHROME||undefined})
try{
const p=await b.newPage({viewport:{width:1280,height:800}})
const root=path.join(__dirname,'web','dist')
const output=path.join(__dirname,'..','build','m2-previews')
require('node:fs').mkdirSync(output,{recursive:true})
p.setDefaultTimeout(7000)
let errors=[]
p.on('pageerror',e=>errors.push(e.message))
await p.route('**/*',async r=>{const u=new URL(r.request().url());if(u.hostname!=='m1.test')return r.abort();return r.fulfill({path:path.join(root,u.pathname==='/'?'index.html':u.pathname)})})
await p.addInitScript(()=>{
 const now=Date.now()
 const h=(ID,Name,Address,Group,Favorite=false)=>({ID,Name,Address,Port:22,User:'audit',Group,Favorite,Admin:'deploy',ServiceAccess:'demo.service,nginx.service',ContainerAccess:'api-prod',Identity:'SHA256:'+'A'.repeat(43)})
 const hosts=[h('a','CC-4GB','192.0.2.24','生产环境',true),h('b','Tokyo-Dev','192.0.2.62','开发测试'),h('c','Singapore-01','198.51.100.8','生产环境'),h('d','California-Lab','203.0.113.2','开发测试')]
 const Samples=Array.from({length:200},(_,n)=>({At:now-3000*(199-n),CPU:11+5*Math.sin(n*.19)+7*Math.sin(n*.05),Memory:48+4*Math.cos(n*.1),Disk:43+Math.sin(n*.03),Total:4194304,Size:83886080,Up:25000,Down:1293000,Uptime:8300,System:'Linux 6.1.0-amd64'}))
 const state={Locked:true,Current:'a',Hosts:hosts,Tabs:{a:{Token:'gen',Status:'在线',Samples,Until:0},b:{Status:'在线',Token:'genB',Samples,Until:0}},Trust:{a:'demo',b:'demo'},History:[]}
 const rows=[{Name:'projects',Directory:true,Mode:'drwxr-xr-x',Modified:now,Bytes:0},{Name:'README.md',Mode:'-rw-r--r--',Modified:now,Bytes:500}]
 const backend={State:()=>Promise.resolve({...state}),Touch:()=>{},Keys:()=>Promise.resolve([]),Unlock:async()=>{state.Locked=false},Lock:()=>{state.Locked=true},Query:async()=>[' 14:10:08 up 173 days, 14:22, 1 user, load average: 0.05, 0.08, 0.02','','              total        used        free      shared  buff/cache   available','Mem:           3.8Gi       1.8Gi       1.1Gi        24Mi       940Mi       2.0Gi','Swap:          2.0Gi          0B       2.0Gi','','Filesystem     Size  Used Avail Use% Mounted on','/dev/vda1       80G   35G   46G  43% /','','0 loaded units listed.'].join('\n'),Browse:async(id,t,path,file)=>({Path:file?path:'/home/deploy/YamiVPS',Rows:rows,Revision:'a'.repeat(64),Text:'server {\n  listen 8080;\n  server_name app.example.test;\n  location / {\n    return 200;\n  }\n}\n'}),Select:async id=>{state.Current=id}}
 backend.ReviewFiles=(id,t,name)=>backend.Browse(id,t,'/home/deploy/YamiVPS/'+name,!!name)
 window.committed=0;window.queries=0;window.saved=0
 backend.PrepareAction=async(id,t,r)=>({Code:'test',Title:'重启服务',Endpoint:'CC-4GB · 192.0.2.24:22',Account:'deploy',Target:r.Target,Detail:'nginx.service · active · running · enabled。可能影响正在处理的请求，不能自动撤销。',Expires:Date.now()+90000})
 backend.CommitAction=async()=>{window.committed++;return '已回查'}
 backend.CancelAction=async()=>{}
 backend.SaveShortcut=async()=>{window.saved++}
 backend.PreviewExport=async()=> '2026-12-14T13:56:45   INFO   [正文已隐藏]'
 backend.InspectResource=async(id,t,q)=>{
 window.queries++;const hosts=['nginx','postgresql','redis-server','ssh','systemd-resolved','cron','caddy','demo','containerd','docker','systemd-logind','unattended-upgrades']
 const data={units:hosts.map((n,i)=>n+'.service loaded '+(i===6?'failed failed':i===7?'inactive dead':'active running')+' '+n).join('\n'),enabled:hosts.map(n=>n+'.service enabled').join('\n'),service:'Id=nginx.service\nDescription=A high performance web server and a reverse proxy server\nActiveState=active\nSubState=running\nMainPID=12409\nUnitFileState=enabled',containers:['api-prod','front-end','postgres-db','redis-cache','worker-prod','metrics-agent'].map((name,i)=>(i+1).toString().repeat(64)+'|'+name+'|'+['node:22-alpine','nginx:stable','postgres:16','redis:7','worker:stable','exporter:latest'][i]+'|'+(i===4?'exited|Exited (0) 2 hours ago|':'running|Up 3 days (healthy)|127.0.0.1:'+[8000,8080,5432,6379,7901,9100][i])).join('\n'),journal:Array.from({length:34},(_,i)=>'2026-12-14T13:56:'+String(i+10)+'+0800    CC-4GB    '+['systemd[1]: Started Daily system checks.','nginx[12409]: Configuration file syntax is ok.','cron[201]: Session closed.','systemd[1]: Finished Log rotation.'][i%4]).join('\n')}
 return {At:Date.now(),Command:q.Kind==='journal'?'journalctl --no-pager -o short-iso -n 100':'systemctl',Text:data[q.Kind]||'示例输出'}
 }
 window.go={main:{Backend:backend}};window.runtime={EventsOn:()=>{},EventsEmit:()=>{}}
})
await p.goto('http://m1.test/')
const button=(name)=>p.getByRole('button',{name,exact:true}).first()
await p.waitForSelector('.unlock .primary:enabled')
await p.screenshot({path:path.join(output,'m2-lock.png')})
await button('解锁工作区').click()

const snap=async(file)=>{await p.waitForTimeout(120);await p.screenshot({path:path.join(output,'m2-'+file+'.png')})}
await button('服务').click()
await p.locator('.manager .inspector').waitFor()
await snap('service')
await button('重启').click()
await button('Windows Hello 验证').click()
await button('确认重启服务').waitFor()
assert.equal(await p.evaluate(()=>window.committed),0)
await snap('approval')
await button('取消').click()
assert.equal(await p.evaluate(()=>window.committed),0)
await button('Docker').click()
await p.getByText('api-prod',{exact:true}).first().waitFor()
await snap('docker')
await button('日志').click()
await p.locator('.logbody').waitFor()
await snap('logs')
await button('脱敏导出').click()
await p.locator('.export-preview').waitFor()
await button('取消').click()
const count=await p.evaluate(()=>window.queries);await button('保存快捷命令').click()
await button('仅保存').click()
await p.locator('button').filter({hasText:'仅保存'}).waitFor({state:'hidden'})
assert.equal(await p.evaluate(()=>window.queries),count)
assert.equal(await p.evaluate(()=>window.saved),1)
await button('文件').click()
await button('管理目录').click()
await button('验证并读取').click()
await button('README.md').click()
await button('验证并读取').click()
await button('编辑与对比').click()
await p.locator('textarea:not([readonly])').fill('server {\n  listen 8888;\n  server_name app.example.test;\n  location / {\n    return 204;\n  }\n}\n')
await snap('editor')
assert.ok((await p.locator('.editor').textContent()).includes('/home/deploy/YamiVPS/README.md'))
await button('下一步').click()
await p.locator('.shield-layer').waitFor()
await p.locator('.shield-layer').getByRole('button',{name:'取消'}).last().click()
await button('取消').click()
await button('丢弃草稿').click()
await button('服务').click()
for(const [width,height] of [[920,600],[1280,800],[1920,1080]]){
 await p.setViewportSize({width,height})
 await snap('test'+width)
 assert.deepEqual(await p.evaluate(()=>[document.documentElement.scrollWidth,document.querySelector('.manager-head').scrollWidth-document.querySelector('.manager-head').clientWidth]),[width,0])
}
await p.locator('.frame [title="锁定工作区"]').click()
await p.waitForSelector('.lock')
assert.equal(await p.getByText('CC-4GB').count(),0)
assert.deepEqual(errors,[])
console.log('PASS')
}finally{await b.close()}
})().catch(e=>{console.error(e.message.slice(0,700));process.exitCode=1})
