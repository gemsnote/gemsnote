import {chromium,expect} from '@playwright/test'
import {preview} from 'vite'
import {fileURLToPath} from 'node:url'
import {existsSync} from 'node:fs'
const server=await preview({root:process.env.GEMSNOTE_FRONTEND_ROOT||fileURLToPath(new URL('..',import.meta.url)),configFile:false,preview:{host:'127.0.0.1',port:0}})
const executablePath=['/usr/bin/chromium','/usr/bin/google-chrome'].find(existsSync)
const browser=await chromium.launch({headless:true,...(executablePath?{executablePath}:{})})
try{
 const page=await browser.newPage({viewport:{width:1400,height:900}})
 await page.addInitScript(()=>localStorage.setItem('gemsnote:language','zh-CN'))
 const user='507f1f77bcf86cd799439011',root='507f1f77bcf86cd799439012',child='507f1f77bcf86cd799439013'
 let trashed=false,restored=false,purged=false,emptied=false;const calls=[]
 const childBook=()=>({NotebookId:child,ParentNotebookId:restored?'':root,Title:'Child',IsTrash:!restored,NumberNotes:1,Subs:[]})
 const rootBook=()=>({NotebookId:root,Title:'Folder',IsTrash:trashed,NumberNotes:1,Subs:restored?[]:[childBook()]})
 await page.route('**/api2/**',async route=>{
  const path=new URL(route.request().url()).pathname;let data={Ok:true}
  if(path==='/api2/bootstrap')data={Desktop:process.env.GEMSNOTE_DESKTOP==='1',User:{UserId:user,Username:'me'},Notebooks:!trashed?[rootBook()]:restored?[childBook()]:[],TrashNotebooks:trashed&&!purged?[rootBook()]:[],Tags:[],SharedUsers:[],SharedNotebooks:{},Sharing:{}}
  else if(path==='/api2/notebook/deleteNotebook'){const body=route.request().postDataJSON();expect(body).toMatchObject({notebookId:root,deleteNotes:'true'});trashed=true;calls.push(path)}
  else if(path==='/api2/notebook/restore'){const body=route.request().postDataJSON();expect(body.notebookId).toBe(child);restored=true;calls.push(path)}
  else if(path==='/api2/notebook/deleteTrash'){const body=route.request().postDataJSON();expect(body.notebookId).toBe(root);purged=true;calls.push(path)}
  else if(path==='/api2/trash/empty'){expect(route.request().postDataJSON()).toEqual({confirmed:true});emptied=true;purged=true;calls.push(path)}
  else if(path==='/api2/notes'){
   const body=route.request().postDataJSON();data=emptied||!body.trash?[]:body.notebookId===child?[{NoteId:'child-note',NotebookId:child,Title:'Child note',IsTrash:true}]:body.notebookId===root?[{NoteId:'root-note',NotebookId:root,Title:'Root note',IsTrash:true}]:[{NoteId:'loose',Title:'Loose trash',IsTrash:true}]
  }
  await route.fulfill({json:data})
 })
 await page.goto(`http://127.0.0.1:${server.httpServer.address().port}/note`)
 await page.locator('.notebook-row').first().hover();await page.locator('.notebook-more').first().click();await page.getByRole('menuitem',{name:'删除',exact:true}).click()
 await page.locator('.app-dialog input[type=checkbox]').check();await page.locator('.app-dialog').getByRole('button',{name:'确定',exact:true}).click();await expect.poll(()=>trashed).toBe(true)
 await page.getByRole('button',{name:'回收站',exact:true}).click()
 const folder=()=>page.locator('.trash-tree .trash-notebook-row').filter({hasText:'Folder'})
 const childRow=()=>page.locator('.trash-tree .trash-notebook-row').filter({hasText:'Child'})
 async function trashMenu(row,action){await row.hover();await row.locator('.notebook-more').click();await page.getByRole('menuitem',{name:action,exact:true}).click()}
 await expect(page.locator('.trash-root')).toHaveAttribute('aria-expanded','true')
 await expect(folder()).toContainText('Folder');await expect(childRow()).toHaveCount(0)
 await expect(page.locator('.note-list .trash-notebook-row')).toHaveCount(0)
 await expect(page.locator('.note-item')).toHaveCount(1);await expect(page.locator('.note-item')).toContainText('Loose trash')
 await folder().locator('.notebook-select').click();await expect(childRow()).toBeVisible();await expect(page.locator('.note-item')).toContainText('Root note')
 // Nested notebooks collapse/expand independently, and never enter the note list.
 await folder().locator('.notebook-select').click();await expect(childRow()).toHaveCount(0)
 await folder().locator('.notebook-select').click();await expect(childRow()).toBeVisible()
 await childRow().locator('.notebook-select').click();await expect(page.locator('.note-item')).toContainText('Child note');await expect(page.locator('.note-list h2')).toHaveText('Child')
 await childRow().hover();await childRow().locator('.notebook-more').click();await expect(page.getByRole('menuitem',{name:'永久删除',exact:true})).toBeVisible();await page.getByRole('menuitem',{name:'恢复笔记本',exact:true}).click()
 await page.locator('.app-dialog').getByRole('button',{name:'取消',exact:true}).click();expect(restored).toBe(false)
 await trashMenu(childRow(),'恢复笔记本');await page.locator('.app-dialog').getByRole('button',{name:'确定',exact:true}).click();await expect.poll(()=>restored).toBe(true)
 await expect(page.locator('.notebooks > .notebook-scroll > .notebook-row .notebook-select').filter({hasText:'Child'})).toBeVisible()
 await expect(page.locator('.note-list h2')).toHaveText('回收站')
 await trashMenu(folder(),'永久删除');await page.locator('.app-dialog').getByRole('button',{name:'确定',exact:true}).click();await expect.poll(()=>purged).toBe(true)
 await expect(page.locator('.trash-tree .trash-notebook-row')).toHaveCount(0);expect(calls.length).toBe(3)
 // Re-open a trash subtree and verify that clearing still targets all Trash.
 purged=false;await page.reload();await page.getByRole('button',{name:'回收站',exact:true}).click();await folder().locator('.notebook-select').click()
 await expect(page.locator('.note-list .trash-notebook-row')).toHaveCount(0)
 await page.getByRole('button',{name:'清空回收站',exact:true}).click();await expect(page.locator('.app-dialog')).toContainText('所有笔记本和笔记')
 await page.locator('.app-dialog').getByRole('button',{name:'取消',exact:true}).click();expect(emptied).toBe(false);expect(calls.length).toBe(3)
 await page.getByRole('button',{name:'清空回收站',exact:true}).click();await page.locator('.app-dialog').getByRole('button',{name:'确定',exact:true}).click()
 await expect.poll(()=>emptied).toBe(true);await expect(page.locator('.trash-tree .trash-notebook-row')).toHaveCount(0);await expect(page.locator('.note-item')).toHaveCount(0)
 await expect(page.locator('.notebook-select').filter({hasText:'Child'})).toBeVisible();expect(calls.length).toBe(4)
 console.log('Sidebar trash hierarchy, note-only list, notebook actions and empty-trash confirmation passed')
}finally{await browser.close();await server.close()}
