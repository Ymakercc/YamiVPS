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
const root=path.join(__dirname,'..','frontend','dist')
const output=path.join(__dirname,'..','build',process.env.YAMI_SCALE?'m65-dpi/'+scale:'m65-previews')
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
 const state={Transfers:[{ID:'pause',Host:'a',Upload:true,Name:'archive.tar.gz',Size:156024832,At:Date.now()-62000},{ID:'second',Host:'a',Upload:false,Name:'access.log',Size:10485760,At:Date.now()-510000}],Changes:[{Host:'a',ID:'backup',At:Date.now()-320000,Target:'/home/deploy/YamiVPS/README.md',BackupHash:'test',WrittenRevision:'a'.repeat(64),Status:'已核实'}],Locked:true,Current:'a',Hosts:hosts,Tabs:{a:{Token:'gen',Status:'在线',Samples,Until:0},b:{Status:'在线',Token:'genB',Samples,Until:0}},Trust:{a:'demo',b:'demo'},History:[{At:now,Target:"a",Action:"临时管理",Result:"已撤销"},{At:now-10000,Target:"",Action:"解锁",Result:"通过"}]}
 const rows=[{Name:'projects',Directory:true,Mode:'drwxr-xr-x',Modified:now,Bytes:0},{Name:'README.md',Mode:'-rw-r--r--',Modified:now,Bytes:500}]
 const backend={State:()=>Promise.resolve({...state}),Touch:()=>{},Keys:()=>Promise.resolve([]),Unlock:async()=>{state.Locked=false},Lock:()=>{state.Locked=true},Query:async()=>[' 14:10:08 up 173 days, 14:22, 1 user, load average: 0.05, 0.08, 0.02','','              total        used        free      shared  buff/cache   available','Mem:           3.8Gi       1.8Gi       1.1Gi        24Mi       940Mi       2.0Gi','Swap:          2.0Gi          0B       2.0Gi','','Filesystem     Size  Used Avail Use% Mounted on','/dev/vda1       80G   35G   46G  43% /','','0 loaded units listed.'].join('\n'),Browse:async(id,t,path,file)=>({Path:file?path:'/home/deploy/YamiVPS',Rows:rows,Revision:'a'.repeat(64),Text:'server {\n  listen 8080;\n  server_name app.example.test;\n  location / {\n    return 200;\n  }\n}\n'}),Select:async id=>{state.Current=id}}
 backend.ReviewFiles=(id,t,name)=>backend.Browse(id,t,'/home/deploy/YamiVPS/'+name,!!name)
 window.sent=[];window.ready={}
 backend.SavePreferences=async v=>state.Settings=v
 backend.StaleTransfers=async()=>window.forgotten?[]:[{ID:'aabbccdd',Profile:'归档主机',At:now-60000,Upload:false,Revision:'stale1'}]
 backend.ForgetStaleTransfer=async(id,revision)=>{window.forgotten=[id,revision]}
 backend.HasM6=async()=>true
 backend.CancelM6=async()=>{}
 backend.PreviewM6=async()=>({Ticket:'local',Bills:2,Hosts:3,Commands:5})
 backend.ImportM6=async(ticket,bills)=>{window.imported=[ticket,bills]}
 backend.Backups=async()=>[{ID:'M2.1',At:now-800000},{ID:'b06e1161',At:now-4000,Invalid:false},{ID:'fe012e11',At:now-2000,Invalid:true}]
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
 window.memCalls=0
 window.memoryScenario='full'
 let originalTabs
 window.archiveMode=offline=>{
  if(offline){originalTabs=state.Tabs;state.Tabs={}}
  else state.Tabs=originalTabs
 }
 backend.ArchiveUnknown=async id=>{
  window.archiveAttempts=(window.archiveAttempts||0)+1
  if(window.archiveAttempts===1)throw new Error('cancelled')
  state.Changes=state.Changes.filter(r=>r.ID!==id)
 }
 window.addUnknown=()=>{state.Changes=[{ID:'unknown',Host:'gone',Action:'模拟操作',Status:'结果未知',Target:'demo.service',At:now},...state.Changes]}
 window.legacyAdmin=admin=>{state.Hosts=state.Hosts.map(h=>h.ID==='a'?{...h,Admin:admin}:h)}
 window.setOnline=v=>{state.Tabs={...state.Tabs,a:{...state.Tabs.a,Status:v?'在线':'等待重连'}}}
 backend.MemoryHealth=async (id,token)=>{
  window.memCalls++
  if(id!=='a'||token!=='gen')throw Error('诊断目标不符')
  const x={At:Date.now(),Total:4194304,Available:2228224,SwapTotal:1048576,SwapFree:128,Seconds:2.01,InKiB:0,OutKiB:0,Some:[0,0,0],Full:[0,0,0],OOM:0,OOMDelta:0,JournalLines:0,Kills:null,Scanned:183,Skipped:1,Capped:false,
   Owners:[['worker',4,411648],['node',3,307200],['postgres',6,157496],['web-server',1,74440],['docker',1,46688],['python3',3,27528]].map(([Name,Count,KiB])=>({Name,Count,KiB}))}
  switch(window.memoryScenario){
   case 'partial':return {...x,Some:null,Full:null,Owners:null,InKiB:-1,OutKiB:-1,OOM:-1,OOMDelta:-1,Scanned:0}
   case 'none':return {...x,SwapTotal:0,SwapFree:0,Owners:null,Skipped:0}
   case 'pressure':return {...x,SwapFree:40960,Some:[9.62,5.23,1.2],Full:[4.45,1.72,0.42],InKiB:384,OutKiB:8192,JournalLines:2000,OOM:2,Kills:[Date.now()-3600000]}
   case 'oom':return {...x,OOM:5,OOMDelta:1,JournalLines:1500,Kills:[Date.now()]}
   case 'error':throw Error('模拟超时')
   case 'delayed':await new Promise(resolve=>window.finishMemory=resolve);break
  }
  return x
 }
 const mockKey=c=>({Fingerprint:'SHA256:'+c.repeat(43),PublicKey:'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI'+c.repeat(43),Algorithm:'ssh-ed25519'})
 const keyring=[mockKey('A'),mockKey('B')]
 window.generated=0;window.hostSaved=0
 backend.LocalSetup=async()=>window.noAgent?{Agent:false,OpenSSH:true,Keys:[],Detail:'SSH Agent 已禁用。请联系设备管理员。'}:{Agent:true,OpenSSH:true,Keys:keyring.slice(),Detail:'已连接系统密钥代理'}
 backend.GenerateIdentity=async()=>{
  window.generated++
  if(window.cancelConsent)throw Error('验证已取消')
  const key=mockKey('C')
  keyring.push(key);return key
 }
 backend.Save=async h=>{
  window.hostSaved++;window.lastHost={...h}
  if(!state.Hosts.length)state.Hosts=[{...h,ID:'new'}]
  return 'new'
 }
 window.loginAttempts=0
 backend.Inspect=async id=>id==='new'?'SHA256:'+'F'.repeat(43):''
 backend.Trust=backend.Connect=async()=>{window.loginAttempts++;throw Error('意外的登录请求')}
 backend.Preflight=async h=>{
  if(h.Identity){
   window.route=h
   return {Route:'直连',Ready:!window.conflict,Conflict:!!window.conflict,Endpoint:h.Address+' · '+h.Port,Fingerprint:'SHA256:'+'F'.repeat(43),Checks:[
    ['OpenSSH','系统客户端可用',true],['网络路径','已收到 SSH 主机公钥',true],
    ['主机指纹',window.conflict?'与同一地址已有记录冲突，停止连接':'尚未信任，请从独立渠道核对',false],
    ['SSH Agent','可用公钥 3 把',true],['日常账号','格式有效，尚未验证远端权限',true],['日常密钥','已找到指定公钥',true]
   ].map(([Label,Detail,OK])=>({Label,Detail,OK}))}
  }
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
 backend.DesktopState=backend.State
 window.histReads=[];window.histActions=[];window.keepDays=7
 backend.PerformanceHistory=async(id,hours,focus)=>{
  window.histReads.push([id,hours,focus])
  const To=focus||now,From=To-hours*3600000,dt=(To-From)/400
  const Points=Array.from({length:400},(_,i)=>{
   const cpu=26+6*Math.sin(i*.14)+8*Math.sin(i*.031)+3*Math.cos(i*.6)+31*Math.exp(-Math.pow((i-251)/11,2))
   const Mean=[cpu,45+3*Math.cos(i*.04),52+i*.01,124000,550000]
   return {From:From+i*dt,To:From+(i+1)*dt,Mean,Peak:[i===251?89:cpu+7,...Mean.slice(1)]}
  }).filter((p,i)=>i<100||i>=118&&i<317||i>=323)
  return {Revision:'r-'+id,Days:window.keepDays,From,To,Online:376*dt,Lost:6*dt,Step:hours===1?3000:hours===24?60000:hours===168?900000:3600000,
   Coverage:95.5,Availability:100*376/382,Peaks:[89,48,56,124000,550000],PeakTimes:[From+251*dt,From,To-dt,From,From],
   Points,Gaps:[{From:From+100*dt,To:From+118*dt,State:'工作区锁定'},{From:From+317*dt,To:From+323*dt,State:'连接丢失',Recovered:true}],
   Marks:[{At:From+317*dt,Rule:'link'},{At:From+251*dt,Rule:'cpu'}],Problem:'',
   Forecast:focus?null:{Days:5,From:To-5*86400000,To:To-86400000,Remaining:16*1048576,Daily:2*1048576,DaysLeft:8}}
 }
 backend.ChangeHistory=async(...args)=>{window.histActions.push(args);window.keepDays=args[3]}
 window.inspections=[];window.holdScan=false
 const inspectionRows=[
 ['日常密钥','符合本项','代理认证成功 · 当前档案库共绑定 1 次','各主机和身份宜使用独立密钥。','未变化'],
 ['登记时长','需关注','本机连续登记 186 天 · 非密钥生成时间','满 180 天建议复核用途及备用登录方式。','依据变化'],
 ['SSH 策略','无法核实','配置含条件、外部引用或读取未完成','核对实际启动参数、条件配置及替代认证方式。','证据减少'],
 ['失败登录','需关注','近 24 小时 · 可见 206 条中有 3 条认证失败','可见记录不代表完整日志。失败事件不等于入侵。','依据变化'],
 ['系统更新','需关注','可升级 7 项 · 安全来源线索 2 项','依据已有 APT 索引及来源标签，请核对发行版公告。','依据变化'],
 ['高权限账户','无法核实','UID 0 账户 1 个 · sudo / wheel 成员条目 0 条','仅本地记录，未覆盖目录服务、主组与实际授权。','未变化'],
 ['防火墙','无法核实','UFW 活动 · nftables 未活动 · firewalld 不可用','仅服务状态，需另查实际过滤规则及云端策略。','未变化']
 ].map(([Title,Status,Detail,Advice,Change])=>({Title,Status,Detail,Advice,Change,Previous:Title==='失败登录'?'近 24 小时 · 可见 188 条中有 1 条认证失败':''}))
 const summary=inspectionRows.map(r=>r.Title+' · '+r.Status).join('\n')
 const scan={At:now,Rows:inspectionRows,ComparedTo:now-86400000,Redacted:summary}
 let baseline={...scan,At:now-86400000,ComparedTo:0}
 backend.PreviewInspection=async()=>({Nonce:'once',Saved:baseline})
 backend.RunInspection=async(...args)=>{window.inspections.push(args);if(window.holdScan)await new Promise(r=>window.lateScan=r);return scan}
 backend.RetainInspection=async(...args)=>{window.inspections.push(args);baseline=args[3]?scan:null}
 backend.CancelInspection=async()=>{window.cancelled=true}
 window.billsChanged=[]
 window.billReads=0
 const billingDate=d=>new Date(Date.UTC(2026,11,15+d)).toISOString().slice(0,10)
 const bills=[
 ['b','Pacific Compute','东京','USD','12.00',1,-2],
 ['a','Northstar Cloud','洛杉矶','USD','30.00',3,3],
 ['c','Meridian','新加坡','CNY','50.00',1,7],
 ['e','Northstar Cloud','法兰克福','USD','120.00',12,15]
 ].map(([ID,Provider,Region,Currency,Amount,Months,Days])=>({ID,Provider,Region,Currency,Amount,Months,Days,Due:billingDate(Days),Zone:'Asia/Shanghai',Route:'',Purchase:'',Next:ID==='a'?'2027-03-18':'2027-01-13'}))
 backend.Billing=async(month,provider,code)=>{
  window.billReads++
  const filtered=bills.filter(r=>(!provider||r.Provider===provider)&&(!code||r.Currency===code))
  return {Digits:{USD:2,CNY:2,JPY:0,KWD:3},Providers:['Northstar Cloud','Pacific Compute','Meridian'],Available:['d','f'],Summary:{},Revisions:Object.fromEntries(state.Hosts.map(h=>[h.ID,h.ID+'-rev'])),Bills:filtered,Missing:0,Free:0,PendingReview:0,
   Totals:[{Currency:'CNY',Monthly:'50.00',Annual:'600.00',Due:'50.00',Overdue:'0.00',Count:1},{Currency:'USD',Monthly:provider?'20.00':'32.00',Annual:provider?'240.00':'384.00',Due:'150.00',Overdue:provider?'0.00':'12.00',Count:provider?2:3}].filter(t=>filtered.some(r=>r.Currency===t.Currency))}
 }
 backend.SaveBill=async(id,rev,raw)=>window.billsChanged.push(['save',id,rev,JSON.parse(raw).Due])
 backend.RenewBill=async(id,rev,date)=>window.billsChanged.push(['renew',id,rev,date])
 backend.PreviewRestore=async()=>({Revision:'r',IncludesBills:false,Current:4,Incoming:0})
 backend.DismissDue=async()=>{}
 window.eventActions=[]
 const entries=[
  ['a','disk',3,'根分区 96.2% · ≥85% 持续 120 秒 · ≥95% 持续 60 秒为严重',90],
  ['c','cpu',2,'93.00% · ≥90% 持续 180 秒',225],
  ['a','swap',1,'已用 100% · ≥90% 仅提示余量',360]
 ].map(([Host,Rule,Level,Evidence,Seconds],n)=>({Host,Rule,Level,Evidence,Seconds,ID:'inc'+n,Count:9,State:'持续中',Action:n?'触发':'升级',Changed:now-20000,Last:now-3000,First:now-47000,Ack:false,Muted:0}))
 backend.AlertPanel=async(id,page,history)=>{
  const Entries=entries.filter(e=>!id||e.Host===id)
  return {Isolated:window.blockedHost?[window.blockedHost]:null,Active:3,Total:Entries.length,Entries,Connection:1,Plan:{SSH:false},Rules:{cpu:{High:90,Low:80,Hold:180,Clear:120},disk:{High:85,Low:80,Hold:120,Clear:120,Severe:95,Lower:90,Urgent:60}},Revision:'r1',Unknown:['pressure||换页或 PSI 证据缺失']}
 }
 backend.AlertAction=async(host,id,a,s)=>{window.eventActions.push([host,id,a]);entries.find(e=>e.ID===id).Ack=true}
 backend.SaveRule=async(id,k)=>window.eventActions.push([id,k,'rule'])
 backend.SetWatch=async(id,rev,n,plan)=>window.eventActions.push([id,n,plan.Services[0]])
 window.fleetCalls=0
 window.probes=[]
 backend.MeasureSSH=async (id,g)=>window.probes.push([id,g])
 backend.ConnectExtended=async ()=>{window.loginAttempts++;throw Error('unexpected extended stream')}
 backend.EnterFleet=async (id,token)=>{
  if(state.Current!==id||state.Tabs[id].Token!==token)throw Error('stale foreground')
  state.Current=''
 }
 backend.FleetSnapshot=async()=>{
  window.fleetCalls++
  return {At:now,Current:state.Current,Locked:state.Locked,Rows:state.Hosts.map((h,i)=>{
   const active=state.Tabs[h.ID],fresh=active?.Status==='在线'
   return {ID:h.ID,Occupied:!!active,Extended:fresh,Connection:i+1,Status:active?.Status||'未连接',Fresh:fresh,At:active?now-(fresh?2300:16000):0,
    DiskAt:now-10000,CPU:fresh?[32,17.8,93,12][i]??3:-1,Memory:fresh?[68,46,72,21][i]??12:-1,Disk:fresh?[42,37,64,47][i]??10:-1,
    Up:fresh?147456*(i+1):-1,Down:fresh?1353952*(i+1):-1,Swap:fresh?{Used:i?104:1024,Total:1024}:null,
    MeasuredAt:fresh?now-6000:0,Latency:128+i*11,NextProbe:0}
  })}
 }
 window.fleetMode=mode=>{
  state.Hosts=hosts.slice()
  for(const k of Object.keys(state.Tabs))if(!['a','b'].includes(k))delete state.Tabs[k]
  if(mode==='base'){state.Trust.d='trusted';return}
  state.Hosts.push(h('e','Frankfurt-02','192.0.2.33','生产环境'),h('f','Tokyo-Dev','192.0.2.88','开发测试'))
  for(const id of ['c','d','e'])state.Tabs[id]={Token:'g'+id,Status:id==='e'?'等待重连':'在线',Until:0}
  if(mode==='large')for(let i=6;i<200;i++)state.Hosts.push(h('x'+i,'上海开发环境与测试服务器'.repeat(3)+i,'192.0.2.'+i,'长分组名'.repeat(10)))
 }
 window.firstRun=()=>{state.Hosts=[];state.Tabs={};state.Current='';state.Trust={};keyring.splice(0)}
 window.go={main:{Backend:backend}};window.runtime={EventsOn:()=>{},EventsEmit:()=>{},ClipboardSetText:async value=>{window.lastPublic=value;return true}}
})
await p.goto('http://m1.test/')
const button=(name)=>p.getByRole('button',{name,exact:true}).first()
await p.waitForSelector('.unlock .primary:enabled')
await p.screenshot({path:path.join(output,'m65-lock.png')})
const currentBuild=process.env.VITE_YAMI_M73==='1'
const version=currentBuild?'1.0 RC1':'M6.5.1'
assert.ok((await p.locator('.lock small').innerText()).includes(version+' 本机测试版'))
await p.evaluate(()=>{
 const api=window.go.main.Backend
 window.normalUnlock=api.Unlock
 api.Unlock=async()=>{throw Error('验证已取消或不可用，权限保持不变')}
})
await button('解锁工作区').click()
await p.getByText('验证已取消或不可用，工作区仍已锁定。',{exact:true}).waitFor()
await p.locator('.unlock summary').click()
const help=await p.locator('.unlock details').innerText()
assert.ok(help.includes('设置 → 备份与恢复')&&!help.includes('M6.5 指南'))
assert.equal(help.includes('Workspace、History 和 Backups'),currentBuild)
assert.equal(help.includes('%LOCALAPPDATA%\\YamiVPS\\Stable'),currentBuild)
assert.ok(await p.locator('.lock').evaluate(el=>{
 const details=el.querySelector('details').getBoundingClientRect()
 const footer=el.querySelector('small').getBoundingClientRect()
 return details.bottom<=footer.top && el.scrollWidth<=el.clientWidth && footer.bottom<=innerHeight
}))
await p.screenshot({path:path.join(output,'rc-recovery.png')})
await p.evaluate(()=>{window.go.main.Backend.Unlock=async()=>{throw 'Error: 无法打开本地加密档案。测试'}})
await button('解锁工作区').click()
await p.getByText(/无法打开本机加密档案/).waitFor()
await p.evaluate(()=>{window.go.main.Backend.Unlock=async()=>{throw Error('private-diagnostic-example')}})
await button('解锁工作区').click()
await p.getByText(/未能解锁工作区/).waitFor()
assert.ok(!/private-diagnostic-example|Error:/.test(await p.locator('.lock').innerText()))
assert.equal(await p.locator('footer').count(),0)
await p.evaluate(()=>{window.go.main.Backend.Unlock=window.normalUnlock})
await button('解锁工作区').click()
await p.locator('footer').waitFor()
assert.ok((await p.locator('footer').innerText()).includes(version+' 本机测试版'))
assert.equal(await p.locator('.lock').count(),0)

const snap=async(file)=>{await p.waitForTimeout(120);await p.screenshot({path:path.join(output,'m65-'+file+'.png')})}
await snap('overview')
await p.evaluate(()=>window.legacyAdmin('root'))
await p.getByText('root 管理已停用，请更换账户',{exact:true}).waitFor()
assert.equal(await button('临时授权').count(),0)
await p.evaluate(()=>window.legacyAdmin('deploy'))
await button('临时授权').waitFor()
assert.deepEqual(await p.evaluate(()=>window.histReads),[])
await p.keyboard.press('Control+k')
await p.locator('.dialog input').fill('历史分析')
await p.keyboard.press('Enter')
const perf=p.locator('.perfDialog')
await perf.getByText('监控连接可用率').waitFor()
for(const label of ['7 天','30 天','24 小时'])await perf.getByRole('button',{name:label,exact:true}).click()
await perf.getByText(/1 分钟聚合/).waitFor()
await snap('performance')
assert.ok(await perf.locator('.dialogbody').evaluate(el=>el.scrollWidth<=el.clientWidth+1))
assert.deepEqual(await p.evaluate(()=>window.histReads.map(r=>r[1])),[1,168,720,24])
await perf.getByRole('button',{name:'内存',exact:true}).click()
await perf.getByRole('button',{name:/定位/}).first().click()
await perf.getByText(/定位事件/).waitFor()
await button('返回最近时段').click()
await button('历史设置').click()
await p.getByLabel('保留天数').selectOption('1')
await button('更改保留策略').click()
await button('取消').click()
assert.deepEqual(await p.evaluate(()=>window.histActions),[])
await button('清除当前主机历史').click()
await snap('performance-confirm')
await button('确认更改').click()
assert.deepEqual(await p.evaluate(()=>window.histActions),[['a','r-a','one',7]])
await button('关闭对话框').click()
if(scale===1.5){
 await p.keyboard.press('Control+k')
 await p.locator('.dialog input').fill('安全巡检')
 await p.keyboard.press('Enter')
}else{
 await button('安全中心').click()
 await button('安全巡检').click()
}
await button('开始只读巡检').waitFor()
await snap('security-scope')
assert.deepEqual(await p.evaluate(()=>window.inspections),[])
await button('开始只读巡检').click()
await p.getByText('证据减少',{exact:true}).waitFor()
await snap('security-audit')
await p.getByText('对比上次依据').click()
assert.equal(await p.getByText(/可见 188 条中有 1 条/).isVisible(),true)
assert.equal(await p.locator('.inspection').evaluate(n=>n.scrollWidth<=n.clientWidth+1),true)
await button('脱敏预览').click()
assert.equal(await p.evaluate(()=>window.lastPublic),undefined)
await button('确认复制').click()
assert.match(await p.evaluate(()=>window.lastPublic),/失败登录 · 需关注/)
await button('关闭预览').click()
await button('加密保存').click()
await button('确认保存').click()
await button('返回预览').click()
await p.getByRole('button',{name:/上次保存/}).click()
await button('删除已保存结论').click()
await button('确认删除').click()
assert.deepEqual(await p.evaluate(()=>window.inspections),[['a','gen','once'],['a','gen','once',true],['a','gen','once',false]])
await p.evaluate(()=>{window.holdScan=true;window.cancelled=false})
await button('开始只读巡检').click()
await button('取消巡检').click()
await p.evaluate(()=>window.lateScan())
assert.equal(await p.evaluate(()=>window.cancelled),true)
assert.equal(await p.locator('.inspection article').count(),0)
await p.keyboard.press('Escape')
await p.evaluate(()=>window.fleetMode('demo'))
await p.locator('button.fleetEntry:visible,button.tab:visible').filter({hasText:'全部主机'}).first().click()
const fleet=p.locator('.fleet')
await fleet.locator('article').nth(5).waitFor()
await snap('fleet')
assert.equal(await p.evaluate(()=>window.billReads),0)
await button('费用与到期').click()
const costs=p.locator('.costDialog')
const fitBills=async()=>assert.equal(await costs.locator('.dialogbody').evaluate(el=>el.scrollWidth<=el.clientWidth+1),true)
await costs.locator('[data-bill]').nth(3).waitFor()
await fitBills()
await snap('billing')
await p.getByLabel('按币种筛选').selectOption('USD')
await p.getByLabel('按服务商筛选').selectOption('Northstar Cloud')
await costs.getByText('20.00',{exact:true}).waitFor()
assert.equal(await costs.locator('[data-bill]').count(),2)
await costs.locator('[data-bill=a]').getByText('登记续费').click()
await fitBills()
assert.equal(await p.getByLabel('新到期日',{exact:true}).inputValue(),'2027-03-18')
await snap('renew')
p.once('dialog',d=>d.dismiss())
await button('确认新到期日').click()
assert.deepEqual(await p.evaluate(()=>window.billsChanged),[])
await p.getByLabel('新到期日',{exact:true}).fill('2027-03-21')
p.once('dialog',d=>d.accept())
await button('确认新到期日').click()
await costs.locator('[data-bill]').nth(3).waitFor()
await button('登记账单').click()
await p.getByLabel('关联主机').selectOption('f')
await p.getByLabel('下一到期日').fill('2028-02-29')
await fitBills()
await snap('bill-form')
p.once('dialog',d=>d.accept())
await button('保存账单').click()
await costs.locator('[data-bill]').nth(3).waitFor()
assert.deepEqual(await p.evaluate(()=>window.billsChanged),[['renew','a','a-rev','2027-03-21'],['save','f','f-rev','2028-02-29']])
assert.equal(await p.evaluate(()=>window.loginAttempts),0)
await button('登记账单').click()
await costs.getByLabel('服务商',{exact:true}).fill('UnsavedBillingSentinel')
await button('立即锁定工作区').click()
await p.waitForSelector('.lock')
assert.equal(await p.locator('.costDialog').count(),0)
assert.equal(await p.evaluate(()=>JSON.stringify([localStorage,sessionStorage]).includes('UnsavedBillingSentinel')),false)
await button('解锁工作区').click()
await button('费用与到期').click()
await button('登记账单').click()
assert.equal(await costs.getByLabel('服务商',{exact:true}).inputValue(),'')
await button('关闭对话框').click()
await button('事件中心').click()
const center=p.locator('.alertDialog')
await center.locator('article').nth(2).waitFor()
const fitsAlert=async()=>assert.equal(await center.locator('.dialogbody').evaluate(el=>el.scrollWidth<=el.clientWidth+1),true)
await fitsAlert()
await snap('alerts')
await button('查看当时曲线').click()
await perf.getByText(/定位事件/).waitFor()
await button('关闭对话框').click()
await button('事件中心').click()
await center.locator('article').nth(2).waitFor()
await button('查看依据').click()
await center.getByText(/首次触发/).waitFor()
await center.locator('article').first().getByRole('button',{name:'确认',exact:true}).click()
await center.getByText(/已确认/).first().waitFor()
await p.evaluate(()=>window.blockedHost='b')
await button('事件记录').click()
await center.getByRole('alert').getByText(/Tokyo-Dev/).waitFor()
await p.evaluate(()=>window.blockedHost='')
await button('告警规则').click()
await button('根分区空间').click()
await fitsAlert()
await snap('rules')
await p.getByLabel('告警范围').selectOption('a')
await center.getByText(/当前继承全局/).waitFor()
p.once('dialog',d=>d.dismiss())
await button('保存规则').click()
p.once('dialog',d=>d.accept())
await button('保存规则').click()
await center.getByText('规则已更新').waitFor()
await button('定期探测').click()
await center.getByPlaceholder(/nginx.service/).fill('demo.service')
await fitsAlert()
await snap('watch')
p.once('dialog',d=>d.dismiss())
await button('确认探测范围').click()
p.once('dialog',d=>d.accept())
await button('确认探测范围').click()
await center.getByText('已启用本次会话的定期探测').waitFor()
assert.deepEqual(await p.evaluate(()=>window.eventActions),[['a','inc0','确认'],['a','disk','rule'],['a',1,'demo.service']])
await button('关闭对话框').click()
assert.deepEqual(await fleet.locator('article').evaluateAll(nodes=>nodes.slice(0,2).map(a=>a.dataset.host).sort()),['c','e'])
assert.equal(await p.evaluate(()=>window.loginAttempts),0)
await p.getByLabel('连接状态筛选').selectOption('正常')
assert.equal(await fleet.locator('article').count(),3)
await p.getByLabel('连接状态筛选').selectOption('提醒')
assert.equal(await fleet.locator('article').count(),2)
await p.getByLabel('连接状态筛选').selectOption('未观测')
assert.equal(await fleet.locator('article').count(),1)
await p.getByLabel('连接状态筛选').selectOption('')
await button('列表视图').click()
await snap('fleet-list')
await p.getByLabel('主机排序').selectOption('CPU')
assert.equal(await fleet.locator('article').first().getAttribute('data-host'),'c')
await p.getByLabel('搜索全部主机').fill('Tokyo-Dev')
assert.equal(await fleet.locator('article').count(),2)
await fleet.locator('[data-host=f] .jump').click()
await p.getByRole('dialog',{name:'会话已满'}).waitFor()
assert.equal(await p.evaluate(()=>window.loginAttempts),0)
await button('关闭对话框').click()
await p.getByLabel('搜索全部主机').fill('')
await button('仅看收藏').click()
assert.equal(await fleet.locator('article').count(),1)
await button('仅看收藏').click()
const fitFleet=async()=>assert.equal(await fleet.evaluate(n=>n.scrollWidth<=n.clientWidth+1&&[...n.querySelectorAll('article')].every(a=>a.scrollWidth<=a.clientWidth+1)),true)
await fitFleet()
await p.evaluate(()=>window.fleetMode('large'))
await fleet.locator('article').nth(199).waitFor()
await fitFleet()
await button('卡片视图').click()
await fitFleet()
await p.evaluate(()=>window.fleetMode('base'))
await p.waitForFunction(()=>document.querySelectorAll('.fleet article').length===4)
assert.deepEqual(await p.evaluate(()=>window.probes),[])
await fleet.locator('[data-host=a] .detailsBtn').click()
await button('连接诊断').waitFor()
p.once('dialog',d=>d.dismiss())
await button('测量 SSH 耗时').click()
assert.deepEqual(await p.evaluate(()=>window.probes),[])
p.once('dialog',d=>d.accept())
await button('测量 SSH 耗时').click()
await p.waitForFunction(()=>window.probes.length===1)
assert.deepEqual(await p.evaluate(()=>window.probes),[['a',1]])
await fleet.locator('[data-host=d] .detailsBtn').click()
await button('扩展采集').click()
await button('连接并启用扩展').waitFor()
await button('取消').click()
assert.equal(await p.evaluate(()=>window.loginAttempts),0)
await fleet.locator('[data-host=a] .jump').click()
await p.locator('.tab.active').getByText('CC-4GB').waitFor()
assert.equal(await p.evaluate(()=>window.loginAttempts),0)
await p.keyboard.press('Control+k')
await p.locator('.dialog input').fill('安全中心')
await p.keyboard.press('Enter')
await p.getByText(/有密钥被其他档案复用/).waitFor()
await snap('security')
await p.evaluate(()=>window.addUnknown())
await button('待核实操作').click()
await p.getByText(/已移除 · 模拟操作/).waitFor()
assert.equal(await button('归档').isDisabled(),true)
await p.getByText('请先断开全部主机连接再归档。').waitFor()
await p.evaluate(()=>window.archiveMode(true))
await button('归档').click()
await p.locator('.safety .audit').getByRole('button',{name:'取消'}).click()
assert.equal(await p.evaluate(()=>window.archiveAttempts),undefined)
await button('归档').click()
await button('验证 Windows Hello 并归档').click()
await p.getByText(/归档未完成/).waitFor()
await p.getByText('待核实操作 1 / 500',{exact:true}).waitFor()
await button('归档').click()
await button('验证 Windows Hello 并归档').click()
await p.getByText('待核实操作 0 / 500',{exact:true}).waitFor()
assert.equal(await p.evaluate(()=>window.archiveAttempts),2)
await p.evaluate(()=>window.archiveMode(false))
await button('授权记录').click()
await p.getByText('已撤销',{exact:true}).waitFor()
await button('连接诊断').click()
assert.equal(await p.evaluate(()=>window.route),undefined)
await button('检查连接路径').click()
await p.locator('.safety .list').waitFor()
await button('复制脱敏摘要').click()
const result=await p.evaluate(()=>window.lastPublic)
assert.ok(result.includes('YamiVPS '+version+' · '))
assert.ok(result.includes('已收到公钥')&&!/192\.|audit|CC-4GB|SHA256|deploy|demo|\.service|genB/.test(result))
assert.equal(await p.locator('.safety').evaluate(n=>n.scrollWidth<=n.clientWidth+1),true)
await snap('diagnosis')
await p.getByLabel('诊断档案').selectOption('b')
assert.equal(await p.locator('.safety .list').count(),0)
await p.evaluate(()=>{window.conflict=true})
await button('检查连接路径').click()
await p.getByText(/主机指纹冲突 ·/).waitFor()
await p.evaluate(()=>{delete window.route;window.conflict=false})
await button('关闭对话框').click()
assert.equal(await p.evaluate(()=>window.memCalls),0)
await button('内存健康诊断').click()
await p.getByText('Swap 余量不足',{exact:true}).waitFor()
await p.getByText('worker',{exact:true}).waitFor()
const memoryFits=async()=>assert.equal(await p.locator('.memoryPage').evaluate(node=>node.scrollWidth<=node.clientWidth+1&&node.parentNode.scrollWidth<=node.parentNode.clientWidth+1),true)
await memoryFits()
await snap('memory')
const scenario=async (v,label)=>{
 await p.evaluate(v=>window.memoryScenario=v,v)
 await button('重新诊断').click()
 await p.getByText(label,{exact:true}).waitFor()
 await memoryFits()
}
await scenario('pressure','最近 10 秒存在内存等待')
await p.getByText('8.0 MiB/s',{exact:true}).waitFor()
await snap('pressure')
await scenario('oom','采样期间发生内存不足终止')
await scenario('none','当前未见明显内存压力')
await p.getByText('未启用',{exact:true}).waitFor()
await scenario('partial','部分指标不可用')
await snap('partial')
await scenario('error','Error: 模拟超时')
assert.equal(await p.getByText('worker',{exact:true}).count(),0)
await p.evaluate(()=>window.memoryScenario='delayed')
await button('重新诊断').click()
await p.waitForFunction(()=>!!window.finishMemory)
await p.evaluate(()=>window.setOnline(false))
await p.getByText('连接已断开，诊断结果已清除。').waitFor()
await button('概览').click()
await p.evaluate(()=>{window.finishMemory();window.memoryScenario='full';window.setOnline(true)})
await p.locator('.cards .memOpen:enabled').waitFor()
assert.equal(await p.getByText('worker',{exact:true}).count(),0)
assert.equal(await p.evaluate(()=>window.memCalls),7)
await button('内存诊断').click()
await p.getByText('Swap 余量不足',{exact:true}).waitFor()
await p.locator('.tab').getByRole('button',{name:'Tokyo-Dev'}).click()
await p.locator('.tab.active').getByText('Tokyo-Dev').waitFor()
assert.equal(await p.locator('.memoryPage').count(),0)
await p.locator('.tab').getByRole('button',{name:'CC-4GB'}).click()
await p.locator('.tab.active').getByText('CC-4GB').waitFor()
await p.locator('.cards .memOpen:enabled').waitFor()
assert.equal(await p.locator('.memoryPage').count(),0)
assert.equal(await p.evaluate(()=>window.memCalls),8)
await p.keyboard.press('Control+k')
await p.getByPlaceholder('输入主机、命令或功能名称').fill('PSI')
await p.keyboard.press('Enter')
await p.getByText('Swap 余量不足',{exact:true}).waitFor()
await p.locator('.frame [title="锁定工作区"]').click()
await p.waitForSelector('.lock')
assert.equal(await p.locator('.memoryPage').count(),0)
await button('解锁工作区').click()
await p.locator('.cards .memOpen:enabled').waitFor()
assert.equal(await p.evaluate(()=>window.memCalls),9)
assert.equal(await p.evaluate(()=>window.devicePixelRatio),scale)
const expand=p.getByTitle('展开服务器栏',{exact:true})
assert.equal(await expand.count(),viewport.width<1000?1:0)
if(viewport.width<1000)await expand.click()
await p.locator('.sidehead .primary').click()
await button('重新检测环境').waitFor()
await snap('environment')
await p.evaluate(()=>{window.noAgent=true})
await button('重新检测环境').click()
await p.getByText(/SSH Agent 已禁用/).waitFor()
await snap('unavailable')
await p.evaluate(()=>{window.noAgent=false})
await button('重新检测环境').click()
await p.getByText('2 把公钥',{exact:true}).waitFor()
await button('下一步').click()
assert.ok(await button('下一步').isDisabled())
await p.getByPlaceholder('例如 东京开发机').fill('东京开发机')
await p.getByPlaceholder('server.example.com').fill('edge.example.test')
await p.getByLabel('网络路径',{exact:true}).selectOption({label:'本机 SOCKS5'})
await p.getByLabel('代理端口',{exact:true}).fill('65536')
assert.ok(await button('下一步').isDisabled())
await p.getByLabel('代理端口',{exact:true}).fill('19999')
await snap('endpoint')
await button('下一步').click()
const daily=p.getByLabel('日常账户名',{exact:true})
await daily.fill('root')
assert.ok(await button('下一步').isDisabled())
await daily.fill('audit')
await button('生成密钥').click()
assert.ok(await button('验证并生成').isDisabled())
await button('暂不生成').click()
assert.equal(await p.evaluate(()=>window.generated),0)
await button('生成密钥').click()
await p.locator('.ack input').check()
await snap('consent')
await p.evaluate(()=>{window.cancelConsent=true})
await button('验证并生成').click()
await p.getByText(/验证已取消/).waitFor()
assert.equal(await p.getByLabel('日常公钥',{exact:true}).inputValue(),'')
await p.evaluate(()=>{window.cancelConsent=false})
await button('生成密钥').click()
await p.locator('.ack input').check()
await button('验证并生成').click()
await p.getByText(/公钥已在 Agent 回读/).waitFor()
assert.equal(await p.getByLabel('日常公钥',{exact:true}).inputValue(),'SHA256:'+'C'.repeat(43))
await p.getByRole('button',{name:/终端账户/}).click()
await button('配置独立终端账户').click()
await p.getByLabel('终端账户名',{exact:true}).fill('audit')
const admin=p.getByLabel('终端公钥',{exact:true})
assert.ok(await admin.locator('option').last().evaluate(o=>o.disabled),await admin.innerHTML())
await admin.selectOption({index:2})
assert.ok(await button('下一步').isDisabled())
await p.getByLabel('终端账户名',{exact:true}).fill('deploy')
await button('复制受限公钥行').click()
assert.ok(await p.evaluate(()=>window.lastPublic.startsWith('restrict,pty ssh-ed25519 ')))
await snap('identity')
await button('下一步').click()
assert.ok(await button('仅保存').isDisabled())
assert.equal(await p.evaluate(()=>window.route),undefined)
await p.evaluate(()=>{window.conflict=true})
await button('开始检查').click()
await button('重新检查').waitFor()
assert.ok(await button('保存并连接').isDisabled())
await p.evaluate(()=>{window.conflict=false})
await button('重新检查').click()
await snap('review')
await button('上一步').click()
await button('下一步').click()
assert.ok(await button('仅保存').isDisabled())
await button('开始检查').click()
await button('仅保存').click()
await p.locator('.setupDialog').waitFor({state:'hidden'})
assert.equal(await p.evaluate(()=>window.hostSaved===1&&window.lastHost.ProxyPort===19999&&window.lastHost.Admin==='deploy'&&window.lastHost.User==='audit'&&window.lastHost.AdminKey!==window.lastHost.Identity),true)
await button('密钥管理').click()
await p.getByLabel('系统公钥',{exact:true}).selectOption({index:1})
await p.getByText(/本机引用/).waitFor()
await snap('keys')
await p.locator('.keyHost').first().click()
await p.getByLabel('日常账户名',{exact:true}).waitFor()
assert.equal(await p.getByLabel('日常账户名',{exact:true}).inputValue(),'audit')
await button('关闭对话框').click()
await p.locator('.sidehead .primary').click()
await button('高级表单').click()
const route=p.getByLabel('网络路径',{exact:true})
const proxyPort=p.getByLabel('代理端口',{exact:true})
await p.getByPlaceholder('例如 东京开发机').fill('东京开发机')
await p.getByPlaceholder('server.example.com').fill('edge.example.test')
await p.getByPlaceholder('普通 Linux 用户，不允许 root').fill('audit')
await p.getByText('交互终端使用的独立管理身份（可选）',{exact:true}).click()
const adminUser=p.getByPlaceholder('建议使用受限 sudo 账户')
await adminUser.fill('root')
assert.ok(await button('保存档案').isDisabled())
assert.ok(await button('连接前检查').isDisabled())
await p.getByText('所有登录身份均禁止使用 root。',{exact:false}).waitFor()
await adminUser.fill('')
assert.ok(await button('保存档案').isEnabled())
await p.getByText('交互终端使用的独立管理身份（可选）',{exact:true}).click()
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
await button('关闭对话框').click()
await p.evaluate(()=>{const api=window.go.main.Backend;window.normalList=api.Backups;api.Backups=async()=>{throw Error('offline')}})
await p.getByTitle('设置',{exact:true}).click()
await button('备份与恢复').click()
await p.getByText(/备份列表读取失败/).waitFor()
await button('移除失效记录').click()
await button('取消移除').click()
await button('关闭对话框').click()
await p.evaluate(()=>{window.go.main.Backend.Backups=window.normalList})
await p.getByTitle('设置',{exact:true}).click()
await button('备份与恢复').click()
await p.getByText(/校验失败，无法恢复/).waitFor()
assert.ok(await button('不可恢复').isDisabled())
await button('移除失效记录').click()
await p.getByText(/临时文件将保留/).waitFor()
await button('取消移除').click()
assert.equal(await p.evaluate(()=>window.forgotten),undefined)
await button('移除失效记录').click()
await button('验证并移除记录').click()
await p.getByText(/已移除这条续传记录/).waitFor()
assert.deepEqual(await p.evaluate(()=>window.forgotten),['aabbccdd','stale1'])
assert.equal(await button('移除失效记录').count(),0)
await button('选择恢复').click()
await p.getByText(/此备份不含账单/).waitFor()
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
// Hold one acknowledgement while the user types, then switch before the host RPC resolves.
const blockNext=()=>p.evaluate(()=>{
 const api=window.go.main.Backend
 window.sent=[];window.ack=null
 const emit=api.Send
 api.Send=async(...args)=>{
  api.Send=emit
  await emit(...args)
  await new Promise(resolve=>window.ack=resolve)
 }
})
const enterBurst=async s=>{
 await p.locator('.pty').first().click()
 await p.keyboard.type(s)
 await p.waitForFunction(()=>!!window.ack)
}
const inputSent=()=>p.evaluate(()=>window.sent.map(x=>x[1]).join(''))
const openTestPane=async()=>{
 await button('临时授权').click()
 await button('验证并打开终端').click()
 await p.locator('.pty').first().waitFor()
}
// A busy right pane cannot delay input to the left or send a suffix after closing.
await blockNext()
await p.locator('.pty').nth(1).click()
await p.keyboard.type('right')
await p.waitForFunction(()=>!!window.ack)
await p.locator('.pty').first().click()
await p.keyboard.type('left')
await p.waitForFunction(()=>window.sent.filter(x=>x[0]==='p1').map(x=>x[1]).join('')==='left')
await button('关闭右侧').click()
await p.evaluate(()=>window.ack())
await p.waitForTimeout(50)
assert.deepEqual(await p.evaluate(()=>window.sent.filter(x=>x[0]==='p2')),[['p2','r']])
// Cancelling the leave prompt keeps the pending bytes and their original order.
await blockNext()
await enterBurst('test-0123456789')
await p.keyboard.insertText('中文')
await p.keyboard.press('Enter')
p.once('dialog',d=>d.dismiss())
await p.locator('.tab').getByRole('button',{name:'Tokyo-Dev'}).click()
await p.evaluate(()=>window.ack())
await p.waitForFunction(()=>window.sent.length>1)
assert.deepEqual(await p.evaluate(()=>window.sent),[['p1','t'],['p1','est-0123456789中文\r']])
await p.locator('.pty').first().click()
await p.keyboard.press('Control+k')
await p.getByPlaceholder('输入主机、命令或功能名称').waitFor()
await p.keyboard.press('Escape')
assert.equal(await inputSent(),'test-0123456789中文\r')
await blockNext()
await enterBurst('abc')
await p.evaluate(()=>{
 const api=window.go.main.Backend,select=api.Select
 api.Select=async id=>{
  api.Select=select
  await new Promise(resolve=>window.allowSwitch=resolve)
  await select(id)
 }
})
p.once('dialog',d=>d.accept())
await p.locator('.tab').getByRole('button',{name:'Tokyo-Dev'}).click()
await p.waitForFunction(()=>!!window.allowSwitch)
await p.evaluate(()=>window.ack())
await p.waitForTimeout(100)
assert.equal(await inputSent(),'a','unsent input passed to SSH after confirming a host switch')
await p.evaluate(()=>window.allowSwitch())
await p.locator('.tab.active').getByText('Tokyo-Dev').waitFor()
await p.locator('.tab').getByRole('button',{name:'CC-4GB'}).click()
await p.locator('.tab.active').getByText('CC-4GB').waitFor()
// Lock and simulated network loss each discard queued input, including Enter.
await openTestPane()
await blockNext()
await enterBurst('lock')
await p.keyboard.press('Enter')
await p.locator('.frame [title="锁定工作区"]').click()
await p.waitForSelector('.lock')
await p.evaluate(()=>window.ack())
await button('解锁工作区').click()
await openTestPane()
assert.equal(await inputSent(),'l')
await blockNext()
await enterBurst('network')
await p.evaluate(()=>window.setOnline(false))
await p.locator('.pty').waitFor({state:'detached'})
await p.evaluate(()=>{window.ack();window.setOnline(true)})
await openTestPane()
assert.equal(await inputSent(),'n')
// A failed write must not be retried or leak the rest of a burst.
await p.evaluate(()=>{
 window.sent=[]
 const api=window.go.main.Backend,send=api.Send
 api.Send=async(...args)=>{
  api.Send=send
  await send(...args)
  await new Promise(resolve=>window.rejectWrite=resolve)
  throw Error('test failure')
 }
})
await p.locator('.pty').first().click()
await p.keyboard.type('failure')
await p.waitForFunction(()=>!!window.rejectWrite)
await p.evaluate(()=>window.rejectWrite())
await p.locator('.pty').waitFor({state:'detached'})
assert.equal(await inputSent(),'f')
await p.getByText(/输入结果未知/).first().waitFor()
await openTestPane()
await blockNext()
await enterBurst('x')
await p.keyboard.insertText('汉'.repeat(2800))
await p.locator('.pty').waitFor({state:'detached'})
await p.evaluate(()=>window.ack())
assert.equal(await inputSent(),'x')
await openTestPane()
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
await p.evaluate(()=>window.firstRun())
await button('解锁工作区').click()
await button('开始接入').waitFor()
await snap('welcome')
await button('接入帮助').click()
await p.getByText('第一次接入').waitFor()
await snap('guide')
await button('关闭对话框').click()
await button('从旧版迁移').click()
await button('选择恢复').waitFor()
if(process.env.VITE_YAMI_M73==='1'){
 await button('验证并预览').click()
 const choice=p.getByRole('checkbox',{name:/同时迁移/})
 await choice.waitFor()
 assert.equal(await choice.isChecked(),false)
 await choice.check()
 await button('取消').click()
 await button('验证并预览').click()
 await choice.waitFor()
 assert.equal(await choice.isChecked(),false)
 await snap('m6-import')
 await button('确认迁移').click()
 await p.getByText('迁移完成',{exact:true}).waitFor()
 assert.deepEqual(await p.evaluate(()=>window.imported),['local',false])
}
await button('关闭对话框').click()
await button('开始接入').click()
await p.getByText('0 把公钥',{exact:true}).waitFor()
await button('下一步').click()
await p.getByPlaceholder('例如 东京开发机').fill('unsaved-host')
await button('立即锁定工作区').click()
await p.waitForSelector('.lock')
await button('解锁工作区').click()
await button('开始接入').click()
await button('下一步').click()
assert.equal(await p.getByPlaceholder('例如 东京开发机').inputValue(),'')
assert.equal(await p.evaluate(()=>window.hostSaved),1)
await p.getByPlaceholder('例如 东京开发机').fill('首次接入')
await p.getByPlaceholder('server.example.com').fill('new.example.test')
await button('下一步').click()
assert.equal(await daily.inputValue(),'')
await daily.fill('audit')
await button('生成密钥').click()
await p.locator('.ack input').check()
await button('验证并生成').click()
await p.getByText(/公钥已在 Agent 回读/).waitFor()
await button('下一步').click()
await button('开始检查').click()
await button('保存并连接').click()
await button('复制候选指纹').waitFor()
assert.ok(await button('验证指纹并连接').isDisabled())
await p.getByLabel('独立核对的指纹').fill('SHA256:'+'Z'.repeat(43))
await p.getByText('指纹不一致，连接已阻止。').waitFor()
assert.ok(await button('验证指纹并连接').isDisabled())
assert.deepEqual(await p.evaluate(()=>[window.hostSaved,window.loginAttempts]),[2,0])
await button('取消').click()
assert.deepEqual(errors,[])
console.log('PASS')
}finally{await b.close()}
})().catch(e=>{console.error(e.stack.slice(0,950));process.exitCode=1})
