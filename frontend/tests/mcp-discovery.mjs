import {chromium,expect} from '@playwright/test'
import {preview} from 'vite'
import {fileURLToPath} from 'node:url'
import {existsSync} from 'node:fs'
const server=await preview({root:fileURLToPath(new URL('..',import.meta.url)),configFile:false,preview:{host:'127.0.0.1',port:0}})
const base=`http://127.0.0.1:${server.httpServer.address().port}`
const executablePath=['/usr/bin/chromium','/usr/bin/google-chrome'].find(existsSync)
const browser=await chromium.launch({headless:true,...(executablePath?{executablePath}:{})})
try{
 for(const locale of ['zh-CN','en-US']){
  const page=await browser.newPage({viewport:{width:1280,height:900}}),errors=[],mutations=[],proxies=[]
  const label=(zh,en)=>locale==='zh-CN'?zh:en
  let configured=false,resultMode='valid',held,release,aborted=false
  const recommendation={name:'Search service',description:'Document search MCP',endpoint:'https://mcp.example.test/mcp',mode:'public',auth:'bearer',header:'',credentialLabel:'',credentialHelp:'',reason:'Matches your search requirement',setup:'Supply a service-specific API token.',documentationUrl:'https://example.test/docs'}
  await page.addInitScript(locale=>{localStorage.setItem('gemsnote:language',locale);sessionStorage.setItem('gemsnote:api2-token','admin-fixture')},locale)
  page.on('pageerror',error=>errors.push(error.message))
  let previewFails=true,stored=[],savedPolicies=[]
  const fixtureTools=['Search A','Search B','Search C'].map((name,i)=>({name,description:name,inputSchema:{type:'object'},schemaDigest:'digest-'+i,risk:'unknown'}))
  page.on('requestfailed',request=>{if(new URL(request.url()).pathname==='/api2/ai/proxy')aborted=true})
  await page.route('**/api2/**',async route=>{
   const req=route.request(),path=new URL(req.url()).pathname
   let data={Ok:true}
   if(path==='/api2/bootstrap')data={User:{UserId:'507f1f77bcf86cd799439011',Username:'admin',Role:'admin'},IsAdmin:true,AI:{Configured:true},MCP:{Configured:true}}
   else if(path==='/api2/admin/data')data={Users:[],Settings:{}}
   else if(path==='/api2/admin/mcp/services'){if(req.method()==='GET')data={Ok:true,Services:stored};else{const body=req.postDataJSON();mutations.push(body);const service={...body,id:'507f1f77bcf86cd799439099',version:1,lastCheckStatus:body.testToken?'connected':'unchecked',lastCheckedAt:new Date().toISOString()};stored=[service];data={Ok:true,Service:service}}}
   else if(path==='/api2/admin/mcp/services/preview'){if(previewFails){await route.fulfill({status:502,json:{Ok:false,Msg:'mcpRemoteUnavailable'}});return}data={Ok:true,Tools:fixtureTools,TestToken:'signed-fixture-proof'}}
   else if(path==='/api2/admin/mcp/services/507f1f77bcf86cd799439099/tools'){if(req.method()==='PUT'){savedPolicies=req.postDataJSON().policies;stored[0].version++;data={Ok:true,Service:stored[0]}}else data={Ok:true,Service:stored[0],Tools:fixtureTools,Policies:savedPolicies}}
   else if(path==='/api2/admin/mcp/services/507f1f77bcf86cd799439099'&&req.method()==='DELETE'){expect(req.postDataJSON()).toEqual({version:stored[0].version});stored=[];data={Ok:true}}
   else if(path==='/api2/ai/profiles')data={Ok:true,Profiles:configured?[{id:'507f1f77bcf86cd799439012',label:'Other',model:'other',version:1},{id:'507f1f77bcf86cd799439013',label:'Default admin model',model:'fixture',version:7,default:true}]:[]}
   else if(path==='/api2/admin/mcp/registry/search')data={Ok:true,Registry:{candidates:[{name:'Search service',description:'Search',endpoint:recommendation.endpoint,source:recommendation.documentationUrl,requiredHeaders:['Authorization']},{name:'Alternative',description:'Search',endpoint:'http://internal-mcp:8080/mcp',source:recommendation.documentationUrl,requiredHeaders:['Authorization']}]}}
   else if(path==='/api2/ai/proxy'){
    proxies.push(req.postDataJSON())
    if(resultMode==='hold'){held=true;await new Promise(resolve=>release=resolve)}
    const message=req.postDataJSON().tools[0].function.name==='search_mcp_registry'?{role:'assistant',content:JSON.stringify({queries:['search']})}:resultMode==='invalid'?{role:'assistant',content:'not JSON'}:{role:'assistant',content:'',tool_calls:[{id:'recommendation',type:'function',function:{name:'recommend_mcp_services',arguments:JSON.stringify({suggestions:resultMode==='empty'?[]:[{...recommendation,credential:'do-not-copy',enabled:true,policies:[{allowed:true}]},{...recommendation,name:'Alternative',endpoint:'http://internal-mcp:8080/mcp',reason:'Alternative reason'}]})}}]}
    try{await route.fulfill({contentType:'text/event-stream',body:'event: result\ndata: '+JSON.stringify({message})+'\n\n'})}catch{/* Cancel intentionally closes the stream. */}return
   }else throw new Error('Unexpected fixture endpoint '+path)
   await route.fulfill({json:data})
  })
  await page.goto(base+'/admin#mcp-settings')
  const button=page.getByRole('button',{name:label('MCP 发现','Discover MCP'),exact:true})
  const wizard=page.getByRole('dialog',{name:new RegExp('^'+label('MCP 发现','Discover MCP'))})
  await button.click()
  const next=wizard.getByRole('button',{name:label('下一步','Next'),exact:true})
  await expect(wizard).toContainText(label('请先在当前管理员的账号中配置 AI 模型','Configure an AI model in the current administrator account'));await expect(next).toBeDisabled()
  await expect(wizard.getByRole('link',{name:label('配置 AI','Configure AI'),exact:true})).toHaveAttribute('href','/member')
  configured=true;await wizard.getByRole('button',{name:label('重新检查','Check again'),exact:true}).click()
  await expect(wizard).toContainText('Default admin model');await wizard.getByRole('textbox').fill('Search for documentation')
  await next.click()
  const finish=wizard.getByRole('button',{name:label('完成','Finish'),exact:true})
  await expect(finish).toBeDisabled();expect(proxies[0].profileId).toBe('507f1f77bcf86cd799439013');expect(proxies[0].profileVersion).toBe(7)
  await expect(wizard.getByRole('radio')).toHaveCount(2)
  const first=wizard.getByRole('button',{name:/^Search service/}),second=wizard.getByRole('button',{name:/^Alternative/})
  await first.click();await expect(first).toHaveAttribute('aria-expanded','true')
  await second.click();await expect(first).toHaveAttribute('aria-expanded','false');await expect(second).toHaveAttribute('aria-expanded','true')
  await wizard.getByRole('radio',{name:'Search service',exact:true}).check();await expect(first).toHaveAttribute('aria-expanded','true');await expect(second).toHaveAttribute('aria-expanded','false')
  await finish.click();await expect(wizard).toHaveCount(0)
  const editor=page.getByRole('dialog',{name:label('MCP 服务配置','MCP service configuration'),exact:true})
  await expect(editor).toBeVisible();await expect(editor.getByLabel(label('名称','Name'),{exact:true})).toHaveValue('Search service')
  await expect(editor.getByLabel(label('固定 MCP 地址','Fixed MCP endpoint'),{exact:true})).toHaveValue(recommendation.endpoint)
  await expect(editor.getByRole('combobox',{name:label('认证方式','Authentication'),exact:true})).toHaveValue('bearer')
  await expect(editor.locator('input[type=password]')).toHaveValue('');await expect(editor.getByRole('checkbox',{name:label('全局启用','Globally enabled'),exact:true})).not.toBeChecked()
  expect(mutations).toEqual([])
  const enabled=editor.getByRole('checkbox',{name:label('全局启用','Globally enabled'),exact:true})
  await expect(enabled).toBeDisabled()
  const testButton=editor.getByRole('button',{name:label('测试连接／刷新工具','Test connection / refresh tools'),exact:true})
  await testButton.click();await expect(editor.getByRole('alert')).toBeVisible();expect(stored).toEqual([])
  await editor.getByRole('button',{name:label('返回选择 MCP','Back to MCP choices')}).click()
  await editor.locator('.leave-confirm').getByRole('button',{name:label('取消','Cancel'),exact:true}).click();await expect(editor).toBeVisible()
  await editor.getByRole('button',{name:label('返回选择 MCP','Back to MCP choices')}).click()
  await editor.locator('.leave-confirm').getByRole('button',{name:label('继续','Continue'),exact:true}).click()
  await expect(wizard.getByRole('radio')).toHaveCount(2)
  await expect(wizard.getByRole('radio',{name:'Search service',exact:true})).toBeChecked()
  await finish.click();previewFails=false
  await editor.locator('input[type=password]').fill('fixture-public')
  await testButton.click();await expect(enabled).toBeEnabled();await enabled.check()
  const toolRows=editor.locator('.tool-policy'),all=editor.getByRole('checkbox',{name:label('全选','Select all'),exact:true}),bulk=editor.getByRole('combobox',{name:label('批量设置选中功能','Set selected tools'),exact:true})
  await expect(toolRows).toHaveCount(3);await expect(bulk).toBeDisabled()
  await toolRows.nth(0).getByRole('checkbox').check();await bulk.selectOption('read')
  await expect(toolRows.nth(0).getByRole('combobox')).toHaveValue('read');await expect(toolRows.nth(1).getByRole('combobox')).toHaveValue('unknown')
  expect(await all.evaluate(e=>e.indeterminate)).toBe(true)
  await all.check();await bulk.selectOption('read')
  for(let i=0;i<3;i++)await expect(toolRows.nth(i).getByRole('combobox')).toHaveValue('read')
  await toolRows.nth(1).getByRole('checkbox').uncheck();await bulk.selectOption('write')
  await expect(toolRows.nth(0).getByRole('combobox')).toHaveValue('write');await expect(toolRows.nth(1).getByRole('combobox')).toHaveValue('read')
  await expect(bulk).toHaveValue('')
  await editor.getByRole('button',{name:label('保存','Save'),exact:true}).click();await expect(editor).toHaveCount(0)
  expect(savedPolicies.map(p=>[p.allowed,p.risk])).toEqual([[true,'write'],[false,'read'],[true,'write']])
  await page.getByRole('button',{name:'Search service',exact:true}).click();await expect(editor).toBeVisible()
  // A policy-only change must guard browser navigation without losing the modal draft.
  await editor.locator('.tool-policy').nth(1).getByRole('checkbox').check()
  await page.evaluate(()=>{location.hash='#site-settings'})
  const inline=editor.locator('.leave-confirm')
  await expect(inline).toBeVisible();await inline.getByRole('button',{name:label('取消','Cancel'),exact:true}).click()
  await expect(page.locator('#admin-tab-mcp-settings')).toHaveAttribute('aria-selected','true')
  await expect(editor.locator('.tool-policy').nth(1).getByRole('checkbox')).toBeChecked()
  await expect(page).toHaveURL(/#mcp-settings$/)
  await page.evaluate(()=>{location.hash='#site-settings'})
  await inline.getByRole('button',{name:label('继续','Continue'),exact:true}).click()
  await expect(editor).not.toBeVisible()
  await page.getByRole('tab',{name:label('MCP 服务','MCP services'),exact:true}).click()
  const leave=page.locator('.app-dialog');await leave.locator('button[type=submit]').click()
  await expect(editor).toBeVisible();await expect(editor.locator('.tool-policy').nth(1).getByRole('checkbox')).toBeChecked()
  await editor.getByRole('button',{name:label('删除','Delete'),exact:true}).click()
  await editor.getByRole('button',{name:label('确认删除','Confirm deletion'),exact:true}).click()
  await expect(editor).toHaveCount(0);expect(stored).toEqual([])
  for(const mode of ['invalid','empty']){
   resultMode=mode;await button.click();await wizard.getByRole('textbox').fill('Search again');await next.click()
   {await expect(wizard).toContainText(label('没有找到有效的 MCP 配置结果','No valid MCP configuration results'));await expect(finish).toBeDisabled()}
   await wizard.getByRole('button',{name:label('取消','Cancel'),exact:true}).click()
  }
  resultMode='hold';await button.click();await wizard.getByRole('textbox').fill('Slow request');await next.click();await expect.poll(()=>held).toBe(true)
  await wizard.getByRole('button',{name:label('取消','Cancel'),exact:true}).click();await expect(wizard).toHaveCount(0);await expect.poll(()=>aborted).toBe(true);release()
  expect(mutations).toHaveLength(1);expect(mutations[0].testToken).toBe('signed-fixture-proof');expect(errors).toEqual([]);await page.close()
  console.log('MCP discovery '+locale+': AI prerequisite/default profile, JSON recommendations, single expansion/selection, safe form fill, invalid/empty results and cancellation passed')
 }
}finally{await browser.close();await server.close()}
