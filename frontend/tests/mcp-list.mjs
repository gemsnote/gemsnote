import {chromium,expect} from '@playwright/test'
import {preview} from 'vite'
import {fileURLToPath} from 'node:url'
import {existsSync} from 'node:fs'
const server=await preview({root:fileURLToPath(new URL('..',import.meta.url)),configFile:false,preview:{host:'127.0.0.1',port:0}})
const base=`http://127.0.0.1:${server.httpServer.address().port}`
const executablePath=['/usr/bin/google-chrome','/usr/bin/chromium'].find(existsSync)
const browser=await chromium.launch({headless:true,...(executablePath?{executablePath}:{})})
try{
 for(const locale of ['zh-CN','en-US']){
  const page=await browser.newPage({viewport:{width:1280,height:900}}),errors=[]
  const label=(zh,en)=>locale==='zh-CN'?zh:en
  const rows=Array.from({length:41},(_,i)=>({id:(i+1).toString(16).padStart(24,'0'),name:`Service ${String(i).padStart(2,'0')}`,description:i===40?'Finance tools':'Generic tools',endpoint:`https://mcp${i}.example.test/mcp`,mode:i%2?'personal':'public',auth:i%2?i%3===1?'bearer':'header':['none','bearer','header'][i%3],header:'X-Key',enabled:i%4===0,configured:true,version:1,authVersion:1,credentialVersion:1,policyVersion:1,credentialLabel:'',credentialHelp:'',lastCheckStatus:i%4<2?'connected':i%4===2?'unchecked':'unavailable',timeoutSeconds:0,concurrency:0,dailyCalls:0}))
  await page.addInitScript(locale=>{localStorage.setItem('gemsnote:language',locale);sessionStorage.setItem('gemsnote:api2-token','synthetic-admin')},locale)
  page.on('pageerror',e=>errors.push(e.message))
  await page.route('**/api2/**',async route=>{
   const path=new URL(route.request().url()).pathname;let data
   if(path==='/api2/bootstrap')data={User:{UserId:'507f1f77bcf86cd799439011',Username:'admin',Role:'admin'},IsAdmin:true,AI:{Configured:false},MCP:{Configured:true}}
   else if(path==='/api2/admin/data')data={Users:[],Settings:{}}
   else if(path==='/api2/admin/mcp/services')data={Ok:true,Services:rows}
   else if(path.endsWith('/tools'))data={Ok:true,Service:rows.find(s=>path.includes(s.id)),Tools:[],Policies:[]}
   else if(route.request().method()==='DELETE'){
    const index=rows.findIndex(s=>path.endsWith(s.id));expect(index).toBeGreaterThanOrEqual(0);expect(route.request().postDataJSON().version).toBe(rows[index].version);rows.splice(index,1);data={Ok:true}
   }else throw Error('Unexpected fixture path '+path)
   await route.fulfill({json:data})
  })
  await page.goto(base+'/admin#mcp-settings')
  const area=page.locator('#mcp-settings'),items=area.locator('.mcp-table tbody tr'),pagination=area.locator('.mcp-pagination')
  const next=pagination.getByRole('button',{name:label('下一页','Next page'),exact:true}),previous=pagination.getByRole('button',{name:label('上一页','Previous page'),exact:true})
  await expect(items).toHaveCount(20);await expect(previous).toBeDisabled()
  await expect(items.first()).toContainText('Service 00');await next.click();await expect(items.first()).toContainText('Service 20');await expect(items).toHaveCount(20)
  await next.click();await expect(items).toHaveCount(1);await expect(items.first()).toContainText('Service 40');await expect(next).toBeDisabled()
  const search=area.getByRole('searchbox',{name:label('搜索 MCP 服务','Search MCP services')})
  await search.fill('SeRvIcE 04');await expect(items).toHaveCount(1);await expect(items.first()).toContainText('Service 04');await expect(previous).toBeDisabled()
  await search.fill('finance');await expect(items.first()).toContainText('Service 40')
  await search.fill('mcp40.example.test');await expect(items.first()).toContainText('Service 40')
  await search.fill('not-a-service');await expect(items).toHaveCount(0);await expect(next).toBeDisabled();await expect(previous).toBeDisabled()
  await search.fill('')
  const mode=area.getByRole('combobox',{name:label('筛选类型','Filter by type')}),auth=area.getByRole('combobox',{name:label('筛选认证','Filter by authentication')}),status=area.getByRole('combobox',{name:label('筛选状态','Filter by status')})
  await mode.selectOption('public');await auth.selectOption('none');await status.selectOption('pending');await expect(items).toHaveCount(3)
  for(const [i,name] of ['Service 06','Service 18','Service 30'].entries())await expect(items.nth(i)).toContainText(name)
  await area.getByRole('button',{name:label('重置筛选','Reset filters')}).click();await expect(items).toHaveCount(20)
  for(const [value,text] of [['enabled',label('启用','Enabled')],['disabled',label('停用','Disabled')],['failed',label('测试失败','Test failed')]]){
   await status.selectOption(value);const count=await items.count();expect(count).toBeGreaterThan(0);for(let i=0;i<count;i++)await expect(items.nth(i).locator('.pill')).toHaveText(text)
  }
  await area.getByRole('button',{name:label('重置筛选','Reset filters')}).click();await next.click();await next.click()
  await items.getByRole('button',{name:'Service 40',exact:true}).click()
  const editor=page.getByRole('dialog',{name:label('MCP 服务配置','MCP service configuration'),exact:true})
  await editor.getByRole('button',{name:label('删除','Delete'),exact:true}).click();await editor.getByRole('button',{name:label('确认删除','Confirm deletion'),exact:true}).click()
  await expect(editor).toHaveCount(0);await expect(items).toHaveCount(20);await expect(items.first()).toContainText('Service 20');await expect(next).toBeDisabled()
  expect(errors).toEqual([]);await page.close()
  console.log(`PASS MCP list ${locale}: 20-row pagination, search, combined filters, empty results, reset and last-page deletion`)
 }
}finally{await browser.close();await server.close()}
