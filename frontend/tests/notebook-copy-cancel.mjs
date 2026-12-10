import {chromium,expect} from '@playwright/test'
import {preview} from 'vite'
import {fileURLToPath} from 'node:url'
import {existsSync} from 'node:fs'
const server=await preview({root:fileURLToPath(new URL('..',import.meta.url)),configFile:false,preview:{host:'127.0.0.1',port:0}})
const executablePath=['/usr/bin/chromium','/usr/bin/google-chrome'].find(existsSync)
const browser=await chromium.launch({headless:true,...(executablePath?{executablePath}:{})})
try{
 const page=await browser.newPage({viewport:{width:1400,height:900}})
 await page.addInitScript(()=>localStorage.setItem('gemsnote:language','zh-CN'))
 const own='507f1f77bcf86cd799439011',shared='507f1f77bcf86cd799439012',owner='507f1f77bcf86cd799439013',root='507f1f77bcf86cd799439014'
 let batches=0,cancels=0,resumes=0,id='',done=false,release
 const held=new Promise(resolve=>release=resolve)
 const receipt=(complete=false,cancelled=false)=>({Ok:true,CopyId:id,NotebookId:root,CopiedNotes:complete?200:3,TotalNotes:200,Complete:complete,CancelRequested:cancelled,Cancelled:cancelled})
 await page.route('**/api2/**',async route=>{
  const path=new URL(route.request().url()).pathname
  let data={Ok:true}
  if(path==='/api2/bootstrap')data={User:{UserId:own,Username:'me'},Notebooks:done?[{NotebookId:root,Title:'Copy',NumberNotes:200}]:[],Tags:[],SharedUsers:[{UserId:owner,Username:'Author'}],SharedNotebooks:{[owner]:[{NotebookId:shared,Title:'Source'}]},Sharing:{Owners:[{UserId:owner,Username:'Author',NoteIds:[]}]}}
  else if(path==='/api2/notes'||path==='/api2/share/listShareNotes')data=[]
  else if(path==='/api2/share/copyTargets')data={Ok:true,Targets:[]}
  else if(path==='/api2/notebook/copyShared'){
   const body=route.request().postDataJSON();expect(body.batchSize).toBe(100)
   if(++batches===1){id=body.copyId;await held;data=receipt(false,true)}else{expect(body.copyId).toBe(id);done=true;data=receipt(true)}
  }else if(path==='/api2/notebook/cancelCopy'){
   expect(route.request().postDataJSON()).toEqual({copyId:id});cancels++;release();data={...receipt(false,cancels>1),CancelRequested:true}
  }else if(path==='/api2/notebook/resumeCopy'){expect(route.request().postDataJSON()).toEqual({copyId:id});resumes++}
  await route.fulfill({json:data}).catch(()=>{})
 })
 await page.goto(`http://127.0.0.1:${server.httpServer.address().port}/note`)
 await page.locator('.sharing-owner > button').click();await page.locator('.sharing-owner .shared-notebook-row').hover();await page.locator('.sharing-owner .notebook-more').click()
 await page.getByRole('menuitem',{name:'复制到我的账号',exact:true}).click()
 const dialog=page.locator('.dialog-surface')
 await dialog.getByRole('button',{name:'复制',exact:true}).click();await expect.poll(()=>batches).toBe(1)
 await expect(dialog.getByRole('progressbar')).toBeVisible();await dialog.getByRole('button',{name:'取消复制',exact:true}).click()
 await expect(dialog.getByRole('status')).toContainText('已取消复制：3 / 200 篇')
 await expect(dialog.getByRole('button',{name:'继续复制',exact:true})).toBeEnabled();expect(batches).toBe(1);expect(cancels).toBeGreaterThanOrEqual(2)
 await dialog.getByRole('button',{name:'继续复制',exact:true}).click()
 await expect(dialog).toHaveCount(0);expect(batches).toBe(2);expect(resumes).toBe(1)
 console.log('Notebook copy cancellation, progress and continuation with the same ID passed')
}finally{await browser.close();await server.close()}
