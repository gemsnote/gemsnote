import {chromium,expect} from '@playwright/test'
import {preview} from 'vite'
import {fileURLToPath} from 'node:url'
import {existsSync} from 'node:fs'
const server=await preview({root:fileURLToPath(new URL('..',import.meta.url)),configFile:false,preview:{host:'127.0.0.1',port:0}})
const base=`http://127.0.0.1:${server.httpServer.address().port}`
const executablePath=['/usr/bin/chromium','/usr/bin/google-chrome'].find(existsSync)
const browser=await chromium.launch({headless:true,...(executablePath?{executablePath}:{})})
try{
 const page=await browser.newPage({viewport:{width:1500,height:1000}}),errors=[],writes=[],contexts=[]
 const a='507f1f77bcf86cd799439011',b='507f1f77bcf86cd799439012',note='507f1f77bcf86cd799439013',second='507f1f77bcf86cd799439014'
 let parentA='',parentB=a,titleB='Child',counter=0,mutated=false
 const docs=[note,second].map((id,index)=>({Note:{NoteId:id,UserId:a,Title:index?'Second':'First',NotebookId:a,Tags:[],Usn:1,IsMarkdown:true},Content:`Body ${index}`,Writable:true}))
 page.on('pageerror',error=>errors.push(error.message))
 await page.addInitScript(()=>{localStorage.setItem('gemsnote:language','zh-CN');sessionStorage.setItem('gemsnote:api2-token','fixture')})
 await page.route('**/api2/**',async route=>{
  const req=route.request(),url=new URL(req.url()),path=url.pathname,params=req.postData()?req.headers()['content-type']?.includes('json')?req.postDataJSON():Object.fromEntries(new URLSearchParams(req.postData())):Object.fromEntries(url.searchParams)
  let data={Ok:true}
  if(path==='/api2/bootstrap'){
   const first={NotebookId:a,Title:'Parent',Usn:mutated?3:1,ParentNotebookId:parentA,Subs:[]},child={NotebookId:b,Title:titleB,Usn:mutated?4:2,ParentNotebookId:parentB,Subs:[]}
   if(parentB===a)first.Subs.push(child);else if(parentA===b)child.Subs.push(first)
   data={User:{UserId:a,Username:'fixture'},AI:{Configured:true},Notebooks:[...(!parentA?[first]:[]),...(!parentB?[child]:[])],Tags:[],SharedNotebooks:{}}
  }else if(path==='/api2/notes')data=docs.map(doc=>doc.Note)
  else if(path==='/api2/document')data=docs.find(doc=>doc.Note.NoteId===params.noteId)
  else if(path==='/api2/attachments'||path==='/api2/groups')data=[]
  else if(path==='/api2/ai/profiles')data={Ok:true,Profiles:[{id:a,label:'Model',model:'fixture',version:1,default:true}]}
  else if(path==='/api2/ai/capabilities')data={Ok:true,AI:{Configured:true}}
  else if(path==='/api2/ai/proxy'){
   contexts.push(params.messages[0].content)
   const last=params.messages.at(-1),prompt=params.messages.findLast(item=>item.role==='user')?.content
   const tool=last.role==='user'?(prompt==='Reorganize'?{name:'organize_notebooks',args:{changes:[{notebookId:a,parentNotebookId:b},{notebookId:b,parentNotebookId:'',title:'Promoted'}]}}:prompt==='Read default'?{name:'read_note',args:{}}:prompt==='Search'?{name:'search_notebooks',args:{query:'Child'}}:null):null
   await route.fulfill({contentType:'text/event-stream',body:'event: result\ndata: '+JSON.stringify({message:{role:'assistant',content:tool?'':'Finished '+prompt,...(tool?{tool_calls:[{id:'tool'+(++counter),type:'function',function:{name:tool.name,arguments:JSON.stringify(tool.args)}}]}:{})}})+'\n\n'});return
  }else if(path==='/api2/notebook/moveNotebook'){
   writes.push(params);mutated=true
   if(params.notebookId===a)parentA=params.parentNotebookId;else parentB=params.parentNotebookId
  }else if(path==='/api2/notebook/updateNotebookTitle'){writes.push(params);titleB=params.title}
  else throw new Error('Unexpected fixture endpoint '+path)
  await route.fulfill({json:data})
 })
 await page.goto(base+'/note')
 await page.getByRole('button',{name:'AI 助手',exact:true}).click()
 const panel=page.getByRole('dialog',{name:'AI 助手',exact:true}),input=panel.getByRole('textbox',{name:'给 AI 的消息'})
 await expect(panel.locator('.current-context')).toContainText('所有笔记和笔记本')
 await panel.getByRole('combobox',{name:'授权',exact:true}).selectOption('full')
 await input.fill('Search');await input.press('Enter');await expect(panel.getByText('Finished Search',{exact:true})).toBeVisible()
 await input.fill('Reorganize');await input.press('Enter')
 await expect(panel.locator('.permission')).toContainText('Parent / Child → Promoted');expect(writes).toHaveLength(0)
 await panel.getByRole('button',{name:'允许',exact:true}).click()
 await expect(panel.getByText('Finished Reorganize',{exact:true})).toBeVisible();expect(writes).toHaveLength(3)
 expect(writes.slice(0,2)).toEqual([{notebookId:b,parentNotebookId:''},{notebookId:a,parentNotebookId:b}])
 await page.locator('.note-item').filter({hasText:'First'}).click();await expect(panel.locator('.current-context')).toContainText('First')
 await input.fill('Read default');await input.press('Enter');await expect(panel.getByText('Finished Read default',{exact:true})).toBeVisible()
 expect(contexts.at(-1)).toContain('"id":"'+note+'"')
 await page.locator('.note-item').filter({hasText:'Second'}).click();await expect(panel.locator('.current-context')).toContainText('Second')
 await input.fill('Second context');await input.press('Enter');await expect(panel.getByText('Finished Second context',{exact:true})).toBeVisible()
 expect(contexts.at(-1)).toContain('"id":"'+second+'"')
 await page.getByRole('button',{name:'用户菜单',exact:true}).click();await page.getByRole('menuitem',{name:'账号',exact:true}).click()
 await expect(page).toHaveURL(base+'/member');await expect(panel.getByText('Finished Search',{exact:true})).toBeVisible()
 await page.getByRole('link',{name:'返回',exact:true}).click();await expect(panel).toBeVisible()
 await page.setViewportSize({width:1050,height:720});const box=await panel.boundingBox();expect(box.x).toBeGreaterThanOrEqual(8);expect(box.x+box.width).toBeLessThanOrEqual(1042)
 expect(errors).toEqual([])
 console.log('Global AI: empty workspace, notebook search/reorganization approval, cycle-safe API2 execution, current-note changes, cross-page conversation and viewport bounds passed')
}finally{await browser.close();await server.close()}
