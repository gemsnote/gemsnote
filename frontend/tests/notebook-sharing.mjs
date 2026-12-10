import {chromium,expect} from '@playwright/test'
import {preview} from 'vite'
import {fileURLToPath} from 'node:url'
import {existsSync} from 'node:fs'
const server=await preview({root:fileURLToPath(new URL('..',import.meta.url)),configFile:false,preview:{host:'127.0.0.1',port:0}})
const executablePath=['/usr/bin/chromium','/usr/bin/google-chrome'].find(existsSync)
const browser=await chromium.launch({headless:true,...(executablePath?{executablePath}:{})})
try{
 const page=await browser.newPage({viewport:{width:1400,height:900}})
 page.on('pageerror',error=>console.error(error.message))
 await page.addInitScript(()=>localStorage.setItem('gemsnote:language','zh-CN'))
 const own='507f1f77bcf86cd799439011',shared='507f1f77bcf86cd799439012',author='507f1f77bcf86cd799439013',created='507f1f77bcf86cd799439014'
 const calls=[],users=[];let copied=false
 await page.route('**/api2/**',async route=>{
  const path=new URL(route.request().url()).pathname
  let data={Ok:true}
  if(path==='/api2/bootstrap')data={User:{UserId:own,Username:'me'},Notebooks:[{NotebookId:own,Title:'My book',Subs:[],NumberNotes:0},...(copied?[{NotebookId:created,Title:'Shared book',NumberNotes:1}]:[])],Tags:[],SharedNotebooks:{[author]:[{NotebookId:shared,Title:'Shared book'}]},Sharing:{Suggestions:[{Username:'reader'}]}}
  else if(path==='/api2/notes'||path==='/api2/share/listShareNotes')data=[]
  else if(path==='/api2/notebook/shareMembers')data={Ok:true,Users:users}
  else if(path==='/api2/notebook/share'){
   expect(route.request().headers()['content-type']).toBe('application/json');const body=route.request().postDataJSON();calls.push({path,body});users.push({UserId:author,Username:body.identity})
  }else if(path==='/api2/notebook/copyShared'){const body=route.request().postDataJSON();calls.push({path,body});copied=true;data={Ok:true,NotebookId:created,CopiedNotes:1}}
  await route.fulfill({json:data})
 })
 await page.goto(`http://127.0.0.1:${server.httpServer.address().port}/note`)
 await page.locator('.notebook-row').first().hover()
 await page.locator('.notebook-more').first().click()
 await expect(page.getByRole('menuitem',{name:'移动',exact:true})).toBeVisible()
 await expect(page.getByRole('menuitem',{name:'复制',exact:true})).toHaveCount(0)
 await page.getByRole('menuitem',{name:'共享',exact:true}).click()
 await expect(page.getByRole('dialog')).toBeVisible({timeout:3000})
 let dialog=page.getByRole('dialog')
 await dialog.getByRole('combobox').fill('reader')
 await dialog.getByRole('button',{name:'添加共享',exact:true}).click()
 await expect(dialog).toContainText('reader')
 expect(calls[0]).toEqual({path:'/api2/notebook/share',body:{notebookId:own,identity:'reader',includeChildren:true}})
 await dialog.getByRole('button',{name:'取消',exact:true}).click()
 await page.locator('.shared-notebook-row').hover()
 await page.locator('.shared-notebook-row .notebook-more').click()
 await page.getByRole('menuitem',{name:'复制到我的账号',exact:true}).click()
 dialog=page.getByRole('dialog')
 await dialog.getByRole('button',{name:'复制',exact:true}).click()
 await expect.poll(()=>copied).toBe(true)
 expect(calls[1]).toEqual({path:'/api2/notebook/copyShared',body:{notebookId:shared,ownerId:author,parentNotebookId:'',includeChildren:true}})
 await expect(dialog).toHaveCount(0)
 console.log('Notebook sharing, username suggestions, read-only copy entry and JSON payloads passed')
}finally{await browser.close();await server.close()}
