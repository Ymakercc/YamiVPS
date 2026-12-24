// Balanced mode with local fixtures only. This harness has no access to a Wails backend.
const {chromium}=require('playwright')
const path=require('node:path'),assert=require('node:assert/strict')
;(async()=>{
 const b=await chromium.launch({headless:true,executablePath:process.env.YAMI_CHROME||undefined})
 try{
 for(const [width,height] of [[920,600],[1400,900]]){
 const page=await b.newPage({viewport:{width,height}})
 const root=path.join(__dirname,'..','frontend','dist'),errors=[]
 page.setDefaultTimeout(6500)
 page.on('pageerror',e=>errors.push(e.message))
 await page.route('**/*',r=>{
  const u=new URL(r.request().url())
  if(u.hostname!=='m90.test')return r.abort()
  return r.fulfill({path:path.join(root,u.pathname==='/'?'index.html':u.pathname)})
 })
 await page.addInitScript(()=>{
  const listen=HTMLElement.prototype.addEventListener
  HTMLElement.prototype.addEventListener=function(type,fn,...rest){
   if(type==='paste'&&rest[0]===true)this.fixturePaste=text=>fn({isTrusted:true,preventDefault(){},stopImmediatePropagation(){},clipboardData:{getData:()=>text}})
   return listen.call(this,type,fn,...rest)
  }
  const t=window.fixture={locked:true,held:false,calls:[],shell:{},pane:null,view:'',focus:'',serial:0,rev:0}
  const log=(...a)=>t.calls.push(a.join(' '))
  const s={ID:'1',Instance:'i1',Until:0,Relaxed:true,HasSudo:true,Admin:false,Terminals:0}
  t.session=s
  const token=()=>'token'+t.serial
  const need=k=>{if(t.locked||k!==token())throw Error('stale')}
  const settings={Mode:'balanced',Timeout:10,Heartbeat:20,Retries:5,Idle:15,HistoryDays:30,Font:13,Scrollback:2000,Side:242,Tools:236,Split:50,Graph:86,Accent:'iris'}
  const host={ID:'1',Name:'演示主机',Group:'',Address:'192.0.2.49',Port:22,User:'viewer',Method:'agent',Identity:'SHA256:x',SOCKS:false,ProxyPort:0,Fingerprint:'SHA256:pin',Blocked:false}
  let connected=true,file=null
  const row=()=>({Key:'web.service',Name:'web.service',Target:'web.service',State:'active',Health:'success',Policy:'enabled',Detail:'running',Allowed:false,...(s.Admin?{Actions:['restart','stop','reload'],Reason:''}:{Actions:[],Reason:'需要管理员权限',Elevate:['restart','stop','reload']})})
  window.runtime={EventsOn(){},EventsEmit(){}}
  window.go={main:{Backend:{
   Unlock:async()=>{log('unlock');t.locked=false;t.held=false},
   Lock:async()=>{log('lock');t.locked=true;t.held=false;connected=false},
   LockScreen:async()=>{log('screen');t.locked=true;t.held=true;t.serial++;t.rev=0;t.view='';s.Admin=false},
   Touch(){},Keys:async()=>['SHA256:x'],StaleTransfers:async()=>[],Backups:async()=>[],
   ExportPortable:async()=>{log('export');return 'YamiVPS-20280101.yvx'},CancelPortable:async()=>{log('forget')},
   PreviewPortable:async()=>({Ticket:'file1',Managed:3,Hosts:1,Bills:1,Same:2,Different:1}),
   ImportPortable:async k=>{log('import',k);return {Managed:3,Hosts:1,Bills:1}},
   SavePreferences:async p=>{log('save',p.Mode,p.Idle);Object.assign(settings,p)},
   DesktopState:async()=>t.locked?{Locked:true,Held:t.held}:{Locked:false,Settings:{...settings},Hosts:[],Tabs:{},Trust:{},History:[]},
   FleetSnapshot:async()=>({Locked:t.locked,Current:'',Rows:[]})
  },Management:{
   Status:async()=>{if(t.locked)throw Error('locked');return {Hosts:[host],Sessions:connected?[{...s,Terminals:t.pane?1:0}]:[],Active:connected?'1':'',Token:connected?token():'',Pending:false}},
   Read:async(i,k,view,dir)=>{need(k);if(view==='overview'){t.samples=(t.samples||0)+1;t.sampling=true;await new Promise(r=>setTimeout(r,t.delay||0));t.sampling=false}need(k);return view==='files'?{Files:{Path:dir||'/home/viewer',Rows:dir?[{Name:'说明.txt',Bytes:10,Mode:'-rw-------'},{Name:'.env',Bytes:10,Mode:'-rw-------',Sensitive:true},{Name:'compose.yml',Bytes:10,Mode:'-rw-r--r--'},{Name:'sshd_config',Bytes:10,Mode:'-rw-r--r--'}]:[{Name:'YamiVPS',Directory:true,Mode:'drwx------'}]}}:{Sample:{At:Date.now(),CPU:9,Memory:30,Disk:20,Down:1,Up:1,System:'Linux',Uptime:7200}}},
   SetAdmin:async(i,k,on)=>{need(k);log('admin',on);s.Admin=on;t.serial++;t.rev=0;t.view=''},
   Connect:async()=>{log('connect');connected=true;t.serial++},Switch:async()=>{},CloseTab:async()=>{connected=false}
  },OpsDesk:{
   List:async(i,k)=>{need(k);return {Rows:[row()],Truncated:false,Grants:0}},
   Elevate:async(i,k,key,action)=>{need(k);log('elevate',action);s.Admin=true;t.serial++;t.rev=0;t.view=''
    await new Promise(r=>setTimeout(r,1600)) // the page learns the new token first
    return {Token:token(),Applied:true,Result:{ID:'0123456789ab',Code:'verified',Message:'已复查目标状态',After:''}}},
   Review:async(i,k,key,action)=>{need(k);log('review',action);return {Ticket:'x',Name:key,Target:key,Label:action,Until:Date.now()+90000,Verify:false,Confirm:action!=='reload'}},
   Apply:async(i,k)=>{need(k);log('apply');return {ID:'ab0123456789',Code:'verified',Message:'第二次已复查',After:''}},
   Cancel:async()=>{},Recent:async()=>[]
  },FileDesk:{
   Site:async(i,k,r)=>{need(k);log('site',r.Op);const on=t.site!==false,at='/etc/nginx/conf.d/web.conf'+(on?'':'.disabled')
    if(r.Op==='siteList')return {Sites:[{Path:at,Link:'',Enabled:on,Loaded:on,Fixed:false}],Broken:'',Running:true,Folder:'/etc/nginx/conf.d'}
    if(r.Op==='siteRead')return {Path:r.Path,Body:'server {\n    listen 80;\n}\n',Version:'v',Locked:'',Copies:[]}
    return file={...r,Ticket:'s',Old:'server {\n    listen 80;\n}\n',New:r.Text||'',Until:Date.now()+90000,Verify:false,Confirm:r.Op!=='siteReload'}},
   Compose:async(i,k,r)=>{need(k);log('compose',r.Op)
    if(r.Op==='composeCheck'){if(r.Text.includes('['))throw Error('第 1 行：语法不正确');return {Warnings:['TAG']}}
    const up=t.up!==false
    if(r.Op==='composeList')return {Projects:[{Name:'blog',Folder:'/srv/blog',Update:'',Reason:'',Caution:'',Actions:up?['composeStop','composeRestart']:['composeStart'],Files:['/srv/blog/compose.yaml'],Env:['/srv/blog/.env'],Containers:[{Name:'blog-web-1',Service:'web',State:up?'running':'exited',Health:'',Image:'nginx',Ports:'',Caution:'',Reason:''}]}]}
    return file={...r,Ticket:'c',Until:Date.now()+90000,Verify:r.Op==='composeUpdate',Confirm:r.Op!=='composeStart',Steps:[{Service:'web',Image:'nginx',Before:'nginx',Change:'',Build:false}]}},
   Propose:async(i,k,r)=>{need(k);log('propose',r.Op);if(r.Op==='preview')return {...r,Old:'a\nb',Size:3,Version:'v',Hash:'h',Locked:r.Path.endsWith('sshd_config')?'SSH 配置在此仅供查看':''};if(r.Op==='folder')r={...r,Op:'batch',Files:3,Overwrites:1,Names:['site/a.css']};file={...r,Ticket:'f',Old:'a\nb',New:r.Text,Size:10,Offset:0,Until:Date.now()+90000,Hash:'h',Version:'v',Verify:false,Confirm:!['mkdir','upload','download'].includes(r.Op)};return file},
   Apply:async(i,k)=>{need(k);log('commit',file.Op);if(file.Op==='siteDisable')t.site=false;if(file.Op==='siteEnable')t.site=true;if(file.Op==='composeStop')t.up=false;if(file.Op==='composeStart')t.up=true},Cancel:async()=>{log('cancel')},Progress:async()=>-1,Recent:async()=>[]
  },ShellDesk:{
   Page:async(i,k,n,show)=>{need(k);if(n<=t.rev)throw Error('revision');t.rev=n;t.focus='';return t.view=show?'view'+n+k:''},
   Attach:async(i,k,v)=>{need(k);if(v!==t.view)throw Error('view');log('attach');if(!t.pane)return [];t.pane.at=0;return [{Key:'pty1',Name:'终端 1',Sent:t.pane.sent,Received:t.pane.received,Layout:t.pane.layout}]},
   Focus:async(i,k,v,key,n)=>{need(k);if(key)t.focus='f'+n;else t.focus='';return t.focus},
   Open:async(i,k,v)=>{need(k);log('open');t.pane={out:['$ kept output\r\n'],at:0,sent:0,received:0,layout:0};return 'pty1'},
   Next:async(i,k,v,key)=>{need(k);if(t.pane.at>=t.pane.out.length)await new Promise(r=>setTimeout(r,30));need(k);if(v!==t.view)throw Error('view');const p=t.pane;if(p.at>=p.out.length)return {Data:'',Sequence:0};return {Data:btoa(p.out[p.at++]),Sequence:++p.received}},
   Send:async(i,k,v,key,f,seq,text,paste)=>{need(k);if(f!==t.focus||seq!==t.pane.sent+1)throw Error('focus');t.pane.sent=seq;log('send',JSON.stringify(text),paste);if(paste&&text.includes('\n'))log('native-paste')},
   Resize:async(i,k,v,key,seq)=>{need(k);if(seq<=t.pane.layout)throw Error('layout');t.pane.layout=seq},
   Close:async()=>{log('close');t.pane=null}
  }}}
 })
 const btn=name=>page.getByRole('button',{name,exact:true})
 const calls=()=>page.evaluate(()=>window.fixture.calls)
 const clear=()=>page.evaluate(()=>{window.fixture.calls=[]})
 const snap=async name=>{if(process.env.YAMI_UI_OUT&&width===1400)await page.screenshot({path:path.join(process.env.YAMI_UI_OUT,name+'.png')})}
 const fits=async()=>assert.ok(await page.locator('.manager main').last().evaluate(el=>el.scrollWidth<=el.clientWidth+1))
 await page.goto('https://m90.test')
 await btn('解锁工作区').click()
 await page.getByText('锁定时保持连接').waitFor()
 // A click during an overview sample opens the page when the sample ends.
 const chosen=name=>page.waitForFunction(n=>document.querySelector('nav button.chosen')?.textContent.trim()===n&&!document.querySelector('nav button.waiting'),name)
 const sampling=()=>page.waitForFunction(()=>window.fixture.sampling)
 const clicks=Number(process.env.YAMI_UI_CLICKS||4)
 await page.evaluate(ms=>{window.fixture.delay=ms},clicks>4?1000:250)
 for(let i=0;i<clicks;i++){
  if(i)await btn('概览').click()
  await sampling()
  await btn('磁盘').click()
  await btn('进程').click()
  assert.equal(await page.locator('nav button.waiting').innerText(),'进程')
  await chosen('进程')
 }
 // Choosing the overview again takes the click back.
 await btn('概览').click();await sampling()
 await btn('进程').click();await btn('概览').click()
 await page.waitForFunction(()=>!window.fixture.sampling)
 await chosen('概览')
 // A lock forgets it.
 await page.evaluate(()=>{window.fixture.delay=900});await sampling()
 await btn('进程').click()
 await page.getByTitle('锁定工作区').click()
 await page.waitForTimeout(1000)
 await page.evaluate(()=>{window.fixture.delay=0})
 await btn('解锁工作区').click()
 await page.getByText('锁定时保持连接').waitFor()
 await chosen('概览')
 await clear()
 // One prompt restarts a service while administrator mode is off.
 await btn('服务状态').click()
 await btn('重启').click()
 await page.getByText(/请在 Windows Hello 中核对/).waitFor()
 await page.getByText(/已复查目标状态/).waitFor()
 await btn('退出管理员模式').waitFor()
 assert.deepEqual((await calls()).filter(c=>/elevate|review|apply|admin/.test(c)),['elevate restart'])
 assert.equal(await page.getByText(/允许名单/).count(),0)
 await fits();await snap('elevated')
 // With it on, the page adds no preview of its own.
 await btn('重启').click()
 await page.getByText(/第二次已复查/).waitFor()
 assert.deepEqual((await calls()).filter(c=>/review|apply/.test(c)),['review restart','apply'])
 // Terminals stay available with administrator mode on.
 await btn('终端').click()
 await btn('核对并开启终端').click()
 await btn('终端 1 输入中').waitFor()
 const viewport=page.locator('.grid-shell .viewport')
 await viewport.evaluate(el=>el.fixturePaste('uptime'))
 await page.waitForFunction(()=>window.fixture.calls.includes('send "uptime" true'))
 await page.keyboard.type('x')
 await page.waitForFunction(()=>window.fixture.calls.includes('send "x" false'))
 await viewport.evaluate(el=>el.fixturePaste('a\nb'))
 await page.waitForFunction(()=>window.fixture.calls.includes('native-paste'))
 // Administrator mode off, the page and the terminal remain.
 await btn('退出管理员模式').click()
 await btn('管理员模式').waitFor()
 await btn('终端 1 暂停输入').waitFor()
 await page.waitForTimeout(400)
 await btn('终端 1 暂停输入').click()
 await btn('终端 1 输入中').waitFor()
 assert.ok(!(await calls()).includes('close'))
 // The lock screen shows that connections continue. Content returns after it.
 await clear()
 await page.getByTitle('锁定工作区').click()
 await page.getByText(/仍在运行/).waitFor()
 assert.equal(await page.locator('.manager').count(),0)
 await snap('locked')
 await page.waitForTimeout(1300)
 assert.deepEqual((await calls()).filter(c=>/lock|screen|close/.test(c)),['screen'])
 await btn('解锁工作区').click()
 await btn('终端 1').click()
 await page.waitForFunction(()=>document.querySelector('.grid-shell .xterm-rows')?.innerText.includes('kept output'))
 await btn('终端 1 暂停输入').click()
 await btn('终端 1 输入中').waitFor()
 await page.keyboard.type('y')
 await page.waitForFunction(()=>window.fixture.calls.includes('send "y" false'))
 assert.ok(!(await calls()).some(c=>/open|close/.test(c)))
 await fits();await snap('restored')
 // Daily file work has no preview. Replacing text still shows the difference.
 await clear()
 await btn('文件目录').click()
 await btn('YamiVPS').click()
 await btn('说明.txt').waitFor()
 await btn('上传').click()
 await page.getByText(/已回读核实/).waitFor()
 await btn('上传文件夹').click()
 await page.getByText(/已上传并核实 3 个文件，覆盖的 1 个已备份/).waitFor()
 // Nothing of a sensitive file is read before the click.
 await btn('.env').click()
 await page.getByText(/点击「显示内容」后才会读取/).waitFor()
 assert.equal((await calls()).filter(c=>c==='propose preview').length,0)
 await btn('显示内容').click()
 await btn('编辑文本').waitFor()
 await fits();await snap('sensitive')
 await btn('sshd_config').click()
 await btn('预览').click()
 await page.getByText('SSH 配置在此仅供查看').waitFor()
 assert.equal(await btn('编辑文本').count(),0)
 await btn('compose.yml').click()
 await btn('预览').click()
 await btn('编辑文本').waitFor()
 await btn('新建目录').click()
 await page.getByLabel('目录名称').fill('资料')
 await btn('新建').click()
 await page.waitForFunction(()=>window.fixture.calls.includes('commit mkdir'))
 await btn('说明.txt').click()
 await btn('移入隔离区').click()
 await page.waitForFunction(()=>window.fixture.calls.includes('commit quarantine'))
 await btn('说明.txt').click()
 await btn('预览').click()
 await btn('编辑文本').click()
 await page.getByLabel('文本内容').fill('changed')
 await btn('查看差异').click()
 await btn('核对并确认').waitFor()
 await snap('diff')
 assert.ok(!(await calls()).includes('commit replace'))
 await btn('核对并确认').click()
 await page.waitForFunction(()=>window.fixture.calls.includes('commit replace'))
 // Compose works without administrator mode. A typing error stops before any review.
 const has=(...c)=>page.waitForFunction(c=>c.every(v=>window.fixture.calls.includes(v)),c)
 await clear()
 await btn('Compose 项目').click()
 await btn('全部停止').click()
 await btn('全部启动').click()
 await btn('全部停止').waitFor()
 await has('commit composeStop','commit composeStart')
 await btn('compose.yaml').click()
 await page.getByLabel('文件内容').fill('services: [')
 await btn('检查并查看差异').click()
 await page.getByText('第 1 行：语法不正确').waitFor()
 assert.ok(!(await calls()).includes('propose replace'))
 await page.getByLabel('文件内容').fill('services: {}')
 await page.evaluate(()=>window.dispatchEvent(new Event('blur')))
 await btn('检查并查看差异').click()
 await page.getByText(/没有值，会当作空白处理：TAG/).waitFor()
 await btn('确认保存文件').click()
 await page.getByText(/更新项目后生效/).waitFor()
 await btn('关闭').click()
 await btn('只应用配置').click()
 await btn('确认并验证 Windows Hello').click()
 await page.getByText(/更新项目已完成/).waitFor()
 await fits()
 // Sites need it. Only replacing text has a page of its own.
 assert.equal(await btn('Nginx 站点').count(),0)
 await btn('管理员模式').click()
 await btn('Nginx 站点').click()
 await btn('web.conf').click()
 await btn('停用').click()
 await btn('启用').click()
 await btn('停用').waitFor()
 await btn('重载 Nginx').click()
 await has('commit siteDisable','commit siteEnable','commit siteReload')
 await page.getByText(/已采用新配置/).waitFor()
 await page.getByLabel('站点配置').fill('server {\n    listen 81;\n}\n')
 await btn('查看差异').click()
 await btn('确认保存站点').click()
 await has('commit siteEdit')
 await page.getByText(/保存站点已完成/).waitFor()
 await fits()
 await btn('退出管理员模式').click()
 await btn('管理员模式').waitFor()
 // A dropped link is explained and the page stops asking for data.
 await page.evaluate(()=>{window.fixture.session.Recovering=true})
 await page.getByText(/正在自动重连/).waitFor()
 await page.evaluate(()=>{Object.assign(window.fixture.session,{Recovering:false,Instance:'i2',Lost:1});window.fixture.serial++;window.fixture.rev=0;window.fixture.pane=null})
 await page.getByText(/主机指纹一致/).waitFor()
 // Settings.
 await page.getByTitle('设置',{exact:true}).click()
 assert.deepEqual(await page.locator('.prefgrid select').first().locator('option').allInnerTexts(),['5 分钟','15 分钟','30 分钟','60 分钟'])
 await snap('settings')
 await page.getByRole('radio',{name:/严格/}).check()
 assert.equal(await page.getByLabel(/闲置锁定/).inputValue(),'5')
 await btn('恢复默认').click()
 assert.equal(await page.getByRole('radio',{name:/严格/}).isChecked(),true)
 await btn('保存设置').click()
 await page.waitForFunction(()=>window.fixture.calls.includes('save  5'))
 // Moving to another computer. A preview is shown before anything is added.
 await page.getByTitle('设置',{exact:true}).click()
 await btn('备份与恢复').click()
 await snap('portable')
 await btn('导出文件').click()
 await page.getByText(/已导出 YamiVPS-20280101\.yvx/).waitFor()
 await btn('导入文件').click()
 await page.getByText(/将新增 3 台管理主机/).waitFor()
 await page.getByText(/1 台主机的指纹与本机记录不同/).waitFor()
 await snap('portable-review')
 await btn('取消').click()
 await btn('导入文件').click()
 await btn('确认导入').click()
 await page.getByText('导入完成',{exact:true}).waitFor()
 assert.deepEqual((await calls()).filter(c=>/^(export|import|forget)/.test(c)),['export','forget','import file1'])
 await btn('返回工作区').click()
 // Leaving everything closed is one click on the lock screen.
 await page.getByTitle('锁定工作区').click()
 await btn('断开全部并锁定').click()
 await page.getByText(/仍在运行/).waitFor({state:'detached'})
 assert.ok((await calls()).includes('lock'))
 assert.deepEqual(errors,[])
 await page.close()
 }
 console.log('balanced UI passed')
 }finally{await b.close()}
})().catch(e=>{console.error(e);process.exit(1)})
