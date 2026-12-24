// Offline production bundle with a synthetic bridge. No target, agent or Hello access.
const {chromium}=require('playwright')
const path=require('node:path'),assert=require('node:assert/strict')
;(async()=>{
 const browser=await chromium.launch({headless:true,executablePath:process.env.YAMI_CHROME||undefined})
 try {
 for (const [width,height] of [[920,600],[1400,900]]){
  const page=await browser.newPage({viewport:{width,height}})
  const errors=[]
  page.on('pageerror',e=>errors.push(e.message))
  page.setDefaultTimeout(4500)
  const root=path.join(__dirname,'..','frontend','dist')
  await page.route('**/*',r=>{
   const u=new URL(r.request().url())
   if(u.hostname!=='fixture.invalid')return r.abort()
   return r.fulfill({path:path.join(root,u.pathname==='/'?'index.html':u.pathname)})
  })
  await page.addInitScript(()=>{
   const host={Address:'192.0.2.10',User:'viewer',Method:'agent',Identity:'K1',Port:22,Fingerprint:'known',Group:'',SOCKS:false,ProxyPort:0}
   const hosts=['A','B','Missing','Root','New','Blocked'].map((ID,i)=>({...host,ID,Name:'Fixture-'+ID,
    Address:'192.0.2.'+(10+i),User:ID==='Root'?'root':'viewer',Blocked:ID==='Blocked',
    Identity:ID==='Missing'?'K2':'K1',Fingerprint:ID==='New'?'':'known'}))
   const s={Hosts:hosts,Active:'',Token:'',Sessions:[],Pending:false,RemoteUntil:Date.now()+1800000}
   const calls=window.connections=[]
   window.choices=[]
   window.localOnlyOff=()=>{s.RemoteUntil=0}
   let locked=true,n=0
   window.runtime={EventsOn(){},EventsEmit(){}}
   window.go={main:{
    Backend:{Unlock:async()=>{locked=false},Lock:async()=>{locked=true},Touch(){},Keys:async()=>['K1'],
     DesktopState:async()=>({Locked:locked,Hosts:[],Tabs:{},Trust:{},History:[]}),
     FleetSnapshot:async()=>({Locked:locked,At:Date.now(),Rows:[]})},
    FileDesk:{
     Deploy:async(id,t,r)=>{
      if(s.RemoteUntil||!s.Sessions.find(v=>v.ID===id)?.Admin||s.Token!==t)throw Error('blocked')
      const image='example/demo@sha256:'+'b'.repeat(64)
      const Helper='busybox@sha256:5b0da975d434fb4475a57a353c505122dffbe8b066b7414a3a4391e20bc41028'
      if(r.Op==='deployList')return {Images:window.prepared?[Helper,image]:[image],Volumes:['yv-demo'],Helper}
      window.lastDraft=r
      if(r.Op==='deployStack'&&r.Services.length!==2)throw Error('expected two')
      window.plan='deploy'+ ++n
      return {Ticket:window.plan,Hash:'a'.repeat(64),Until:Date.now()+90000,Summary:r.Name+' '+r.Op+' '+image}
     },
     Site:async(id,t,r)=>{
      if(s.RemoteUntil||!s.Sessions.find(v=>v.ID===id)?.Admin||s.Token!==t)throw Error('blocked')
      const site=window.site??={Body:'server {\n    listen 80;\n    server_name shop.example;\n    client_max_body_size 8m;\n    keepalive_timeout 60s;\n}\n',Enabled:true}
      const shop='/etc/nginx/sites-available/shop',api='/etc/nginx/conf.d/api.conf',at=Date.now()
      const list={Sites:[{Path:shop,Link:'/etc/nginx/sites-enabled/shop',Enabled:site.Enabled,Loaded:site.Enabled,Fixed:false},{Path:api,Link:'',Enabled:true,Loaded:true,Fixed:false}],Broken:'',Running:true,Folder:'/etc/nginx/sites-available'}
      if(r.Op==='siteList')return list
      if(r.Op==='siteRead')return {Path:r.Path,Body:r.Path===shop?site.Body:'upstream app { server 127.0.0.1:3000; }\nserver {\n    listen 443 ssl;\n    location / { proxy_pass http://app; }\n}\nserver {\n    listen 80;\n}\n',Version:'v1',Locked:'',Copies:r.Path===shop?[{Slot:'c'.repeat(32),Size:80,At:at}]:[]}
      window.lastSite=r;window.plan='site'+ ++n
      return {Ticket:window.plan,Op:r.Op,Path:r.Path||'',Old:r.Op==='siteNew'?'':site.Body,New:r.Text||'server {\n    listen 80;\n}\n',Hash:'a'.repeat(64),Size:80,Until:at+90000,Verify:true}
     },
     Compose:async(id,t,r)=>{
      if(s.RemoteUntil||s.Token!==t)throw Error('blocked')
      const box=(Service,Image)=>({Name:'blog-'+Service+'-1',Service,State:'running',Health:Service==='db'?'healthy':'',Image,Ports:Service==='web'?'8080 → 80/tcp':'',Caution:'',Reason:''})
      if(r.Op==='composeList')return {Projects:[{Name:'blog',Folder:'/srv/blog',Update:'',Reason:'',Caution:'',Actions:['composeStop','composeRestart'],Files:['/srv/blog/compose.yaml'],Env:['/srv/blog/.env'],Containers:[box('web','nginx:1.28'),box('db','postgres:16')]}]}
      window.lastCompose=r;window.plan='compose'+ ++n
      return {Ticket:window.plan,Op:r.Op,Path:'',Old:'',New:'',Hash:'a'.repeat(64),Size:0,Until:Date.now()+90000,Verify:true,Warnings:['TOKEN'],Left:['old'],
       Steps:[{Service:'web',Image:'nginx:1.29',Before:'nginx:1.28',Change:'config',Build:false},{Service:'db',Image:'postgres:16',Before:'postgres:16',Change:'',Build:false}],Mounts:[['db','/var/lib/postgresql/data','blog_data','blog_other']]}
     },
     Cancel:async()=>{window.plan=null},
     Apply:async(id,t,k)=>{if(!k||window.plan!==k)throw Error('expired');if(k.startsWith('deploy')&&window.lastDraft?.Op==='deployPull')window.prepared=true
      const r=window.lastSite;if(k.startsWith('site')){if(r.Op==='siteEdit')window.site.Body=r.Text;if(r.Op==='siteDisable')window.site.Enabled=false}
      window.plan=null}
    },
    Management:{Status:async()=>structuredClone(s),
     Connect:async(id,root)=>{
      calls.push(id)
      if(root||s.Active||s.Sessions.some(t=>t.ID===id))throw Error('duplicate')
      if(id==='New'){
       Object.assign(s,{Pending:true,Active:id,Stage:'target'})
       await new Promise(resolve=>window.nextPhase=resolve)
       s.Stage='hello'
       await new Promise(resolve=>window.cancelLogin=resolve)
       Object.assign(s,{Pending:false,Active:'',Stage:''})
       throw Error('验证已取消')
      }
      s.Sessions.push({ID:id,Instance:'session'+id,Until:0,HasSudo:true})
      Object.assign(s,{Active:id,Token:'key'+ ++n})
     },
     SetAdmin:async(id,token,enable)=>{
      if(s.RemoteUntil||id!==s.Active||token!==s.Token)throw Error('stale admin')
      window.choices.push([id,enable])
      s.Sessions.find(v=>v.ID===id).Admin=enable
      s.Token='key'+ ++n
     },
     Switch:async(from,token,to,instance)=>{
      if(s.Active!==from||s.Token!==token||to&&!s.Sessions.some(t=>t.Instance===instance&&t.ID===to))throw Error('stale')
      Object.assign(s,{Active:to,Token:to?'key'+ ++n:''})
     },
     Read:async(id,t)=>{
      if(t!==s.Token||s.Active!==id)throw Error('wrong session')
      return {Sample:{At:Date.now(),CPU:5,Memory:31,Disk:12,Down:10000,Uptime:5400,System:'Linux '+id}}
     }}
   }}
  })
  await page.goto('https://fixture.invalid')
  const button=name=>page.getByRole('button',{name,exact:true})
  const row=id=>page.locator('.managedRow').filter({hasText:'Fixture-'+id})
  const live=id=>page.locator('.session:visible').getByText('Linux '+id,{exact:false}).waitFor()
  const calls=()=>page.evaluate(()=>window.connections)
  await button('解锁工作区').click()
  const banner=page.locator('.sharing-notice')
  await banner.waitFor()
  assert.ok((await banner.boundingBox()).height<=56,'remote banner stretched')
  await button('主机设置 Fixture-A').click()
  await page.locator('.summary').waitFor()
  assert.deepEqual(await calls(),[])
  if(await page.getByTitle('展开服务器栏').isVisible())await page.getByTitle('展开服务器栏').click()
  await row('A').dblclick()
  await live('A')
  await page.getByText('锁定时断开').first().waitFor()
  await button('首页').click()
  await page.locator('.inventory').getByText('Fixture-B',{exact:true}).click()
  await live('B')
  await row('A').click()
  await live('A')
  await page.getByRole('tab',{name:'Fixture-B',exact:true}).click()
  await live('B')
  for(const id of ['Root','Blocked','Missing','New']){
   await row(id).click()
   await page.locator('.summary h1').filter({hasText:'Fixture-'+id}).waitFor()
   if(id==='Missing')await page.getByText(/对应密钥尚未加载/).waitFor()
  }
  assert.deepEqual(await calls(),['A','B'])
  await button('核对并连接').click()
  await page.locator('.loginStage').filter({hasText:'请在主机核对窗口'}).waitFor()
  await page.evaluate(()=>window.nextPhase())
  await page.locator('.loginStage').filter({hasText:'Windows Hello'}).waitFor()
  await page.evaluate(()=>window.cancelLogin())
  await page.getByRole('alert').filter({hasText:'验证已取消'}).waitFor()
  assert.equal(await button('核对并连接').isEnabled(),true)
  assert.equal((await page.getByRole('alert').innerText()).trim(),'验证已取消')
  const box=await button('核对并连接').boundingBox()
  assert.ok(box.y+box.height<height-22,'connect button covered by footer')
  assert.ok((await banner.boundingBox()).height<=56,'banner consumed connection panel')
  await row('A').click()
  await live('A')
  assert.deepEqual(await calls(),['A','B','New'])
  assert.ok(await button('管理员模式').isDisabled())
  assert.equal(await button('Nginx 站点').count(),0)
  assert.equal(await button('Docker 部署').count(),0)
  await page.evaluate(()=>window.localOnlyOff())
  await banner.waitFor({state:'hidden'})
  assert.equal(await button('Nginx 站点').count(),0)
  assert.equal(await button('Docker 部署').count(),0)
  await button('管理员模式').click()
  await button('退出管理员模式').waitFor()
  assert.ok(await button('终端').isDisabled())
  await button('Docker 部署').click()
  const deploy=page.locator('.deploy')
  await button('Compose 部署').click()
  await deploy.getByLabel('项目名称').fill('demo')
  await deploy.getByLabel('服务器镜像').first().selectOption({index:1})
  await deploy.getByLabel('服务器 TCP 端口').fill('8080')
  assert.ok(await button('预览部署').isDisabled())
  await deploy.getByLabel('容器端口').fill('8000')
  await deploy.getByLabel('数据卷 · /data').selectOption('yv-demo')
  await button('添加服务').click()
  await deploy.getByLabel('服务名').last().fill('worker')
  await deploy.getByLabel('服务器镜像').last().selectOption({index:1})
  await deploy.getByLabel('数据卷 · /data').last().selectOption('yv-demo')
  assert.ok(await button('预览部署').isDisabled())
  await deploy.getByLabel('数据卷 · /data').last().selectOption({index:0})
  assert.ok(await deploy.evaluate(e=>e.scrollWidth<=e.clientWidth+1))
  await deploy.evaluate(e=>e.closest('main').scrollTo(0,0))
  if(process.env.YAMI_UI_OUT)await page.screenshot({path:path.join(process.env.YAMI_UI_OUT,'deploy-'+width+'.png')})
  await button('预览部署').click()
  await deploy.locator('.review').waitFor()
  assert.ok(await button('确认并验证 Windows Hello').isDisabled())
  await page.evaluate(()=>window.dispatchEvent(new Event('blur')))
  await button('预览部署').waitFor()
  assert.equal(await page.evaluate(()=>window.plan),null)
  await button('预览部署').click()
  await deploy.getByRole('checkbox').check()
  await button('确认并验证 Windows Hello').click()
  await deploy.getByText(/已核实容器启动/).waitFor()
  await deploy.getByRole('button',{name:/^镜像/}).click()
  await deploy.getByLabel('镜像及 SHA-256 摘要').fill('demo:latest')
  assert.ok(await button('预览拉取').isDisabled())
  await deploy.getByLabel('镜像及 SHA-256 摘要').fill('demo@sha256:'+'a'.repeat(64))
  await button('预览拉取').click()
  await button('放弃计划').click()
  await deploy.getByRole('button',{name:/^数据卷/}).click()
  await button('前往镜像页核对').click()
  assert.equal(await deploy.getByLabel('镜像及 SHA-256 摘要').inputValue(),'busybox@sha256:5b0da975d434fb4475a57a353c505122dffbe8b066b7414a3a4391e20bc41028')
  assert.equal(await page.evaluate(()=>window.plan),null)
  await button('预览拉取').click()
  await deploy.getByRole('checkbox').check()
  await button('确认并验证 Windows Hello').click()
  await deploy.getByRole('button',{name:/^数据卷/}).click()
  await deploy.getByLabel(/数据卷名称/).fill('app')
  if(process.env.YAMI_UI_OUT)await page.screenshot({path:path.join(process.env.YAMI_UI_OUT,'volume-'+width+'.png')})
  await button('预览创建').click()
  await deploy.getByRole('checkbox').check()
  await button('确认并验证 Windows Hello').click()
  await deploy.getByText(/已初始化新卷/).waitFor()
  const capture=async (area,name)=>{
   assert.ok(await page.locator(area).evaluate(e=>e.scrollWidth<=e.clientWidth+1),name+' overflows')
   if(process.env.YAMI_UI_OUT)await page.screenshot({path:path.join(process.env.YAMI_UI_OUT,name+'-'+width+'.png')})
  }
  const submit=button('确认并验证 Windows Hello')
  await button('Nginx 站点').click()
  // Any syntax opens. A file with two sites has no form.
  await button('api.conf').click()
  const text=page.getByLabel('站点配置')
  await text.waitFor()
  assert.ok((await text.inputValue()).includes('proxy_pass'))
  assert.equal(await page.getByLabel('上传大小上限').count(),0)
  await button('shop').click()
  const body=page.getByLabel('上传大小上限')
  await page.waitForFunction(()=>document.querySelector('.config textarea')?.value.includes('shop.example'))
  assert.equal(await body.inputValue(),'8')
  await body.fill('4; }');await body.blur()
  await page.getByText(/没有修改/).waitFor()
  assert.equal(await body.inputValue(),'8')
  await body.fill('48');await body.blur()
  await page.getByLabel('连接保持时间').fill('');await page.getByLabel('连接保持时间').blur()
  await page.getByLabel('上传超时').fill('90');await page.getByLabel('上传超时').blur()
  const edited='server {\n    client_body_timeout 90s;\n    listen 80;\n    server_name shop.example;\n    client_max_body_size 48m;\n}\n'
  assert.equal(await text.inputValue(),edited)
  assert.ok(await button('api.conf').isDisabled())
  await capture('.config','sites')
  await button('查看差异').click()
  await submit.waitFor()
  await capture('.config','site-diff')
  await page.evaluate(()=>window.dispatchEvent(new Event('blur')))
  await button('查看差异').waitFor()
  assert.equal(await page.evaluate(()=>window.plan),null)
  assert.equal(await text.inputValue(),edited)
  await button('查看差异').click()
  await submit.click()
  await page.getByText(/重载后生效/).waitFor()
  assert.equal(await page.evaluate(()=>window.lastSite.Text),edited)
  await button('历史版本').click()
  await button('恢复此版本').click()
  await submit.click()
  await page.getByText(/恢复历史版本已完成/).waitFor()
  await button('停用').click()
  await submit.click()
  await button('启用').waitFor()
  await button('重载 Nginx').click()
  await submit.click()
  await page.getByText(/已采用新配置/).waitFor()
  await button('新建站点').click()
  await page.getByLabel('域名').fill('api.example; }')
  await page.getByLabel('本机服务端口').fill('3000')
  assert.ok(await button('新建').isDisabled())
  await page.getByLabel('域名').fill('api.example www.api.example')
  await capture('.config','site-new')
  await button('新建').click()
  await submit.waitFor()
  const made=await page.evaluate(()=>window.lastSite)
  assert.equal(made.Path,'/etc/nginx/sites-available/api.example')
  assert.ok(made.Text.includes('proxy_pass http://127.0.0.1:3000;'))
  await button('返回').click()
  await button('返回').click()
  await button('Compose 项目').click()
  await page.locator('.compose').getByText('postgres:16').waitFor()
  await capture('.compose','projects')
  await button('拉取镜像并更新').click()
  await page.getByText('数据位置会变化').waitFor()
  await capture('.compose','project-update')
  assert.equal(await page.evaluate(()=>window.lastCompose.Pull),true)
  await submit.click()
  await page.getByText(/更新项目已完成/).waitFor()
  await button('概览').click()
  await live('A')
  assert.ok(!(await page.locator('.session:visible').innerText()).includes('剩余'))
  await page.getByRole('tab',{name:'Fixture-B',exact:true}).click()
  await live('B')
  assert.ok(await button('管理员模式').isEnabled())
  await row('A').click()
  await live('A')
  await button('退出管理员模式').click()
  await button('管理员模式').waitFor()
  assert.deepEqual(await page.evaluate(()=>window.choices),[['A',true],['A',false]])
  assert.deepEqual(await calls(),['A','B','New'])
  assert.deepEqual(errors,[])
  await page.close()
  console.log(width,height,'connection UX PASS')
 }
 }finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1})
