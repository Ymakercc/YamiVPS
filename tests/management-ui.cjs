// Local fixtures only. This harness has no access to a Wails backend.
const {chromium}=require('playwright')
const path=require('node:path'),assert=require('node:assert/strict')
;(async()=>{
 const b=await chromium.launch({headless:true,executablePath:process.env.YAMI_CHROME||undefined})
 try{
 for(const scale of [1,1.5,2])for(const [width,height] of [[920,600],[1100,700],[1400,900]]){
 const page=await b.newPage({viewport:{width,height},deviceScaleFactor:scale,forcedColors:scale===2?'active':'none'})
 const root=path.join(__dirname,'..','frontend','dist'),errors=[]
 page.setDefaultTimeout(6500)
 page.on('pageerror',e=>errors.push(e.message))
 await page.route('**/*',r=>{
 const u=new URL(r.request().url())
 if(u.hostname!=='m81.test')return r.abort()
 return r.fulfill({path:path.join(root,u.pathname==='/'?'index.html':u.pathname)})
 })
 await page.addInitScript(()=>{
 // Mock just the component's paste callback. No access to the OS clipboard.
 const listen=HTMLElement.prototype.addEventListener
 HTMLElement.prototype.addEventListener=function(type,fn,...rest){
  if(type==='paste'&&rest[0]===true){
   this.fixturePaste=()=>fn({isTrusted:true,preventDefault(){},stopImmediatePropagation(){},clipboardData:{getData:()=> 'fixture'}})
  }
  return listen.call(this,type,fn,...rest)
 }
 let locked=true
 window.runtime={EventsOn(){},EventsEmit(){},ClipboardSetText:async text=>{window.syntheticCopy=text;return true}}
 let metricStep=0,body='示例内容\n第二行',pending=null,applied=0
 let grant={},opPlan=null,restarted=false
 const ops=window.operations={logs:0,writes:0,checks:0,inspections:[],actions:0}
 const inventory=kind=>{
 kind=kind.replace(/^logs-/,'')
 const common={Name:'',Target:'',State:'active',Health:'success',Policy:'enabled',Reason:'',Detail:'running',Actions:['stop','restart','reload','disable']}
 const list=kind==='services'?['web-api','nginx','redis-server','postgresql','ssh','systemd-logind','cron','worker','cache','backup'].map((n,i)=>({...common,Name:n+'.service',Target:n+'.service',...(i===0&&!restarted?{State:'failed',Detail:'failed',Health:'exit-code',Actions:['start','restart','disable']}:i===4||i===5?{Actions:[],Reason:'受保护对象，仅允许查看'}:i===9?{Policy:'disabled',State:'inactive',Actions:['start','enable']}:{} )})):
 kind==='docker'?['gateway','cache','web','collector','database'].map((Name,i)=>({...common,Name,Target:'abcde'.charAt(i).repeat(64),Image:['nginx:stable','redis:7','app:local','metrics:3','postgres:16'][i],Ports:['443/tcp :443','6379/tcp','8080/tcp :8080','','5432/tcp'][i],State:i===3?'exited':'running',Health:i===3?'none':'healthy',Detail:i===3?'':'2.7% · 38 MiB / 1 GiB',Actions:i===3?['start']:['stop','restart']})):
 ['worker','node','postgres','redis-server','sshd'].map((Name,i)=>({...common,Name,Target:String(1150+i),Owner:i===4?'root':'viewer',UID:i===4?'0':'1001',Started:1797556400000,CPU:14.5-i*3,Memory:(40+i*32)*1048576,State:i===0?'R':'S',Actions:i===4?[]:['term'],Reason:i===4?'受保护对象，仅允许查看':''}))
 return list.map(r=>({...r,Key:r.Target,Allowed:!!grant[r.Target]}))
 }
 let change=0
 const state={Sessions:[],Hosts:[],Active:'',Token:'',Pending:false}
 const shell=window.testShell={visible:'',active:'',opened:0,closed:0,log:[],output:{},layout:[],external:0}
 window.open=()=>{shell.external++}
 document.addEventListener('copy',()=>{shell.external++})
 const requirePane=(token,view,key)=>{
  if(!key||!view||shell.visible!==view||state.Token!==token)throw Error('invalid focus')
 }
 window.go={main:{Backend:{
 Unlock:async()=>{locked=false},Lock:async()=>{locked=true},LockScreen:async()=>{locked=true},Touch(){},
 DesktopState:async()=>({Locked:locked,Hosts:locked||!window.testMonitor?[]:[{ID:'mon',Name:'监控测试机',Group:'开发',Address:'192.0.2.65',Port:22,User:'observer'}],Tabs:{},Trust:{},History:[]}),
 FleetSnapshot:async()=>({Locked:locked,Current:'',At:Date.now(),Rows:[{ID:'mon',Status:'在线',Fresh:true,At:Date.now(),CPU:24,Memory:32,Disk:27,Down:0,Up:0,Alerts:0,Level:0,Occupied:true}],
  Managed:state.Sessions.map(s=>({ID:s.ID,Status:'在线',Fresh:true,At:Date.now(),CPU:12.34,Memory:56,Disk:-1,Down:0,Up:0,Alerts:2,Level:2,Occupied:true}))}),
 PerformanceHistory:async(id)=>{window.historyID=id;const To=Date.now(),From=To-3600000;return {From,To,Online:3600000,Lost:0,Step:60000,Days:0,Revision:'r',Problem:'',Coverage:100,Availability:100,Peaks:[1,2,3,4,5],PeakTimes:[To,To,To,To,To],
  Points:Array.from({length:60},(_,i)=>({From:From+i*60000,To:From+i*60000+60000,Mean:[20+i%7,40,50,1,1],Peak:[30+i%9,42,50,1,1]})),Gaps:[],Marks:[],Forecast:null}},
 AlertPanel:async(id)=>({Revision:'r',Rules:{},Plan:{},Enabled:false,Notify:false,Fresh:true,Connection:0,Entries:id==='mon'?[]:[{ID:'e1',Host:'1',Rule:'disk',Object:'',Evidence:'86.00%',State:'持续中',Action:'触发',Level:2,Count:3,Seconds:120,First:1,Last:Date.now(),Changed:Date.now(),Muted:0}],Total:id==='mon'?0:1}),
 Keys:async()=>[]
 },
 OpsDesk:{
 Inspect:async(id,t,Kind)=>{
  ops.inspections.push(Kind)
  if(Kind==='interfaces')return {Kind,Interfaces:[{Name:'eth0',Received:'16913726548',Sent:'2187147888',RxErrors:'0',TxErrors:'0'},{Name:'lo',Received:'31045725',Sent:'31045725',RxErrors:'0',TxErrors:'0'}]}
  if(Kind==='listeners')return {Kind,Sockets:[['TCP',22,'0.0.0.0','sshd',826],['TCP',443,'::','nginx',2450],['UDP',53,'127.0.0.53','',0],['TCP',6379,'127.0.0.1','redis-server',1826]].map(([Protocol,Port,Address,Process,Pid])=>({Protocol,Port,Address,Process,Pid}))}
  if(Kind==='firewall'){
   if(window.denyNft)throw Error('无权读取或主机不支持此查询')
   return {Kind,Chains:['input','forward','output'].map((Chain,i)=>({Chain,Family:'inet',Table:'filter',Hook:Chain,Policy:i===2?'accept':'drop',Rules:10-i*4,Accept:4-i,Drop:2-i,Reject:0}))}
  }
  throw Error('unexpected inspection')
 },
 Summary:async()=> '2026-12-19 11:30:00  ERROR  [正文已隐藏]',
 List:async(id,t,k)=>({Rows:inventory(k),Truncated:k==='services',Grants:Object.keys(grant).length}),
 Review:async(id,t,key,act)=>{ops.checks++;opPlan={key,act};return {Ticket:'once',Target:key,Name:key,Before:'已核对当前版本',Label:act==='allow'?'加入本次允许名单':act==='term'?'正常终止':'重启',Effect:'请确认当前对象和影响，未自动重试。',Until:Date.now()+90000,Verify:true}},
 Apply:async(id,t,ticket)=>{
 if(!opPlan||ticket!=='once')throw Error('revoked')
 const {key,act}=opPlan;opPlan=null
 if(act==='allow')grant[key]=true
 else{if(!grant[key]&&act!=='term')throw Error('not approved');ops.writes++;restarted=true}
 return {ID:'1234567890',Code:'verified',Message:act==='allow'?'已加入本次名单':'已复查目标状态',After:''}
 },
 Cancel:async()=>{opPlan=null},Clear:async()=>{opPlan=null;grant={}},Recent:async()=>[],
 Logs:async()=>{ops.logs++;return '2026-12-19 11:30:00  ERROR  worker exited (code 1)'}
 },
 ShellDesk:{
 Page:async(_,t,n,v)=>{shell.active='';return shell.visible=v?'view'+n:''},
 Focus:async(_,t,v,k,n)=>{shell.lastFocus=k;if(k==='@window'&&window.previewOpen)return '';shell.active=k;return 'focus'+n},
 Open:async(_,t,v,parent)=>{
  requirePane(t,v,'open')
  const key='pty'+(++shell.opened)
  const data='\x1b]52;c;YWJj\x07\x1b]8;;https://example.invalid\x07\x1b]8;;\x07\x1b[6n\x1b]2;test-untrusted\x07'+
    '\x1b[36mYamiVPS  /  本机模拟主机\x1b[0m\r\n\r\n\x1b[32mroot@demo\x1b[0m:~# '+(parent?'uptime\r\n 11:42:56  up 3 days,  load average: 0.08, 0.04, 0.01':'pwd\r\n/root')+'\r\n\x1b[32mroot@demo\x1b[0m:~# '
  shell.output[key]=btoa(String.fromCharCode(...new TextEncoder().encode(data)))
  return key
 },
 Send:async(_,t,v,k,focus,seq,text,paste)=>{
  requirePane(t,v,k)
  if(shell.active!==k||!focus)throw Error('misrouted')
  if(paste){
   await new Promise(resolve=>window.finishPaste=resolve)
   if(shell.active!==k)throw Error('cancelled')
  }
  shell.log.push([k,text,seq])
 },
 Resize:async(_,t,v,k,seq,x,y)=>{requirePane(t,v,k);shell.layout.push([x,y])},
 Next:async(_,t,v,k)=>{requirePane(t,v,k);if(!shell.output[k])await new Promise(r=>setTimeout(r,30));requirePane(t,v,k);const Data=shell.output[k];delete shell.output[k];return {Data,Sequence:1}},
 Close:async()=>{shell.closed++}
 },FileDesk:{
 Propose:async(id,t,r)=>{
 if(r.Op==='bin'&&t==='session'&&id==='1'&&r.Path==='/root/YamiVPS')return {Trash:window.held?[window.held]:[],Skipped:window.held?1:0,Truncated:!!window.held}
 if(r.Op==='resolve')return {Real:'/root/YamiVPS',Folder:true}
 if(r.Op==='copies')return {Version:'a'.repeat(64),Copies:applied?[{Slot:'copy',Size:18,At:1797556400000}]:null}
 if(t!=='session'||id!=='1'||!r.Path.startsWith('/root/YamiVPS')&&r.Path!=='/root/example')throw Error('目标有误')
 if(r.Op==='rollback'&&r.Slot!=='copy')throw Error('invalid copy')
 const v={...r,Old:body,New:r.Op==='rollback'?'示例内容\n第二行':r.Text,Version:'a'.repeat(64),Hash:'b'.repeat(64),Size:25,Until:Date.now()+90000,Verify:true}
 if(r.Op==='restore'&&r.Slot!==window.held?.Slot)throw Error('invalid restore')
 if(['restore','quarantine'].includes(r.Op))v.RecoveryID='abcd'.repeat(8)
 if(['restore','quarantine'].includes(r.Op))v.Quarantine='/root/YamiVPS/.yv-quarantine/'+'f'.repeat(32)+'-'+'e'.repeat(64)+'/说明.txt'
 if(r.Op!=='preview'){v.Ticket='ticket';pending=v}
 return v
 },
 Cancel:async()=>{pending=null},
 Apply:async(id,t,k)=>{if(k!==pending?.Ticket)throw Error('stale')
 if(pending.Op==='quarantine'&&window.testSyncFailure){
  pending=null;throw Error('存储读写或同步失败，结果待核对。隔离区可能留有空槽，请核对原目录和隔离区，勿重复提交。')
 }
 if(pending.Op==='quarantine')window.held={RecoveryID:pending.RecoveryID,Name:'说明.txt',Slot:'f'.repeat(32)+'-'+'e'.repeat(64),At:Date.now(),Size:25}
 else if(pending.Op==='restore')window.held=null
 else {body=pending.New;applied++}
 pending=null},
 Recent:async()=>['已核实','确认未提交','结果未知'].map((State,i)=>({ID:'attempt'+i,At:Date.now(),State,...(i===2?{Op:'恢复至原位置',Detail:'存储读写或同步失败',RecoveryID:'abcd'.repeat(8)}:{Op:'备份并替换'})}))
 },Management:{
 Save:async p=>{if('Password' in p||'Pin' in p)throw Error('unexpected field')
 state.Hosts.push({...p,ID:'1',Name:'演示主机'},{...p,ID:'2',Name:'第二台主机',Address:'192.0.2.50',User:'viewer'});return '1'},
 Connect:async(id,root)=>{if((id==='1')!==root||state.Active||state.Sessions.some(x=>x.ID===id))throw Error('wrong role or session')
 const Until=Date.now()+600000
 state.Sessions.push({ID:id,Instance:'instance'+id,Until})
 Object.assign(state,{Active:id,Token:'session'+(id==='1'?'':id),Until})},
 Switch:async(from,t,id,instance)=>{
 if(from!==state.Active||t!==state.Token||id&&!state.Sessions.some(x=>x.Instance===instance&&x.ID===id))throw Error('invalid switch')
 shell.visible='';shell.active=''
 Object.assign(state,{Active:id,Token:id?'changed'+(++change):''})
 },
 CloseTab:async(id,instance)=>{
 if(!state.Sessions.some(s=>s.Instance===instance&&s.ID===id))throw Error('invalid close')
 state.Sessions=state.Sessions.filter(s=>s.ID!==id)
 if(state.Active===id)Object.assign(state,{Active:'',Token:''})
 },
 Read:async(id,token,view,dir)=>view==='files'&&window.failListing?Promise.reject(Error('无法读取')):view==='files'?{Files:{Path:dir||'/root',Rows:dir==='/root/YamiVPS'?[
 {Name:'文档',Directory:true,Mode:'drwx------'},
 ...['说明.txt','计划.md','settings.json','统计.csv'].map((Name,i)=>({Name,Bytes:412+i*2013,Mode:'-rw-------'})),
 {Name:'链接',Link:true,Mode:'Lrwxrwxrwx',Bytes:10}
 ]:dir==='/root/.ssh'?[{Name:'authorized_keys',Mode:'-rw-------',Bytes:51,Restriction:'敏感路径仅显示属性'}]:[{Name:'.ssh',Directory:true,Mode:'drwx------'},{Name:'example',Directory:true,Mode:'drwxr-xr-x'},{Name:'YamiVPS',Directory:true,Mode:'drwx------'}]}}:
 {Sample:{At:Date.now(),CPU:7+Math.abs(20*Math.sin(metricStep++)),Down:100000+metricStep*6000,Memory:32+Math.cos(metricStep)*3,Disk:30,System:'Linux · 模拟数据',Uptime:7200}},
 Status:async()=>structuredClone(state),Disconnect:async()=>Object.assign(state,{Active:'',Token:''})
 }}}
 })
 await page.goto('https://m81.test')
 const btn=name=>page.getByRole('button',{name,exact:true})
 await btn('解锁工作区').click()
 await page.getByPlaceholder('主机名或 IP 地址').fill('192.0.2.49')
 await page.getByPlaceholder('建议使用普通账户').fill('root')
 assert.equal(await page.locator('input[type=password]').count(),0)
 assert.equal(await btn('核对并连接').isDisabled(),true)
 await page.getByRole('checkbox').check()
 const fits=()=>page.locator('.manager main').evaluate(el=>el.scrollWidth<=el.clientWidth+1)
 assert.ok(await fits())
 const snap=async name=>{if(process.env.YAMI_UI_OUT&&width===1400&&scale===1)await page.screenshot({path:path.join(process.env.YAMI_UI_OUT,name+'.png')})}
 await snap('form')
 await btn('核对并连接').click()
 await page.getByText(/root 高权限会话/).waitFor()
 assert.ok(await fits())
 for(let i=0;i<12;i++)await btn('刷新').click()
 await snap('session')
 await page.locator('.failure-card').click()
 await btn('查看日志').waitFor()
 assert.equal(await page.evaluate(()=>window.operations.logs),0)
 await btn('查看日志').click()
 await page.getByText(/worker exited/).waitFor()
 await btn('每 15 秒刷新').click()
 await btn('暂停刷新').click()
 await btn('复制脱敏摘要').click()
 await btn('已复制摘要').waitFor()
 assert.ok(!(await page.evaluate(()=>window.syntheticCopy)).includes('worker exited'))
 await btn('加入本次允许名单').click()
 await btn('确认并验证 Windows Hello').click()
 await btn('重启').click()
 await btn('取消预览').click()
 assert.equal(await page.evaluate(()=>window.operations.writes),0)
 await btn('重启').click()
 await btn('确认并验证 Windows Hello').click()
 await page.getByText(/已复查目标状态/).waitFor()
 await btn('收起结果').click()
 assert.ok(await fits())
 await page.getByText(/仅显示部分结果/).waitFor()
 await snap('services')
 await btn('ssh.service ssh.service').click()
 assert.equal(await btn('重启').count(),0)
 await btn('进程').click()
 await btn('正常终止').waitFor()
 await page.getByLabel('进程排序').selectOption('memory')
 await page.getByLabel('筛选对象').fill('1154')
 await btn('sshd 1154').click()
 await btn('概览').click()
 await btn('进程').click()
 assert.equal(await page.getByLabel('筛选对象').inputValue(),'1154')
 assert.equal(await btn('正常终止').count(),0)
 await page.getByLabel('筛选对象').fill('')
 await btn('worker 1150').click()
 await snap('process')
 await btn('正常终止').click()
 await btn('取消预览').click()
 await btn('Docker').click()
 await btn('gateway '+'a'.repeat(64)).click()
 assert.ok(await fits())
 await snap('docker')
 await btn('加入本次允许名单').click()
 await btn('确认并验证 Windows Hello').click()
 await btn('重启').waitFor()
 await page.getByRole('button',{name:/清空本次名单/}).click()
 await btn('gateway '+'a'.repeat(64)).click()
 await btn('加入本次允许名单').waitFor()
 assert.equal(await page.evaluate(()=>window.operations.writes),1)
 assert.equal(await page.evaluate(()=>window.operations.logs),1)
 const counts=()=>page.evaluate(()=>[window.operations.writes,window.operations.checks,window.operations.inspections.length])
 const before=await counts()
 await btn('日志').click()
 await btn('服务日志').waitFor()
 await btn('查看日志').waitFor()
 assert.equal(await page.evaluate(()=>window.operations.logs),1)
 assert.equal(await btn('加入本次允许名单').count(),0)
 await btn('查看日志').click()
 await page.getByText(/worker exited/).waitFor()
 await page.getByLabel('筛选日志').fill('not found')
 await page.getByText('当前筛选无匹配').waitFor()
 await page.getByLabel('筛选日志').fill('')
 await btn('每 15 秒刷新').click()
 await btn('容器日志').click()
 await btn('gateway '+'a'.repeat(64)).waitFor()
 assert.equal(await page.getByText(/worker exited/).count(),0)
 assert.equal(await page.evaluate(()=>window.operations.logs),2)
 await page.getByLabel('日志范围').selectOption('15')
 await btn('查看日志').click()
 await page.getByText(/worker exited/).waitFor()
 assert.ok(await fits())
 await snap('logs')
 assert.deepEqual(await counts(),before)
 await btn('网络与系统').click()
 await page.getByText('eth0').waitFor()
 await snap('interfaces')
 await btn('监听端口').click()
 await page.getByText('同 SSH 目标端口').waitFor()
 await page.getByText('不可见',{exact:true}).waitFor()
 await snap('listeners')
 await page.getByLabel('协议筛选').selectOption('UDP')
 assert.equal(await btn('拟定计划').count(),1)
 await page.getByLabel('协议筛选').selectOption('全部')
 await page.getByLabel('筛选端口').fill('sshd')
 assert.ok(await fits())
 const here=await counts()
 await btn('拟定计划').click()
 await btn('生成本地计划').click()
 await page.getByText(/与当前 SSH 目标端口相同/).waitFor()
 await snap('plan')
 await page.getByLabel('端口',{exact:true}).fill('65536')
 assert.ok(await btn('生成本地计划').isDisabled())
 assert.equal(await page.getByText(/与当前 SSH 目标端口相同/).count(),0)
 for(const action of ['shutdown','reboot']){
  await page.getByLabel('拟议操作').selectOption(action)
  await btn('生成本地计划').click()
  await page.getByText(/需先确认业务维护窗口/).waitFor()
  assert.equal(await btn('确认并验证 Windows Hello').count(),0)
 }
 assert.deepEqual(await counts(),here)
 await btn('防火墙').click()
 await page.getByText('input',{exact:true}).first().waitFor()
 assert.ok(await fits())
 await snap('firewall')
 await page.evaluate(()=>{window.denyNft=true})
 await btn('刷新').click()
 await page.getByText(/无权读取/).waitFor()
 assert.equal(await page.locator('.net table').count(),0)
 await btn('变更计划').click()
 assert.equal(await page.getByLabel('拟议操作').inputValue(),'deny')
 assert.deepEqual(await page.evaluate(()=>window.operations.inspections),['interfaces','listeners','firewall','firewall'])
 assert.equal(await page.evaluate(()=>window.operations.writes),1)
 await btn('概览').click()
 await btn('终端').click()
 await btn('核对并开启终端').waitFor()
 const shell=()=>page.evaluate(()=>window.testShell)
 assert.equal((await shell()).opened,0)
 await btn('核对并开启终端').click()
 await btn('终端 1 输入中').waitFor()
 await page.waitForFunction(()=>document.querySelector('.grid-shell .xterm-rows')?.innerText.includes('root@demo'))
 assert.ok(await fits())
 assert.equal((await shell()).log.length,0)
 assert.equal((await shell()).external,0)
 assert.notEqual(await page.title(),'test-untrusted')
 await page.keyboard.type('ab')
 await page.waitForFunction(()=>window.testShell.log.length===2)
 await btn('添加分屏').click()
 await btn('终端 2 输入中').waitFor()
 await page.waitForFunction(()=>document.querySelectorAll('.grid-shell .xterm-rows')[1]?.innerText.includes('root@demo'))
 await page.keyboard.type('z')
 await page.waitForFunction(()=>window.testShell.log.length===3)
 assert.deepEqual((await shell()).log,[['pty1','a',1],['pty1','b',2],['pty2','z',1]])
 assert.ok((await shell()).layout.length>=2)
 assert.ok(await fits())
 await snap('split')
 await page.evaluate(()=>window.dispatchEvent(new Event('blur')))
 await page.keyboard.type('q')
 assert.equal((await shell()).log.length,3)
 await btn('概览').click()
 await page.keyboard.type('q')
 assert.equal((await shell()).visible,'')
 assert.equal((await shell()).log.length,3)
 await btn('文件目录').click()
 await btn('example').waitFor()
 await (await btn('进入 .ssh').isVisible()?btn('进入 .ssh'):btn('.ssh')).click()
 await btn('authorized_keys').click()
 await page.getByText('敏感路径仅显示属性').waitFor()
 assert.ok(await btn('预览').isDisabled())
 assert.ok(await btn('下载').isDisabled())
 await btn('上级目录').click()
 await btn('example').waitFor()
 assert.ok(await btn('上传').isEnabled())
 assert.equal(await btn('隔离区').count(),0)
 await btn('YamiVPS').click()
 await btn('链接').click()
 assert.equal(await btn('预览').count(),0)
 await btn('查看实际位置').click()
 await page.locator('.file-inspector code').filter({hasText:'/root/YamiVPS'}).waitFor()
 await btn('打开此位置').click()
 await btn('说明.txt').waitFor()
 await page.getByLabel('筛选文件').fill('说明')
 assert.equal(await btn('计划.md').count(),0)
 await btn('文件目录').click()
 await btn('概览').click()
 await btn('文件目录').click()
 assert.equal(await page.getByLabel('筛选文件').inputValue(),'说明')
 await btn('说明.txt').click()
 await page.getByLabel('筛选文件').fill('')
 await btn('预览').click()
 await btn('编辑文本').waitFor()
 assert.ok(await fits())
 assert.ok(await page.locator('.file-inspector').evaluate(e=>Math.abs(e.clientHeight-document.querySelector('.desk .items').clientHeight)<4))
 await snap('files')
 for (const action of ['复制','重命名','移动']){
  await btn(action).click()
  if(action==='移动'){
   assert.ok(await btn('核对目标').isDisabled())
   await btn('文档').click()
  }else{
   await page.getByLabel('新文件名').fill('计划.md')
   assert.ok(await btn('核对目标').isDisabled())
   await page.getByLabel('新文件名').fill('整理.txt')
  }
  assert.ok(await fits())
  if(action==='移动')await snap('move875')
  await btn('核对目标').click()
  await page.getByText(action==='移动'?'/root/YamiVPS/文档/说明.txt':'/root/YamiVPS/整理.txt',{exact:true}).waitFor()
  await btn('确认并验证 Windows Hello').waitFor()
  await btn('返回').click()
  await btn('核对目标').waitFor()
  await btn('返回').click()
 }
 await btn('移入隔离区').click()
 await page.getByText('隔离位置',{exact:true}).waitFor()
 assert.ok(await fits())
 await page.getByText('abcd'.repeat(8),{exact:true}).waitFor()
 await snap('move-review')
 await page.evaluate(()=>window.dispatchEvent(new Event('blur')))
 await page.getByText(/窗口已离开前台/).waitFor()
 assert.equal(await btn('确认并验证 Windows Hello').count(),0)
 await btn('移入隔离区').click()
 await btn('返回').click()
 assert.ok(!await page.evaluate(()=>window.held))
 await page.evaluate(()=>window.testSyncFailure=true)
 await btn('移入隔离区').click()
 await btn('确认并验证 Windows Hello').click()
 await page.getByText(/同步失败.*留有空槽.*恢复编号 abcd/).waitFor()
 await page.evaluate(()=>window.testSyncFailure=false)
 await btn('移入隔离区').click()
 await btn('确认并验证 Windows Hello').click()
 await page.getByText(/已移入本目录/).waitFor()
 await btn('隔离区').click()
 await btn('预览恢复 说明.txt').waitFor()
 assert.ok(await fits())
 await page.getByText(/已跳过 1 个空槽/).waitFor()
 await page.getByText(/列表不完整/).waitFor()
 await page.getByText(/恢复编号 abcd/).waitFor()
 await snap('quarantine')
 await btn('预览恢复 说明.txt').click()
 await btn('确认并验证 Windows Hello').click()
 await page.getByText(/已恢复到原位置/).waitFor()
 await btn('隔离区').click()
 await page.getByText(/当前目录暂无隔离文件/).waitFor()
 await btn('返回目录').click()
 await btn('说明.txt').click()
 await btn('预览').click()
 await btn('编辑文本').click()
 await page.getByLabel('文本内容').fill('示例内容\n本次修改')
 await btn('概览').click()
 await btn('查看差异').click()
 await page.getByText('本次修改',{exact:true}).waitFor()
 assert.ok(await fits())
 await snap('diff')
 await btn('返回').click()
 await btn('查看差异').click()
 await btn('确认并验证 Windows Hello').click()
 await btn('说明.txt').click()
 await btn('历史版本').click()
 await page.getByText(/最多保留 20 份/).waitFor()
 assert.ok(await fits())
 await snap('copies')
 await page.getByText('恢复此版本').click()
 await page.evaluate(()=>window.failListing=true)
 await btn('确认并验证 Windows Hello').click()
 await page.getByText(/已回读核实.*目录刷新失败/).waitFor()
 await page.evaluate(()=>window.failListing=false)
 await btn('操作记录').click()
 for(const [i,text] of ['已核实','确认未提交','结果未知'].entries()){
  const item=page.locator('.file-inspector article').filter({hasText:text})
  await item.waitFor()
  assert.ok((await item.innerText()).includes('记录号 attempt'+i))
  if(i===2){assert.match(await item.innerText(),/恢复编号 abcd/);assert.match(await item.innerText(),/同步失败/);assert.match(await item.innerText(),/空槽/)}
  assert.equal(await item.locator('button').count(),0)
 }
 await btn('新建目录').click()
 await page.getByLabel('目录名称').fill('资料')
 await btn('预览位置').click()
 await btn('返回').click()
 await page.getByRole('button',{name:/^终端\s*2$/}).click()
 await btn('终端 1 暂停输入').click()
 await btn('终端 1 输入中').waitFor()
 assert.equal((await shell()).opened,2)
 await page.keyboard.press('Enter')
 await page.waitForFunction(()=>window.testShell.log.length===4)
 assert.deepEqual((await shell()).log[3],['pty1','\r',3])
 const cdp=await page.context().newCDPSession(page)
 await cdp.send('Input.imeSetComposition',{text:'zhong',selectionStart:5,selectionEnd:5})
 await cdp.send('Input.dispatchKeyEvent',{type:'char',text:'中文'})
 await page.waitForFunction(()=>window.testShell.log.length===5)
 assert.deepEqual((await shell()).log[4],['pty1','中文',4])
 await cdp.send('Input.imeSetComposition',{text:'late',selectionStart:4,selectionEnd:4})
 await page.evaluate(()=>window.dispatchEvent(new Event('blur')))
 await cdp.send('Input.dispatchKeyEvent',{type:'char',text:'迟到'})
 assert.equal((await shell()).log.length,5)
 for(const reason of ['window','pane']){
  await btn('终端 1 暂停输入').click()
  await btn('终端 1 输入中').waitFor()
  await page.locator('.grid-shell .viewport').first().evaluate(el=>el.fixturePaste())
  await page.waitForFunction(()=>!!window.finishPaste)
  await page.evaluate(reason=>{
   if(reason==='window'){
    window.dispatchEvent(new Event('blur'))
    window.dispatchEvent(new Event('focus'))
   }else document.querySelectorAll('.shell-title button')[2].focus()
  },reason)
  assert.equal((await shell()).lastFocus,reason==='window'?'@window':'')
  await page.evaluate(()=>{window.finishPaste();delete window.finishPaste})
  await page.getByText(/未自动重发/).waitFor()
  assert.equal((await shell()).log.length,5)
 }
 await btn('终端 1 暂停输入').click()
 await btn('终端 1 输入中').waitFor()
 await page.locator('.grid-shell .viewport').first().evaluate(el=>el.fixturePaste())
 await page.waitForFunction(()=>!!window.finishPaste)
 await page.evaluate(()=>{
  window.previewOpen=true
  window.dispatchEvent(new Event('blur'))
  window.dispatchEvent(new Event('focus'))
  window.previewOpen=false
  window.finishPaste();delete window.finishPaste
 })
 await page.getByText(/已发送到终端 1/).waitFor()
 assert.deepEqual((await shell()).log.slice(5),[['pty1','fixture',7]])
 await btn('关闭终端 2').click()
 if(await page.getByTitle('展开服务器栏').isVisible())await page.getByTitle('展开服务器栏').click()
 await page.locator('.hostlist button').nth(1).click()
 await page.locator('.summary').waitFor()
 assert.equal((await shell()).closed,1)
 assert.equal(await page.locator('.grid-shell').isVisible(),false)
 assert.equal(await page.getByPlaceholder('主机名或 IP 地址').count(),0)
 assert.ok((await page.locator('.summary').innerText()).includes('192.0.2.50'))
 assert.equal((await shell()).log.length,6)
 await btn('核对并连接').click()
 await page.getByText('viewer@192.0.2.50 · 22',{exact:true}).last().waitFor()
 await btn('首页').click()
 await page.locator('.dashboard').waitFor()
 assert.equal(await page.locator('.inventory button').count(),2)
 await snap('workspace')
 await btn('添加服务器').click()
 await page.getByPlaceholder('主机名或 IP 地址').fill('192.0.2.60')
 await page.getByRole('tab',{name:'演示主机'}).click()
 await btn('终端 1 暂停输入').waitFor()
 assert.equal((await shell()).opened,2)
 await page.keyboard.type('x')
 assert.equal((await shell()).log.length,6)
 await btn('关闭标签 第二台主机').click()
 await btn('确认断开').click()
 assert.equal(await page.getByRole('tab').count(),1)
 await btn('新建主机标签').click()
 assert.equal(await page.getByPlaceholder('主机名或 IP 地址').inputValue(),'192.0.2.60')
 await page.getByRole('tab',{name:'演示主机'}).click()
 await btn('断开').click()
 await btn('确认断开').click()
 await btn('核对并连接').waitFor()
 assert.equal(await page.getByRole('checkbox').isChecked(),false)
 await page.getByTitle('锁定工作区').click()
 await btn('解锁工作区').waitFor()
 assert.equal(await page.locator('.manager').count(),0)
 await btn('解锁工作区').click()
 await page.locator('.dashboard').waitFor()
 assert.equal(await page.locator('.inventory button').count(),2)
 if(await page.getByTitle('展开服务器栏').isVisible())await page.getByTitle('展开服务器栏').click()
 const frame=await page.locator('header.frame').elementHandle()
 const side=await page.locator('.layout>aside').elementHandle()
 const topnav=await page.locator('.main>.tabs').elementHandle()
 const checkShell=async()=>{
   for(const el of [frame,side,topnav])assert.ok(await el.evaluate(n=>n.isConnected&&n.clientHeight>0))
   assert.equal(await page.locator('.layout>aside').count(),1)
   assert.equal(await page.locator('.manager aside').count(),0)
   await btn('命令库').waitFor()
   await btn('历史分析').waitFor()
   assert.equal(await page.getByText('监控总览',{exact:true}).count(),0)
 }
 await checkShell()
 await snap('home-saved')
 await page.getByLabel('搜索所有主机').fill('192.0.2.50')
 assert.equal(await page.locator('.hostlist button').count(),1)
 await page.locator('.hostlist button').first().click()
 await page.locator('.summary').waitFor()
 await checkShell()
 assert.equal(await page.getByLabel('搜索所有主机').inputValue(),'192.0.2.50')
 // Only the name and group inputs exist, inside the closed details.
 assert.equal(await page.locator('.summary input').count(),2)
 assert.equal(await page.locator('.summary input:visible').count(),0)
 assert.equal(await page.getByPlaceholder('主机名或 IP 地址').count(),0)
 assert.equal(await page.evaluate(async()=> (await window.go.main.Management.Status()).Active),'')
 await page.getByLabel('搜索所有主机').fill('')
 await snap('host-summary')
 await page.locator('aside .fleetEntry').first().click()
 await page.locator('.dashboard').waitFor()
 await checkShell()
 await page.keyboard.press('Control+k')
 await page.locator('.dialog').waitFor()
 await page.keyboard.type('192.0.2.50')
 await page.keyboard.press('Enter')
 await page.locator('.summary').waitFor()
 await checkShell()
 await btn('首页').click()
 await page.locator('.dashboard').waitFor()
 await page.locator('.hostlist button').nth(1).dblclick()
 await btn('断开').waitFor()
 await page.getByRole('button',{name:'历史分析'}).click()
 await page.locator('.perf').getByText('管理主机在连接期间每 3 秒采样一次',{exact:false}).waitFor()
 assert.equal(await page.evaluate(()=>window.historyID),'2')
 await snap('managed-history')
 await btn('关闭对话框').click()
 await page.getByRole('button',{name:'事件中心'}).click()
 await page.locator('.eventPane').getByText('演示主机',{exact:false}).last().waitFor()
 await page.getByLabel('告警范围').selectOption('2')
 await btn('定期探测').click()
 await page.getByText('暂时只用于持续监控档案',{exact:false}).waitFor()
 await btn('关闭对话框').click()
 await btn('首页').click()
 const card=page.locator('.inventory button').filter({hasText:'第二台主机'})
 await card.getByText('CPU 12.3%　内存 56.0%　磁盘 —').waitFor()
 await card.getByText('2 条告警').waitFor()
 await snap('managed-readings')
 await page.locator('.hostlist button').nth(1).click()
 await btn('断开').waitFor()
 await btn('断开').click()
 await btn('确认断开').click()
 await btn('核对并连接').waitFor()
 await page.evaluate(()=>{window.testMonitor=true})
 await btn('首页').click()
 await page.locator('.inventory button').nth(2).waitFor()
 assert.equal(await page.locator('.inventory button').count(),3)
 await page.locator('.inventory button').filter({hasText:'监控测试机'}).getByText(/CPU 24\.0%/).waitFor()
 await page.locator('.tabs').getByRole('button',{name:'持续监控'}).click()
 await page.locator('.fleet h1').filter({hasText:'持续监控'}).waitFor()
 await checkShell()
 await page.locator('.hostlist button').nth(1).click()
 await page.locator('.summary').waitFor()
 await checkShell()
 assert.equal(await page.locator('.fleet').count(),0)
 assert.equal(await page.evaluate(async()=> (await window.go.main.Management.Status()).Active),'')
 await btn('首页').click()
 await page.locator('.dashboard').waitFor()
 await snap('mixed')
 assert.deepEqual(errors,[])
 await page.close()
 console.log(width,height,scale,'PASS')
 }
 }finally{await b.close()}
})().catch(e=>{console.error(e);process.exitCode=1})
