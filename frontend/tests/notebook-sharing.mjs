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
  if(path==='/api2/bootstrap')data={User:{UserId:own,Username:'me'},Notebooks:[{NotebookId:own,Title:'My book',Subs:[],NumberNotes:0},...(copied?[{NotebookId:created,Title:'Shared book',NumberNotes:1}]:[])],Tags:[],SharedUsers:[{UserId:author,Username:'Author'}],SharedNotebooks:{[author]:[{NotebookId:shared,Title:'Shared book'}]},Sharing:{Owners:[{UserId:author,Username:'Author',NoteIds:['shared-note']}],Suggestions:[{Username:'reader'}],Placements:{'shared-note':own},PlacedShares:[{NoteId:'shared-note',NotebookId:own,UserId:author,IsShared:true,Title:'Old placement'}]}}
  else if(path==='/api2/notes'||path==='/api2/share/listShareNotes')data=[]
  else if(path==='/api2/notebook/shareMembers')data={Ok:true,Users:users}
  else if(path==='/api2/share/copyTargets'){await new Promise(resolve=>setTimeout(resolve,150));data={Ok:true,Targets:copied?[{id:created,title:'Shared book',usn:7,parentId:''}]:[]}}
  else if(path==='/api2/notebook/share'){
   expect(route.request().headers()['content-type']).toBe('application/json');const body=route.request().postDataJSON();calls.push({path,body});users.push({UserId:author,Username:body.identity})
  }else if(path==='/api2/notebook/unshare'){const body=route.request().postDataJSON();calls.push({path,body});expect(body).toEqual({notebookId:own,toUserId:author,includeChildren:true});users.length=0
  }else if(path==='/api2/notebook/copyShared'){const body=route.request().postDataJSON();calls.push({path,body});copied=true;data={Ok:true,CopyId:body.copyId,NotebookId:created,CopiedNotes:1,TotalNotes:1,Complete:true}}
  if(path==='/api2/bootstrap'&&users.length)data.Sharing.Recipients=[{UserId:author,Username:'reader',NoteIds:['sent-note'],DirectNoteIds:[],NotebookIds:[own]}]
  await route.fulfill({json:data})
 })
 await page.goto(`http://127.0.0.1:${server.httpServer.address().port}/note`)
 await expect(page.locator('.note-item')).toHaveCount(0)
 await expect(page.locator('.notebook-select small').first()).toHaveText('0')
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
 await page.locator('.sharing-recipient > button').click()
 await expect(page.locator('.sharing-recipient .shared-notebook-row')).toContainText('My book')
 await expect(page.locator('.note-list h2')).toHaveText('reader')
 await page.locator('.sharing-recipient .shared-notebook-row button').first().click()
 await expect(page.locator('.note-list h2')).toHaveText('My book')
 await page.locator('.sharing-owner > button').filter({hasText:'Author'}).click()
 await expect(page.locator('.sharing-owner > button small')).toHaveText('1')
 await page.locator('.sharing-owner .shared-notebook-row').hover()
 await page.locator('.sharing-owner .shared-notebook-row .notebook-more').click()
 await page.getByRole('menuitem',{name:'复制到我的账号',exact:true}).click()
 dialog=page.getByRole('dialog')
 await dialog.getByRole('button',{name:'复制',exact:true}).click()
 await expect.poll(()=>copied).toBe(true)
 expect(calls[1]).toMatchObject({path:'/api2/notebook/copyShared',body:{notebookId:shared,ownerId:author,parentNotebookId:'',includeChildren:true,batchSize:100}})
 expect(calls[1].body.copyId).toMatch(/^[0-9a-f]{24}$/)
 await expect(dialog).toHaveCount(0)
 async function repeatCopy(){
  await page.locator('.sharing-owner .shared-notebook-row').hover();await page.locator('.sharing-owner .notebook-more').click()
  await page.getByRole('menuitem',{name:'复制到我的账号',exact:true}).click()
  await page.locator('.dialog-surface').getByRole('button',{name:'复制',exact:true}).click()
  await expect(page.locator('.copy-confirm-dialog')).toBeVisible()
  await page.waitForTimeout(400)
  await expect(page.locator('.copy-confirm-dialog').getByRole('button',{name:'取消',exact:true})).toBeInViewport()
  await expect(page.getByRole('dialog')).toHaveCount(1)
  await expect.poll(()=>page.locator('.copy-confirm-dialog').evaluate(el=>el.contains(document.activeElement))).toBe(true)
 }
 await repeatCopy()
 await page.locator('.copy-confirm-dialog').getByRole('button',{name:'取消',exact:true}).click()
 expect(calls.length).toBe(2)
 await expect(page.getByRole('dialog',{name:'复制共享笔记本 · Shared book'})).toBeVisible()
 await page.locator('.dialog-surface').getByRole('button',{name:'复制',exact:true}).click()
 await page.locator('.copy-confirm-dialog').getByRole('button',{name:'更新旧副本',exact:true}).click()
 await expect.poll(()=>calls.length).toBe(3)
 expect(calls[2].body.copyMode).toBe('update');expect(calls[2].body.targetId).toBe(created);expect(calls[2].body.usn).toBe(7)
 await expect(page.locator('.dialog-surface')).toHaveCount(0)
 await repeatCopy()
 await page.locator('.copy-confirm-dialog').getByRole('button',{name:'复制新副本',exact:true}).click()
 await expect.poll(()=>calls.length).toBe(4)
 expect(calls[3].body.copyMode).toBe('new')
 await expect(page.locator('.dialog-surface')).toHaveCount(0)
 await page.locator('.sharing-recipient .shared-notebook-row').hover()
 await page.locator('.sharing-recipient .notebook-more').click()
 await page.getByRole('menuitem',{name:'取消共享',exact:true}).click()
 await expect(page.locator('.app-dialog')).toContainText('reader')
 await page.locator('.app-dialog').getByRole('button',{name:'取消',exact:true}).click()
 expect(calls.length).toBe(4)
 await page.locator('.sharing-recipient .shared-notebook-row').hover()
 await page.locator('.sharing-recipient .notebook-more').click()
 await page.getByRole('menuitem',{name:'取消共享',exact:true}).click()
 await page.locator('.app-dialog').getByRole('button',{name:'确定',exact:true}).click()
 await expect(page.locator('.sharing-recipient')).toHaveCount(0)
 expect(calls[4].path).toBe('/api2/notebook/unshare')
 await expect(page.locator('.notebook-select').filter({hasText:'My book'})).toBeVisible()
 console.log('Notebook sharing, username suggestions, read-only copy entry and JSON payloads passed')
}finally{await browser.close();await server.close()}
