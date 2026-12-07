import {chromium,expect} from '@playwright/test'
import {existsSync} from 'node:fs'
const {GEMSNOTE_AI_TEST_BASE:base,GEMSNOTE_AI_TEST_TOKEN:token,GEMSNOTE_AI_TEST_NOTE:noteId}=process.env
if(process.env.GEMSNOTE_AI_E2E!=='1'||process.env.GEMSNOTE_MCP_E2E!=='1'||!base||new URL(base).hostname!=='127.0.0.1'||!token||!/^[a-f\d]{24}$/.test(noteId||''))throw new Error('Requires owned disposable MCP fixture')
const executablePath=['/usr/bin/chromium','/usr/bin/google-chrome'].find(existsSync)
const browser=await chromium.launch({headless:true,...(executablePath?{executablePath}:{})})
try{
 const page=await browser.newPage({viewport:{width:1400,height:1000}}),errors=[],proxies=[],calls=[]
 page.on('pageerror',error=>errors.push(error.message))
 page.on('request',request=>{const path=new URL(request.url()).pathname;if(path==='/api2/ai/proxy')proxies.push(request.postDataJSON());if(path==='/api2/mcp/calls')calls.push(request.postDataJSON())})
 await page.addInitScript(value=>{localStorage.setItem('gemsnote:language','zh-CN');sessionStorage.setItem('gemsnote:api2-token',value)},token)
 async function document(){const response=await fetch(base+'/api2/document',{method:'POST',headers:{Authorization:`Bearer ${token}`,'Content-Type':'application/json'},body:JSON.stringify({noteId})});expect(response.ok).toBe(true);return response.json()}
 const before=await document()
 await page.goto(base+'/note/'+noteId);await page.getByRole('button',{name:'AI 助手',exact:true}).click()
 const panel=page.getByRole('dialog',{name:'AI 助手',exact:true})
 await expect(panel.getByRole('button',{name:'MCP 详情',exact:true})).toBeVisible()
 await panel.getByRole('combobox',{name:'授权',exact:true}).selectOption('full')
 const input=panel.getByRole('textbox',{name:'给 AI 的消息'});await input.fill('MCP_HARNESS_HTTP_FIXTURE');await input.press('Enter')
 await expect(panel.locator('.permission')).toContainText('MCP Browser live',{timeout:45000})
 await expect(panel.locator('.permission')).toContainText('client MCP payload')
 expect(calls).toHaveLength(0);expect((await document()).Content).toBe(before.Content)
 await panel.getByRole('button',{name:'允许',exact:true}).click()
 await expect(panel.getByText('MCP harness completed',{exact:true})).toBeVisible({timeout:45000})
 const saved=await document()
 expect(saved.Note.Title).toBe('MCP HTTP applied');expect(saved.Note.Tags).toEqual(['mcp-http']);expect(saved.Note.Usn).toBeGreaterThan(before.Note.Usn)
 expect(saved.Content).toMatch(/^# MCP HTTP result\nsynthetic response \d+$/);expect(saved.BlockExternalMedia).toBe(true)
 await expect(panel.locator('.changes')).toContainText(before.Content)
 expect(calls).toHaveLength(1);expect(proxies).toHaveLength(5)
 expect(JSON.stringify(proxies)).not.toContain('fixture-public');expect(JSON.stringify(proxies)).not.toContain('fixture-model-key')
 expect(errors).toEqual([])
 console.log('PASS MCP live Web: real LLM proxy → client discovery/authorization → MCP gateway → untrusted result → ordinary versioned note save, with one external call and no credential disclosure')
}finally{await browser.close()}
