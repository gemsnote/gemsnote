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
 let enables=0,adminWrites=0
 const savedPolicies=new Map()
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
  if(path==='/api2/admin/mcp/services')data={Ok:true,Services:[pub,personal]}
  if(path.endsWith('/tools')&&path.startsWith('/api2/admin/mcp/')){
   const s=path.includes(pub.id)?pub:personal
   if(req.method()==='PUT'){expect(body.version).toBe(s.version);savedPolicies.set(s.id,body.policies);s.version++;data={Ok:true,Service:s}}
   else data={Ok:true,Service:s,Tools:[],Policies:savedPolicies.get(s.id)||[]}
  }
  if(path.endsWith('/test')&&path.startsWith('/api2/admin/mcp/')){const s=path.includes(pub.id)?pub:personal;s.lastCheckStatus=s.mode==='public'?'connected':'configuration-valid';s.lastCheckedAt='2026-12-05T10:00:00Z';data={Ok:true,Authenticated:s.mode==='public',Tools:s.mode==='public'?[]:null}}
  if(path===`/api2/admin/mcp/services/${pub.id}`&&req.method()==='PATCH'){
   expect(req.headers()['content-type']).toBe('application/json');expect(body.credential).toBe('new-synthetic-public');expect(body.timeoutSeconds).toBe(5);expect(body.concurrency).toBe(1);expect(body.dailyCalls).toBe(3);adminWrites++;Object.assign(pub,{timeoutSeconds:body.timeoutSeconds,concurrency:body.concurrency,dailyCalls:body.dailyCalls,version:2});data={Ok:true,Service:pub}
  }
  await route.fulfill({status,json:data})
 })
 await page.goto(base+'/user/account')
 const area=page.locator('.mcp-services')
 await expect(area).toContainText('Fixture Public')
 const publicRow=area.locator('.mcp-row').filter({hasText:'Fixture Public'})
 const publicBox=publicRow.getByRole('checkbox',{name:'启用 Fixture Public',exact:true})
 await publicBox.click();await expect(publicBox).toBeChecked();await expect(publicRow).toContainText('已启用')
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
 await page.goto(base+'/admin');await page.getByRole('button',{name:'Fixture Public',exact:true}).click()
 const dialog=page.getByRole('dialog',{name:'MCP 服务配置'})
 await expect(dialog).toBeVisible();const secret=dialog.getByLabel('公共凭据（不回显，留空保留）')
 await expect(secret).toHaveValue('');expect(await secret.getAttribute('type')).toBe('password')
 await dialog.getByLabel('调用超时（秒）').fill('5');await dialog.getByLabel('服务并发上限').fill('1');await dialog.getByLabel('每日调用上限').fill('3')
 await expect(dialog.getByRole('button',{name:'测试连接／刷新工具'})).toBeDisabled()
 await secret.fill('new-synthetic-public');await dialog.getByRole('button',{name:'保存',exact:true}).click()
 await expect(secret).toHaveValue('');expect(adminWrites).toBe(1)
 await dialog.getByRole('button',{name:'测试连接／刷新工具'}).click()
 await expect(page.locator('table tr').filter({hasText:'Fixture Public'})).toContainText('连接成功')
 await dialog.getByRole('button',{name:'取消',exact:true}).click();await expect(dialog).toHaveCount(0)
 await page.getByRole('button',{name:'Fixture Personal',exact:true}).click();await expect(dialog).toBeVisible()
 await expect(dialog.getByLabel('公共凭据（不回显，留空保留）')).toHaveCount(0)
 await dialog.getByLabel('仅允许下列勾选的工具').check();await dialog.getByLabel('完整工具名').fill('echo');await dialog.getByRole('button',{name:'添加工具规则'}).click();await dialog.getByRole('button',{name:'保存工具策略'}).click()
 await expect.poll(()=>savedPolicies.get(personal.id)).toEqual([{name:'echo',allowed:true,risk:'unknown',schemaDigest:''},{name:'*',allowed:false,risk:'unknown',schemaDigest:''}])
 await dialog.getByRole('button',{name:'测试连接／刷新工具'}).click();await expect(page.locator('table tr').filter({hasText:'Fixture Personal'})).toContainText('配置有效，待用户认证')
 await dialog.getByRole('button',{name:'取消',exact:true}).click()
 expect(errors).toEqual([])
 console.log('PASS MCP Web: public direct enable, personal verify/failure, credential clearing/no cache, administrator secret replacement and dialog controls')
}finally{await browser.close();await new Promise(resolve=>server.httpServer.close(resolve))}
