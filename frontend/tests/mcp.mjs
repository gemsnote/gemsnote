import {chromium,expect} from '@playwright/test'
import {preview} from 'vite'
import {fileURLToPath} from 'node:url'
import {existsSync} from 'node:fs'
const server=await preview({root:fileURLToPath(new URL('..',import.meta.url)),configFile:false,preview:{host:'127.0.0.1',port:0}})
const base=`http://127.0.0.1:${server.httpServer.address().port}`
const executablePath=['/usr/bin/chromium','/usr/bin/google-chrome'].find(existsSync)
const browser=await chromium.launch({headless:true,...(executablePath?{executablePath}:{})})
try{
 const page=await browser.newPage({viewport:{width:1400,height:1000}}),errors=[]
 page.on('pageerror',e=>errors.push(e.message))
 await page.addInitScript(()=>{localStorage.setItem('gemsnote:language','zh-CN');sessionStorage.setItem('gemsnote:api2-token','fixture-token')})
 const common={auth:'bearer',description:'Fixture only',credentialLabel:'Fixture Token',credentialHelp:'Use a synthetic token',enabled:true,configured:true,version:1,authVersion:1,credentialVersion:1,policyVersion:1,timeoutSeconds:0,concurrency:0,dailyCalls:0,lastCheckStatus:'unchecked'}
 const pub={...common,id:'507f1f77bcf86cd799439012',name:'Fixture Public',mode:'public',endpoint:'https://fixture.example/mcp'},personal={...common,id:'507f1f77bcf86cd799439013',name:'Fixture Personal',mode:'personal',endpoint:'https://fixture.example/mcp'}
 const connections=[{service:pub,enabled:false,hasCredential:false,needsCredential:false},{service:personal,enabled:false,hasCredential:false,needsCredential:true}]
 const services=[pub,personal]
 let enables=0,adminWrites=0,creates=0,failConfig=false,failPolicies=false,toolDigest='fixture-schema-v1'
 const savedPolicies=new Map(),catalogs=new Map()
 const discoveredTool=()=>({name:'echo',description:'Fixture tool',inputSchema:{type:'object'},schemaDigest:toolDigest})
 await page.route('**/api2/**',async route=>{
  const req=route.request(),path=new URL(req.url()).pathname,body=req.postData()?JSON.parse(req.postData()):null
  let data={Ok:true},status=200
  if(path==='/api2/bootstrap')data={Ok:true,User:{UserId:'owner',Username:'fixture',Email:'fixture@example.test'},IsAdmin:true,MCP:{Configured:true},Notebooks:[],Tags:[],SharedNotebooks:{}}
  if(path==='/api2/groups'||path==='/api2/notes')data=[]
  if(path==='/api2/mcp/services')data={Ok:true,Services:connections}
  if(path.includes('/connection')){
   expect(req.method()).toBe('PUT');expect(req.headers()['content-type']).toBe('application/json')
   const row=connections.find(c=>path.includes(c.service.id))
   if(row.service.mode==='public'){expect(body.credential).toBeUndefined()}
   if(body.credential==='bad-fixture'){status=502;data={Ok:false,Msg:'mcpRemoteUnavailable'}}else{row.enabled=body.enabled;row.selected=body.enabled;row.hasCredential=row.service.mode==='personal';row.needsCredential=false;enables++}
  }
  if(path==='/api2/web/adminData'||path==='/api2/admin/data')data={Ok:true,Users:[],Settings:{}}
  if(path==='/api2/admin/mcp/services'){
   if(req.method()==='POST'){
    creates++;const s={...common,id:'507f1f77bcf86cd799439014',name:body.name,endpoint:body.endpoint,auth:body.auth,mode:body.mode,enabled:body.enabled};services.push(s);data={Ok:true,Service:s}
   }else data={Ok:true,Services:services}
  }
  if(path.endsWith('/tools')&&path.startsWith('/api2/admin/mcp/')){
   const s=services.find(s=>path.includes(s.id))
   if(req.method()==='PUT'){
    expect(body.version).toBe(s.version)
    if(failPolicies){status=409;data={Ok:false,Msg:'mcpConfigurationChanged'}}
    else{savedPolicies.set(s.id,body.policies);s.version++;data={Ok:true,Service:s}}
   }else data={Ok:true,Service:s,Tools:catalogs.get(s.id)||[],Policies:savedPolicies.get(s.id)||[]}
  }
  if(path==='/api2/admin/mcp/services/preview'){
   // The admin panel previews the unsaved configuration before saving.
   data={Ok:true,Tools:body.mode==='public'?[discoveredTool()]:null,TestToken:'fixture-preview'}
  }
  if(path.endsWith('/test')&&path.startsWith('/api2/admin/mcp/')){
   const s=services.find(s=>path.includes(s.id));expect(body.version).toBe(s.version)
   s.lastCheckStatus=s.mode==='public'?'connected':'configuration-valid';s.lastCheckedAt='2026-12-05T10:00:00Z'
   if(s.mode==='public')catalogs.set(s.id,[discoveredTool()])
   data={Ok:true,Authenticated:s.mode==='public',Tools:s.mode==='public'?catalogs.get(s.id):null}
  }
  if(services.some(s=>path===`/api2/admin/mcp/services/${s.id}`)&&req.method()==='PATCH'){
   const s=services.find(s=>path.endsWith(s.id));expect(body.version).toBe(s.version)
   expect(req.headers()['content-type']).toBe('application/json')
   if(failConfig){status=503;data={Ok:false,Msg:'mcpUnavailable'}}else{
    if(body.credential){expect(body.credential).toBe('new-synthetic-public');expect(body.timeoutSeconds).toBe(5);expect(body.concurrency).toBe(1);expect(body.dailyCalls).toBe(3)}
    if(body.credential||body.endpoint!==s.endpoint){catalogs.set(s.id,[]);s.lastCheckStatus='unchecked'}
    if(body.testToken){catalogs.set(s.id,[discoveredTool()]);s.lastCheckStatus=s.mode==='public'?'connected':'configuration-valid';s.lastCheckedAt='2026-12-05T10:00:00Z'}
    for(const key of ['name','description','endpoint','auth','mode','enabled','timeoutSeconds','concurrency','dailyCalls'])s[key]=body[key]
    adminWrites++;s.version++;data={Ok:true,Service:s}
   }
  }
  await route.fulfill({status,json:data})
 })
 await page.goto(base+'/user/account')
 const area=page.locator('.mcp-services')
 await expect(area).toContainText('Fixture Public')
 const publicRow=area.locator('.mcp-row').filter({hasText:'Fixture Public'})
 const publicBox=publicRow.getByRole('checkbox',{name:'启用 Fixture Public',exact:true})
 await expect(area.getByRole('columnheader')).toHaveText(['选择','名称','类型','说明','操作'])
 await expect(publicRow.getByRole('cell').first().getByRole('checkbox')).toBeVisible()
 await publicBox.click();await expect(publicBox).toBeChecked();await expect(publicRow).not.toContainText('已启用')
 expect(enables).toBe(1)
 // The modal dialog marks the page aria-hidden, so read state through CSS.
 const personalBox=area.locator('.mcp-row').filter({hasText:'Fixture Personal'}).locator('input[type=checkbox]')
 await personalBox.click()
 // Personal services without a stored credential must ask for one first.
 const credentialDialog=page.getByRole('dialog',{name:'Fixture Personal',exact:true})
 await expect(credentialDialog).toBeVisible()
 await expect(personalBox).not.toBeChecked()
 await credentialDialog.getByLabel('Fixture Token').fill('bad-fixture');await credentialDialog.getByRole('button',{name:'验证并启用',exact:true}).click()
 await expect(credentialDialog.getByRole('alert')).toContainText('无法连接 MCP 服务')
 expect(connections[1].enabled).toBe(false)
 await credentialDialog.getByLabel('Fixture Token').fill('good-synthetic-personal');await credentialDialog.getByRole('button',{name:'验证并启用',exact:true}).click()
 await expect(credentialDialog).toHaveCount(0);await expect(personalBox).toBeChecked();expect(enables).toBe(2)
 expect(await area.getByLabel('Fixture Token').count()).toBe(0)
 const storage=await page.evaluate(()=>JSON.stringify([Object.entries(localStorage),Object.entries(sessionStorage)]))
 expect(storage).not.toContain('good-synthetic-personal');expect(storage).not.toContain('bad-fixture')
 pub.enabled=false;connections[0].enabled=false;connections[0].selected=true
 await page.reload();await expect(area.locator('.mcp-row').filter({hasText:'Fixture Public'})).toContainText('已选择，当前不可用或需要重新启用')
 await expect(area.locator('.mcp-row').filter({hasText:'Fixture Public'}).getByRole('checkbox')).toBeChecked()
 await area.locator('.mcp-row').filter({hasText:'Fixture Public'}).getByRole('checkbox').click()
 await expect.poll(()=>connections[0].selected).toBe(false)
 await page.goto(base+'/admin#mcp-settings');await page.getByRole('button',{name:'Fixture Public',exact:true}).click()
 const dialog=page.getByRole('dialog',{name:'MCP 服务配置'})
 await expect(dialog).toBeVisible();const secret=dialog.getByLabel('公共凭据（不回显，留空保留）')
 await expect(secret).toHaveValue('');expect(await secret.getAttribute('type')).toBe('password')
 await dialog.getByLabel('调用超时（秒）').fill('5');await dialog.getByLabel('服务并发上限').fill('1');await dialog.getByLabel('每日调用上限').fill('3')
 // Testing previews the unsaved draft, so the button stays enabled while dirty.
 await expect(dialog.getByRole('button',{name:'测试连接／刷新工具'})).toBeEnabled()
 await secret.fill('new-synthetic-public');await dialog.getByRole('button',{name:'保存',exact:true}).click()
 await expect(dialog).toHaveCount(0);expect(adminWrites).toBe(1);expect(savedPolicies.get(pub.id)).toEqual([])
 await page.getByRole('button',{name:'Fixture Public',exact:true}).click();await expect(secret).toHaveValue('')
 await expect(dialog.getByRole('button',{name:'保存工具策略',exact:true})).toHaveCount(0)
 await dialog.getByRole('button',{name:'测试连接／刷新工具'}).click()
 await expect(dialog.getByRole('status')).toContainText('连接成功')
 const echo=dialog.getByRole('checkbox',{name:'echo',exact:true}),risk=dialog.locator('.tool-policy select')
 await echo.check();await risk.selectOption('read')
 // Ordinary configuration edits and policy choices are saved together.
 await dialog.getByLabel('说明',{exact:true}).fill('Updated description')
 await expect(echo).toBeEnabled()
 failPolicies=true;await dialog.getByRole('button',{name:'保存',exact:true}).click()
 await expect(dialog.getByRole('alert')).toContainText('服务配置已保存')
 await expect(echo).toBeChecked();await expect(risk).toHaveValue('read')
 expect(pub.description).toBe('Updated description');const writesBeforeRetry=adminWrites
 failPolicies=false;await dialog.getByRole('button',{name:'保存',exact:true}).click()
 await expect(dialog).toHaveCount(0);expect(adminWrites).toBe(writesBeforeRetry)
 expect(savedPolicies.get(pub.id)).toEqual([{name:'echo',allowed:true,risk:'read',schemaDigest:toolDigest}])
 // Saving the previewed configuration records the connected status.
 await expect(page.locator('table tr').filter({hasText:'Fixture Public'})).toContainText('连接成功')
 await page.getByRole('button',{name:'Fixture Public',exact:true}).click()
 await echo.uncheck();await dialog.getByLabel('说明',{exact:true}).fill('Unsaved description')
 failConfig=true;await dialog.getByRole('button',{name:'保存',exact:true}).click()
 await expect(dialog.getByRole('alert')).toBeVisible();await expect(echo).not.toBeChecked()
 await expect(dialog.getByLabel('说明',{exact:true})).toHaveValue('Unsaved description')
 expect(pub.description).toBe('Updated description');expect(savedPolicies.get(pub.id)[0].allowed).toBe(true)
 failConfig=false;await dialog.getByRole('button',{name:'取消',exact:true}).click()
 // A refresh preserves unsaved choices only for an unchanged tool schema.
 await page.getByRole('button',{name:'Fixture Public',exact:true}).click()
 await risk.selectOption('unknown');await dialog.getByRole('button',{name:'测试连接／刷新工具'}).click()
 await expect(risk).toHaveValue('unknown');await expect(echo).toBeChecked()
 toolDigest='fixture-schema-v2';await dialog.getByRole('button',{name:'测试连接／刷新工具'}).click()
 await expect(echo).not.toBeChecked();await expect(risk).toHaveValue('unknown')
 await echo.check();await risk.selectOption('read');await dialog.getByRole('button',{name:'保存',exact:true}).click()
 await expect(dialog).toHaveCount(0);expect(savedPolicies.get(pub.id)[0].schemaDigest).toBe(toolDigest)
 // A different connection never carries old public approvals into its catalog.
 await page.getByRole('button',{name:'Fixture Public',exact:true}).click()
 await dialog.getByLabel('固定 MCP 地址').fill('https://replacement.example/mcp');await expect(echo).toBeDisabled()
 await dialog.getByRole('button',{name:'保存',exact:true}).click();await expect(dialog).toHaveCount(0)
 expect(savedPolicies.get(pub.id)).toEqual([])
 await page.getByRole('button',{name:'Fixture Personal',exact:true}).click();await expect(dialog).toBeVisible()
 await expect(dialog.getByLabel('公共凭据（不回显，留空保留）')).toHaveCount(0)
 await dialog.getByLabel('仅允许下列勾选的工具').check();await dialog.getByLabel('完整工具名').fill('echo');await dialog.getByRole('button',{name:'添加工具规则'}).click()
 await dialog.getByRole('button',{name:'测试连接／刷新工具'}).click();await expect(dialog.getByRole('status')).toContainText('连接成功')
 await expect(dialog.getByLabel('仅允许下列勾选的工具')).toBeChecked();await expect(echo).toBeChecked()
 await dialog.getByRole('button',{name:'保存',exact:true}).click();await expect(dialog).toHaveCount(0)
 await expect.poll(()=>savedPolicies.get(personal.id)).toEqual([{name:'echo',allowed:true,risk:'unknown',schemaDigest:''},{name:'*',allowed:false,risk:'unknown',schemaDigest:''}])
 await page.getByRole('button',{name:'添加服务',exact:true}).click()
 await dialog.getByLabel('名称',{exact:true}).fill('New public service');await dialog.getByLabel('固定 MCP 地址').fill('https://new.example/mcp')
 await dialog.getByRole('button',{name:'保存',exact:true}).click();await expect(dialog).toHaveCount(0)
 expect(creates).toBe(1);expect(savedPolicies.get('507f1f77bcf86cd799439014')).toEqual([])
 await expect(page.getByRole('button',{name:'New public service',exact:true})).toBeVisible()
 expect(errors).toEqual([])
 console.log('PASS MCP Web: account connections, unified configuration/policy save, retry preservation, schema review and automatic dialog close')
}finally{await browser.close();await new Promise(resolve=>server.httpServer.close(resolve))}
