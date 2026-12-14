// Offline WebView layout checks. No production credentials or Wails bindings.
const {chromium}=require('playwright')
const path=require('path'),assert=require('node:assert/strict')
;(async()=>{
const b=await chromium.launch({headless:true,executablePath:process.env.YAMI_CHROME||undefined})
try{
// Emulate display scaling without changing the desktop. Respect the host's minimum logical size.
const scale=Number(process.env.YAMI_SCALE||1)
assert.ok([1,1.25,1.5].includes(scale))
const viewport={width:Math.max(920,Math.round(1280/scale)),height:Math.max(600,Math.round(800/scale))}
const p=await b.newPage({viewport,deviceScaleFactor:scale})
const root=path.join(__dirname,'web','dist')
const output=path.join(__dirname,'..','build',process.env.YAMI_SCALE?'m31-dpi/'+scale:'m31-previews')
require('node:fs').mkdirSync(output,{recursive:true})
p.setDefaultTimeout(7000)
let errors=[]
p.on('pageerror',e=>errors.push(e.message))
await p.route('**/*',async r=>{const u=new URL(r.request().url());if(u.hostname!=='m1.test')return r.abort();return r.fulfill({path:path.join(root,u.pathname==='/'?'index.html':u.pathname)})})
await p.addInitScript(()=>{
 const now=Date.now()
 const h=(ID,Name,Address,Group,Favorite=false)=>({ID,Name,Address,Port:22,SOCKS:false,ProxyPort:0,User:'audit',Group,Favorite,Admin:'deploy',ServiceAccess:'demo.service,nginx.service',ContainerAccess:'api-prod',Identity:'SHA256:'+'A'.repeat(43)})
 const hosts=[h('a','CC-4GB','192.0.2.24','生产环境',true),h('b','Tokyo-Dev','192.0.2.62','开发测试'),h('c','Singapore-01','198.51.100.8','生产环境'),h('d','California-Lab','203.0.113.2','开发测试')]
 const Samples=Array.from({length:200},(_,n)=>({At:now-3000*(199-n),CPU:11+5*Math.sin(n*.19)+7*Math.sin(n*.05),Memory:48+4*Math.cos(n*.1),Disk:43+Math.sin(n*.03),Total:4194304,Size:83886080,Up:25000,Down:1293000,Uptime:8300,System:'Linux 6.1.0-amd64'}))
 const state={Transfers:[{ID:'pause',Host:'a',Upload:true,Name:'archive.tar.gz',Size:156024832,At:Date.now()-62000},{ID:'second',Host:'a',Upload:false,Name:'access.log',Size:10485760,At:Date.now()-510000}],Changes:[{Host:'a',ID:'backup',At:Date.now()-320000,Target:'/home/deploy/YamiVPS/README.md',BackupHash:'test',WrittenRevision:'a'.repeat(64),Status:'已核实'}],Locked:true,Current:'a',Hosts:hosts,Tabs:{a:{Token:'gen',Status:'在线',Samples,Until:0},b:{Status:'在线',Token:'genB',Samples,Until:0}},Trust:{a:'demo',b:'demo'},History:[]}
 const rows=[{Name:'projects',Directory:true,Mode:'drwxr-xr-x',Modified:now,Bytes:0},{Name:'README.md',Mode:'-rw-r--r--',Modified:now,Bytes:500}]
 const backend={State:()=>Promise.resolve({...state}),Touch:()=>{},Keys:()=>Promise.resolve([]),Unlock:async()=>{state.Locked=false},Lock:()=>{state.Locked=true},Query:async()=>[' 14:10:08 up 173 days, 14:22, 1 user, load average: 0.05, 0.08, 0.02','','              total        used        free      shared  buff/cache   available','Mem:           3.8Gi       1.8Gi       1.1Gi        24Mi       940Mi       2.0Gi','Swap:          2.0Gi          0B       2.0Gi','','Filesystem     Size  Used Avail Use% Mounted on','/dev/vda1       80G   35G   46G  43% /','','0 loaded units listed.'].join('\n'),Browse:async(id,t,path,file)=>({Path:file?path:'/home/deploy/YamiVPS',Rows:rows,Revision:'a'.repeat(64),Text:'server {\n  listen 8080;\n  server_name app.example.test;\n  location / {\n    return 200;\n  }\n}\n'}),Select:async id=>{state.Current=id}}
 backend.ReviewFiles=(id,t,name)=>backend.Browse(id,t,'/home/deploy/YamiVPS/'+name,!!name)
 window.sent=[];window.ready={}
 backend.SavePreferences=async v=>state.Settings=v
 backend.Backups=async()=>[{ID:'M2.1',At:now-800000},{ID:'b06e1161',At:now-4000}]
 backend.OpenTerminal=async()=>{state.Tabs.a.Until=Date.now()+600000;return 'p1'}
 backend.SplitTerminal=async()=> 'p2'
 backend.EndTerminal=async(id,n)=>{if(n==='p1')state.Tabs.a.Until=0}
 backend.ReadTerminal=async(id,n)=>{
  if(window.ready[n])return ''
  window.ready[n]=true
  return btoa(n==='p1'?'deploy@cc-4gb:~$ uptime\r\n 14:10:08 up 173 days, load average: 0.05, 0.08, 0.02\r\ndeploy@cc-4gb:~$ ':'deploy@cc-4gb:~$ df -h /\r\nFilesystem      Size  Used Avail Use% Mounted on\r\n/dev/vda1        80G   35G   46G  43% /\r\ndeploy@cc-4gb:~$ ')
 }
 backend.Resize=()=>{}
 backend.Send=async(id,n,s)=>window.sent.push([n,s])
 backend.Preflight=async h=>{
  window.route=h
  return {Route:'SOCKS5 · 127.0.0.1:'+h.ProxyPort,Endpoint:h.Address+' · '+h.Port,Fingerprint:'SHA256:'+'A'.repeat(43),Checks:[
   ['OpenSSH','系统客户端可用',true],['网络路径','已收到 SSH 主机公钥',true],
   ['主机指纹','尚未信任，请从独立渠道核对',false],['SSH Agent','系统密钥代理不可用，请检查服务状态',false],
   ['日常账号','格式有效，尚未验证远端权限',true],['日常密钥','请指定公钥指纹',false],
   ['档案格式','请核对日常账户及其公钥指纹',false]
  ].map(([Label,Detail,OK])=>({Label,Detail,OK}))}
 }
 window.committed=0;window.queries=0;window.saved=0
 backend.PrepareAction=async(id,t,r)=>r.Action==='rollback'?{Code:'test',Title:'恢复备份',Target:r.Target,Account:'deploy',CurrentText:'server {\n  listen 8080;\n}',BackupText:'server {\n  listen 8081;\n}',Detail:'替换前保留独立备份。其他程序写入时请取消并另存。',Expires:Date.now()+90000}:({Code:'test',Title:'重启服务',Endpoint:'CC-4GB · 192.0.2.24:22',Account:'deploy',Target:r.Target,Detail:'nginx.service · active · running · enabled。可能影响正在处理的请求，不能自动撤销。',Expires:Date.now()+90000})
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
await p.screenshot({path:path.join(output,'m31-lock.png')})
await button('解锁工作区').click()

const snap=async(file)=>{await p.waitForTimeout(120);await p.screenshot({path:path.join(output,'m31-'+file+'.png')})}
await snap('overview')
assert.equal(await p.evaluate(()=>window.devicePixelRatio),scale)
const expand=p.getByTitle('展开服务器栏',{exact:true})
assert.equal(await expand.count(),viewport.width<1000?1:0)
if(viewport.width<1000)await expand.click()
await p.locator('.sidehead .primary').click()
const route=p.getByLabel('网络路径',{exact:true})
const proxyPort=p.getByLabel('代理端口',{exact:true})
await p.getByPlaceholder('例如 东京开发机').fill('东京开发机')
await p.getByPlaceholder('server.example.com').fill('edge.example.test')
await p.getByPlaceholder('普通 Linux 用户，不允许 root').fill('audit')
assert.equal(await route.locator('option:checked').innerText(),'直连')
await route.selectOption({label:'本机 SOCKS5'})
assert.equal(await proxyPort.inputValue(),'10808')
await snap('route')
await button('连接前检查').click()
await button('返回编辑').waitFor()
await snap('check')
assert.equal(await p.evaluate(()=>window.route.SOCKS&&window.route.ProxyPort===10808&&window.route.Address==='edge.example.test'),true)
assert.equal(await p.locator('.reportLine .amber').count(),4)
await button('返回编辑').click()
assert.equal(await proxyPort.inputValue(),'10808')
await route.selectOption({label:'直连'})
assert.equal(await proxyPort.count(),0)
await button('取消').click()
const grip=p.getByRole('separator',{name:'调整服务器栏宽度'})
const box=await grip.boundingBox()
assert.ok(box&&box.x>0&&box.x<viewport.width)
await grip.press('ArrowRight')
await p.waitForTimeout(160)
assert.equal(await grip.getAttribute('aria-valuenow'),'252')
await p.getByTitle('设置',{exact:true}).click()
await snap('preferences')
await button('备份与恢复').click()
await button('选择恢复').click()
await snap('backup')
await button('取消').click()
await button('偏好设置').click()
await button('恢复默认').click()
await button('保存设置').click()
await button('临时授权').click()
await button('验证并打开终端').click()
await button('分屏').click()
await button('验证并分屏').click()
await p.locator('.pty').nth(1).waitFor()
await p.waitForTimeout(1350)
await snap('split')
for(const [i,c] of [[0,'a'],[1,'b']]){
 await p.locator('.pty').nth(i).click()
 await p.keyboard.type(c)
}
await p.waitForTimeout(100)
assert.deepEqual(await p.evaluate(()=>window.sent.filter(x=>['a','b'].includes(x[1]))),[['p1','a'],['p2','b']])
await button('关闭右侧').click()
await p.getByRole('button',{name:/结束管理/}).click()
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
await button('传输任务 (2)').click()
await snap('transfers')
await button('移除记录').click()
await button('确认移除记录').waitFor()
await button('取消').click()
await button('续传').click()
await p.locator('.shield-layer').getByRole('button',{name:'取消'}).last().click()
await button('管理目录').click()
await button('验证并读取').click()
await button('README.md').click()
await button('验证并读取').click()
await button('编辑与对比').click()
assert.equal(await button('另存副本').getAttribute('aria-pressed'),'true')
await button('恢复备份').click()
assert.ok(await button('下一步').isDisabled())
await p.locator('.exclusive input').check()
assert.ok(await button('下一步').isEnabled())
await button('下一步').click()
await button('Windows Hello 验证').click()
await button('确认恢复备份').waitFor()
await snap('rollback')
await p.locator('.shield-layer').getByRole('button',{name:'取消'}).last().click()
await button('另存副本').click()
await p.locator('textarea:not([readonly])').fill('server {\n  listen 8888;\n  server_name app.example.test;\n  location / {\n    return 204;\n  }\n}\n')
await snap('copy')
await button('原地保存').click()
assert.ok(await button('下一步').isDisabled())
await p.locator('.exclusive input').check()
await snap('editor')
await button('验证并重读原稿，保留草稿').click()
await p.getByText('已读取最新原稿，草稿已保留。请重新检查差异。').waitFor()
assert.ok((await p.locator('textarea:not([readonly])').inputValue()).includes('8888'))
assert.equal(await button('另存副本').getAttribute('aria-pressed'),'true')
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
