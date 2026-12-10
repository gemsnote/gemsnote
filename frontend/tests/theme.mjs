import {chromium,expect} from '@playwright/test'
import {preview} from 'vite'
import {fileURLToPath} from 'node:url'
import {existsSync} from 'node:fs'

const server=await preview({root:fileURLToPath(new URL('..',import.meta.url)),configFile:false,preview:{host:'127.0.0.1',port:0}})
const base=`http://127.0.0.1:${server.httpServer.address().port}`
const executablePath=['/usr/bin/google-chrome','/usr/bin/chromium'].find(existsSync)
const browser=await chromium.launch({headless:true,...(executablePath?{executablePath}:{})})
const meta=page=>page.getAttribute('meta[name="theme-color"]','content')
try {
 for (const lang of ['zh-CN','en-US']) {
  const label=lang==='zh-CN'
    ? {system:/^跟随系统/,light:/^浅色/,dark:/^深色/,title:'外观'}
    : {system:/^Match system/,light:/^Light/,dark:/^Dark/,title:'Appearance'}
  const page=await browser.newPage({locale:lang,viewport:{width:1200,height:900}})
  await page.addInitScript(l=>localStorage.setItem('gemsnote:language',l),lang)
  const errors=[];page.on('pageerror',e=>errors.push(e.message))
  await page.route('**/api2/**',async route=>{
   const path=new URL(route.request().url()).pathname
   if(!path.startsWith('/api2/'))return route.fallback()
   let data={Ok:true}
   if(path==='/api2/bootstrap')data={User:{UserId:'owner',Username:'owner',Email:'owner@example.test'},Desktop:false,IsAdmin:false,Notebooks:[],Tags:[],SharedNotebooks:{}}
   if(path==='/api2/groups'||path==='/api2/notes')data=[]
   if(path==='/api2/user/info')data={UserId:'owner',Email:'owner@example.test'}
   await route.fulfill({json:data})
  })
  // 1. No stored preference: follow the system.
  await page.emulateMedia({colorScheme:'dark'})
  await page.goto(base+'/user/account')
  await page.getByRole('tab',{name:lang==='zh-CN'?'外观配置':'Appearance settings'}).click()
  const html=page.locator('html')
  await expect(page.getByRole('heading',{name:label.title,exact:true})).toBeVisible()
  await expect(html).toHaveAttribute('data-theme','system')
  await expect(html).toHaveAttribute('data-dark','')
  expect(await meta(page)).toBe('#0d1216')
  await expect(page.getByRole('radio',{name:label.system})).toBeChecked()

  // 2. Explicit light wins over a dark system and survives a reload.
  await page.getByRole('radio',{name:label.light}).check()
  await expect(html).toHaveAttribute('data-theme','light')
  await expect(html).not.toHaveAttribute('data-dark','')
  expect(await meta(page)).toBe('#22303d')
  await page.reload()
  await expect(page.getByRole('radio',{name:label.light})).toBeChecked()
  await expect(html).not.toHaveAttribute('data-dark','')

  // 3. Explicit dark wins over a light system.
  await page.emulateMedia({colorScheme:'light'})
  await page.getByRole('radio',{name:label.dark}).check()
  await expect(html).toHaveAttribute('data-theme','dark')
  await expect(html).toHaveAttribute('data-dark','')
  expect(await meta(page)).toBe('#0d1216')

  // 4. Back to system: re-follows the OS without a reload.
  await page.getByRole('radio',{name:label.system}).check()
  await expect(html).not.toHaveAttribute('data-dark','')
  await page.emulateMedia({colorScheme:'dark'})
  await expect(html).toHaveAttribute('data-dark','')
  expect(await meta(page)).toBe('#0d1216')
  await page.emulateMedia({colorScheme:'light'})
  await expect(html).not.toHaveAttribute('data-dark','')
  expect(await meta(page)).toBe('#22303d')

  // 5. The palette resolves to slate blue in both modes.
  const accentDark=await page.evaluate(()=>{document.documentElement.dataset.dark='';const value=getComputedStyle(document.documentElement).getPropertyValue('--accent').trim();delete document.documentElement.dataset.dark;return value})
  expect(accentDark).toBe('#7cb0d8')
  const accentLight=await page.evaluate(()=>getComputedStyle(document.documentElement).getPropertyValue('--accent').trim())
  expect(accentLight).toBe('#3b6382')

  expect(errors).toEqual([])
  await page.close()
  console.log(`${lang}: system/light/dark tri-state, persistence, theme-color and slate palette passed`)
 }
} finally { await browser.close(); await new Promise(resolve=>server.httpServer.close(resolve)) }
