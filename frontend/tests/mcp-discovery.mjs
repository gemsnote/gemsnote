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
  page.on('requestfailed',request=>{if(new URL(request.url()).pathname==='/api2/ai/proxy')aborted=true})
  await page.route('**/api2/**',async route=>{
   const req=route.request(),path=new URL(req.url()).pathname
   let data={Ok:true}
   if(path==='/api2/bootstrap')data={User:{UserId:'507f1f77bcf86cd799439011',Username:'admin',Role:'admin'},IsAdmin:true,AI:{Configured:true},MCP:{Configured:true}}
   else if(path==='/api2/admin/data')data={Users:[],Settings:{}}
   else if(path==='/api2/admin/mcp/services'){if(req.method()!=='GET')mutations.push(req.postDataJSON());data={Ok:true,Services:[]}}
   else if(path==='/api2/ai/profiles')data={Ok:true,Profiles:configured?[{id:'507f1f77bcf86cd799439012',label:'Other',model:'other',version:1},{id:'507f1f77bcf86cd799439013',label:'Default admin model',model:'fixture',version:7,default:true}]:[]}
   else if(path==='/api2/ai/proxy'){
    proxies.push(req.postDataJSON())
    if(resultMode==='hold'){held=true;await new Promise(resolve=>release=resolve)}
    const message=!req.postDataJSON().tools?{role:'assistant',content:'Candidate research for the requested capability'}:resultMode==='invalid'?{role:'assistant',content:'not JSON'}:{role:'assistant',content:'',tool_calls:[{id:'recommendation',type:'function',function:{name:'recommend_mcp_services',arguments:JSON.stringify({suggestions:resultMode==='empty'?[]:[{...recommendation,credential:'do-not-copy',enabled:true,policies:[{allowed:true}]},{...recommendation,name:'Alternative',endpoint:'http://internal-mcp:8080/mcp',reason:'Alternative reason'}]})}}]}
    try{await route.fulfill({contentType:'text/event-stream',body:'event: result\ndata: '+JSON.stringify({message})+'\n\n'})}catch{/* Cancel intentionally closes the stream. */}return
   }else throw new Error('Unexpected fixture endpoint '+path)
   await route.fulfill({json:data})
  })
  await page.goto(base+'/admin')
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
  expect(mutations).toEqual([]);await editor.getByRole('button',{name:label('取消','Cancel'),exact:true}).click()
  for(const mode of ['invalid','empty']){
   resultMode=mode;await button.click();await wizard.getByRole('textbox').fill('Search again');await next.click()
   if(mode==='invalid')await expect(wizard.getByRole('alert')).toBeVisible()
   else{await expect(wizard).toContainText(label('没有找到带明确 MCP 地址的合适服务','No suitable services with a known MCP endpoint'));await expect(finish).toBeDisabled()}
   await wizard.getByRole('button',{name:label('取消','Cancel'),exact:true}).click()
  }
  resultMode='hold';await button.click();await wizard.getByRole('textbox').fill('Slow request');await next.click();await expect.poll(()=>held).toBe(true)
  await wizard.getByRole('button',{name:label('取消','Cancel'),exact:true}).click();await expect(wizard).toHaveCount(0);await expect.poll(()=>aborted).toBe(true);release()
  expect(mutations).toEqual([]);expect(errors).toEqual([]);await page.close()
  console.log('MCP discovery '+locale+': AI prerequisite/default profile, JSON recommendations, single expansion/selection, safe form fill, invalid/empty results and cancellation passed')
 }
}finally{await browser.close();await server.close()}
