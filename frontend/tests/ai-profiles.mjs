import {chromium,expect} from '@playwright/test'
import {preview} from 'vite'
import {existsSync} from 'node:fs'
import {fileURLToPath} from 'node:url'
const server=await preview({root:fileURLToPath(new URL('..',import.meta.url)),configFile:false,preview:{host:'127.0.0.1',port:0}})
const base=`http://127.0.0.1:${server.httpServer.address().port}`
const executablePath=['/usr/bin/chromium','/usr/bin/google-chrome'].find(existsSync)
const browser=await chromium.launch({headless:true,...(executablePath?{executablePath}:{})})
try{
 for(const desktop of [false,true]){
  const page=await browser.newPage({viewport:{width:1400,height:1200}}),writes=[],errors=[]
  await page.addInitScript(()=>{localStorage.setItem('gemsnote:language','zh-CN');sessionStorage.setItem('gemsnote:api2-token','fixture-token')})
  page.on('pageerror',e=>errors.push(e.message))
  const protocols=[
   {id:'anthropic-messages',label:'Anthropic Messages',defaultBaseUrl:'https://api.anthropic.com/v1',reasoningLevels:['off'],models:[{id:'claude-sonnet-5',reasoningLevels:['off','default','low','medium','high','xhigh','max'],source:'https://platform.claude.com/docs/en/build-with-claude/effort'},{id:'claude-opus-5-5',reasoningLevels:['default','low','medium','high','xhigh','max'],source:'https://platform.claude.com/docs/en/build-with-claude/effort'}]},
   {id:'openai-chat',label:'OpenAI Chat Completions',defaultBaseUrl:'https://api.openai.com/v1',reasoningLevels:['default'],reasoningRules:[{pattern:'^gpt-5-mini$',reasoningLevels:['default','minimal','low','medium','high']}],models:[{id:'gpt-5.4',reasoningLevels:['default','none','low','medium','high','xhigh'],source:'https://developers.openai.com/api/docs/models/gpt-5.4'},{id:'gpt-6-luna',reasoningLevels:['default','none','low','medium','high','xhigh','max'],source:'https://developers.openai.com/api/docs/models/gpt-6-luna'}]},
  ]
  let profile=null,paidTests=0,deletes=0
  await page.route('**/api2/**',async route=>{
   const req=route.request(),url=new URL(req.url()),path=url.pathname
   expect(url.searchParams.has('token')).toBe(false)
   let data={Ok:true}
   if(path==='/api2/bootstrap')data={User:{UserId:'507f1f77bcf86cd799439011',Username:'fixture'},Desktop:desktop,AI:{Configured:true,Available:false},Notebooks:[],Tags:[],SharedNotebooks:{}}
   else if(path==='/api2/groups')data=[]
   else if(path==='/api2/ai/capabilities')data={Ok:true,AI:{Configured:true,Available:false,ProxyConfigured:true,Protocols:protocols}}
   else if(path==='/api2/ai/profiles'&&req.method()==='GET')data={Ok:true,Profiles:profile?[profile]:[]}
   else if(req.method()==='DELETE'){deletes++;profile=null}
   else if(path==='/api2/ai/profiles'||path==='/api2/ai/profiles/507f1f77bcf86cd799439012'){
    const body=req.postDataJSON();writes.push(body)
    expect(req.headers().authorization).toBe('Bearer fixture-token')
    profile={...body,id:'507f1f77bcf86cd799439012',version:writes.length,hasKey:true}
    delete profile.apiKey
    data={Ok:true,Profile:profile}
   }else if(path.endsWith('/test'))paidTests++
   await route.fulfill({json:data})
  })
  await page.goto(base+'/user/account')
  await page.getByRole('tab',{name:'AI 配置',exact:true}).click()
  await expect(page.getByRole('tab',{name:'AI 配置',exact:true})).toHaveAttribute('aria-selected','true')
  const settings=page.locator('body')
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await settings.getByRole('button',{name:'添加',exact:true}).click()
  await expect(settings.getByRole('combobox',{name:'供应商',exact:true})).toHaveValue('openai')
  await expect(settings.getByLabel('上下文上限',{exact:true})).toHaveValue('32768')
  await settings.getByText('运行限额（仅对本配置生效）',{exact:true}).click()
  for(const label of ['每日模型请求上限','同时模型请求上限','单次任务模型请求上限','单次模型请求超时（秒）','单次最大输出 Tokens'])await expect(settings.getByLabel(label,{exact:true})).toHaveValue('0')
  await settings.getByLabel('每日模型请求上限',{exact:true}).fill('2500')
  await settings.getByLabel('同时模型请求上限',{exact:true}).fill('20')
  await settings.getByLabel('单次任务模型请求上限',{exact:true}).fill('200')
  await settings.getByLabel('单次模型请求超时（秒）',{exact:true}).fill('900')
  await settings.getByLabel('单次最大输出 Tokens',{exact:true}).fill('8192')
  for(const id of ['gemini','deepseek','qwen','minimax','glm','custom']){
   await settings.getByRole('combobox',{name:'供应商',exact:true}).selectOption(id)
   if(id==='custom')await expect(settings.getByLabel('模型 ID',{exact:true})).not.toHaveAttribute('list')
   else expect(await settings.locator('#ai-profile-model-candidates option').count()).toBeGreaterThan(0)
  }
  await settings.getByRole('combobox',{name:'供应商',exact:true}).selectOption('openai')
  await expect(settings.getByLabel('API 地址（含版本路径）',{exact:true})).toHaveValue('https://api.openai.com/v1')
  await settings.getByLabel('模型 ID',{exact:true}).fill('openai/gpt-5-mini-2025-08-07')
  await settings.getByRole('combobox',{name:'思考模式',exact:true}).selectOption('minimal')
  await expect(settings.getByRole('combobox',{name:'思考模式',exact:true}).locator('option[value="none"]')).toHaveCount(0)
  await settings.getByLabel('模型 ID',{exact:true}).fill('gpt-5.4')
  await settings.getByRole('combobox',{name:'思考模式',exact:true}).selectOption('xhigh')
  await settings.getByLabel('模型 ID',{exact:true}).fill('unverified-alias')
  await expect(settings.getByRole('combobox',{name:'思考模式',exact:true})).toHaveValue('default')
  await expect(settings.getByRole('combobox',{name:'思考模式',exact:true}).locator('option')).toHaveCount(1)
  await settings.getByRole('combobox',{name:'供应商',exact:true}).selectOption('claude')
  await expect(settings.getByRole('combobox',{name:'思考模式',exact:true})).toHaveValue('off')
  await settings.getByLabel('模型 ID',{exact:true}).fill('claude-opus-5-5')
  await expect(settings.getByRole('combobox',{name:'思考模式',exact:true})).toHaveValue('default')
  await expect(settings.getByRole('combobox',{name:'思考模式',exact:true}).locator('option[value="off"]')).toHaveCount(0)
  await settings.getByRole('combobox',{name:'思考模式',exact:true}).selectOption('max')
  await expect(settings.getByRole('combobox',{name:'思考模式',exact:true})).toHaveValue('max')
  await settings.getByLabel('模型 ID',{exact:true}).fill('unverified-native')
  await expect(settings.getByRole('combobox',{name:'思考模式',exact:true})).toHaveValue('off')
  await settings.getByLabel('配置名',{exact:true}).fill('Native profile')
  await settings.getByLabel('模型 ID',{exact:true}).fill('user-configured-model')
  const proxy=settings.getByRole('checkbox',{name:'使用服务端代理',exact:true})
  await expect(proxy).not.toBeChecked()
  await proxy.check()
  await settings.getByLabel('API 密钥',{exact:true}).fill('fixture-key')
  await settings.getByRole('button',{name:'保存',exact:true}).click()
  await expect(settings.getByRole('status')).toHaveText('模型配置已保存')
  expect(writes[0]).toMatchObject({apiStyle:'anthropic-messages',baseUrl:'https://api.anthropic.com/v1',reasoning:'off',model:'user-configured-model',apiKey:'fixture-key',useProxy:true})
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await settings.getByRole('button',{name:/Native profile.*Claude/}).click()
  await expect(settings.getByLabel('替换密钥（留空保留）',{exact:true})).toHaveValue('')
  await expect(settings.getByRole('combobox',{name:'供应商',exact:true})).toHaveValue('claude')
  await expect(proxy).toBeChecked()
  await proxy.uncheck()
  await settings.getByLabel('模型 ID',{exact:true}).fill('another-user-model')
  await settings.getByRole('button',{name:'保存',exact:true}).click()
  await expect.poll(()=>writes.length).toBe(2)
  expect(writes[0].limits).toEqual({dailyRequests:2500,concurrentRequests:20,maxRounds:200,timeoutSeconds:900,maxOutputTokens:8192})
  expect(writes[1].limits).toEqual(writes[0].limits)
  expect(writes[1]).toMatchObject({apiStyle:'anthropic-messages',model:'another-user-model',version:1,useProxy:false})
  expect(writes[1]).not.toHaveProperty('apiKey')
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await settings.getByRole('button',{name:'添加',exact:true}).click()
  await settings.getByLabel('配置名',{exact:true}).fill('Reasoning profile')
  await settings.getByLabel('模型 ID',{exact:true}).fill('gpt-6-luna')
  const lunaMode=settings.getByRole('combobox',{name:'思考模式',exact:true})
  await expect(lunaMode).toHaveCount(1)
  await expect(settings.getByRole('combobox',{name:'reasoning_effort',exact:true})).toHaveCount(0)
  await lunaMode.selectOption('max')
  await expect(lunaMode).toHaveValue('max')
  await lunaMode.selectOption({label:'关闭'})
  await expect(lunaMode).toHaveValue('none')
  await settings.getByLabel('API 密钥',{exact:true}).fill('reasoning-fixture-key')
  await settings.getByRole('button',{name:'保存',exact:true}).click()
  await expect.poll(()=>writes.length).toBe(3)
  expect(writes[2]).toMatchObject({apiStyle:'openai-chat',model:'gpt-6-luna',reasoning:'none'})
  await expect(page.getByRole('dialog')).toHaveCount(0)
  const row=settings.getByRole('button',{name:/Reasoning profile.*OpenAI/})
  await row.click()
  await expect(settings.getByRole('combobox',{name:'思考模式',exact:true})).toHaveValue('none')
  await settings.getByLabel('配置名',{exact:true}).fill('Discard this edit')
  await page.getByRole('dialog').getByRole('button',{name:'取消',exact:true}).click()
  await expect(row).toBeVisible()
  expect(writes).toHaveLength(3)
  await row.click()
  await page.getByRole('dialog').getByRole('button',{name:'删除',exact:true}).click()
  const confirmation=page.getByRole('dialog',{name:'珠玑笔记',exact:true})
  await expect(confirmation).toBeVisible()
  expect(deletes).toBe(0)
  await confirmation.getByRole('button',{name:'取消',exact:true}).click()
  await page.getByRole('dialog',{name:'编辑模型',exact:true}).getByRole('button',{name:'删除',exact:true}).click()
  await confirmation.getByRole('button',{name:'确定',exact:true}).click()
  await expect.poll(()=>deletes).toBe(1)
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(settings.locator('.profile-row')).toHaveCount(0)
  expect(paidTests).toBe(0)
  expect(errors).toEqual([])
  await page.close()
 }
 console.log('Web/Desktop profile UI: server protocols/defaults, provider selection, proxy selection, key clearing/preservation and no automatic paid tests passed')
}finally{await browser.close();await new Promise(resolve=>server.httpServer.close(resolve))}
