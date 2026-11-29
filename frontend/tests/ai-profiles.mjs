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
   {id:'openai-chat',label:'OpenAI Chat Completions',defaultBaseUrl:'https://api.openai.com/v1',reasoningLevels:['default'],models:[{id:'gpt-5.4',reasoningLevels:['default','none','low','medium','high','xhigh'],source:'https://developers.openai.com/api/docs/models/gpt-5.4'}]},
  ]
  let profile=null,paidTests=0
  await page.route('**/api2/**',async route=>{
   const req=route.request(),url=new URL(req.url()),path=url.pathname
   expect(url.searchParams.has('token')).toBe(false)
   let data={Ok:true}
   if(path==='/api2/bootstrap')data={User:{UserId:'507f1f77bcf86cd799439011',Username:'fixture'},Desktop:desktop,AI:{Configured:true,Available:false},Notebooks:[],Tags:[],SharedNotebooks:{}}
   else if(path==='/api2/groups')data=[]
   else if(path==='/api2/ai/capabilities')data={Ok:true,AI:{Configured:true,Available:false,Protocols:protocols}}
   else if(path==='/api2/ai/profiles'&&req.method()==='GET')data={Ok:true,Profiles:profile?[profile]:[]}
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
  const settings=page.locator('.ai-profiles')
  await expect(settings.getByRole('combobox',{name:'API 协议',exact:true})).toHaveValue('anthropic-messages')
  await expect(settings.getByLabel('API 地址（含版本路径）',{exact:true})).toHaveValue('https://api.anthropic.com/v1')
  await settings.getByRole('combobox',{name:'API 协议',exact:true}).selectOption('openai-chat')
  await expect(settings.getByLabel('API 地址（含版本路径）',{exact:true})).toHaveValue('https://api.openai.com/v1')
  await settings.getByLabel('模型 ID',{exact:true}).fill('gpt-5.4')
  await settings.getByRole('combobox',{name:'思考模式',exact:true}).selectOption('xhigh')
  await settings.getByLabel('模型 ID',{exact:true}).fill('unverified-alias')
  await expect(settings.getByRole('combobox',{name:'思考模式',exact:true})).toHaveValue('default')
  await expect(settings.getByRole('combobox',{name:'思考模式',exact:true}).locator('option')).toHaveCount(1)
  await settings.getByRole('combobox',{name:'API 协议',exact:true}).selectOption('anthropic-messages')
  await expect(settings.getByRole('combobox',{name:'思考模式',exact:true})).toHaveValue('off')
  await settings.getByLabel('模型 ID',{exact:true}).fill('claude-opus-5-5')
  await expect(settings.getByRole('combobox',{name:'思考模式',exact:true})).toHaveValue('default')
  await expect(settings.getByRole('combobox',{name:'思考模式',exact:true}).locator('option[value="off"]')).toHaveCount(0)
  await settings.getByRole('combobox',{name:'思考模式',exact:true}).selectOption('max')
  await expect(settings.getByRole('combobox',{name:'思考模式',exact:true})).toHaveValue('max')
  await settings.getByLabel('模型 ID',{exact:true}).fill('unverified-native')
  await expect(settings.getByRole('combobox',{name:'思考模式',exact:true})).toHaveValue('off')
  await settings.getByLabel('名称',{exact:true}).fill('Native profile')
  await settings.getByLabel('模型 ID',{exact:true}).fill('user-configured-model')
  await settings.getByLabel('API 密钥',{exact:true}).fill('fixture-key')
  await settings.getByRole('button',{name:'保存配置',exact:true}).click()
  await expect(settings.getByRole('status')).toHaveText('模型配置已保存')
  expect(writes[0]).toMatchObject({apiStyle:'anthropic-messages',baseUrl:'https://api.anthropic.com/v1',reasoning:'off',model:'user-configured-model',apiKey:'fixture-key'})
  await expect(settings.getByLabel('API 密钥',{exact:true})).toHaveValue('')
  await settings.getByRole('button',{name:'编辑',exact:true}).click()
  await expect(settings.getByRole('combobox',{name:'API 协议',exact:true})).toHaveValue('anthropic-messages')
  await settings.getByLabel('模型 ID',{exact:true}).fill('another-user-model')
  await settings.getByRole('button',{name:'保存配置',exact:true}).click()
  await expect.poll(()=>writes.length).toBe(2)
  expect(writes[1]).toMatchObject({apiStyle:'anthropic-messages',model:'another-user-model',version:1})
  expect(writes[1]).not.toHaveProperty('apiKey')
  await settings.getByRole('combobox',{name:'API 协议',exact:true}).selectOption('openai-chat')
  await settings.getByLabel('名称',{exact:true}).fill('Reasoning profile')
  await settings.getByLabel('模型 ID',{exact:true}).fill('gpt-5.4')
  await settings.getByRole('combobox',{name:'思考模式',exact:true}).selectOption('high')
  await settings.getByLabel('API 密钥',{exact:true}).fill('reasoning-fixture-key')
  await settings.getByRole('button',{name:'保存配置',exact:true}).click()
  await expect.poll(()=>writes.length).toBe(3)
  expect(writes[2]).toMatchObject({apiStyle:'openai-chat',model:'gpt-5.4',reasoning:'high'})
  expect(paidTests).toBe(0)
  expect(errors).toEqual([])
  await page.close()
 }
 console.log('Web/Desktop profile UI: server protocols/defaults, provider selection, key clearing/preservation and no automatic paid tests passed')
}finally{await browser.close();await new Promise(resolve=>server.httpServer.close(resolve))}
