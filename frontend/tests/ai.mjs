import {chromium,expect} from '@playwright/test'
import {preview} from 'vite'
import {fileURLToPath} from 'node:url'
import {existsSync} from 'node:fs'

if(process.env.GEMSNOTE_AI_TEST_DESKTOP!=='true'){
 await import('./ai-harness.mjs')
}else{
const server=await preview({root:fileURLToPath(new URL('..',import.meta.url)),configFile:false,preview:{host:'127.0.0.1',port:0}})
const base=`http://127.0.0.1:${server.httpServer.address().port}`
const executablePath=['/usr/bin/chromium','/usr/bin/google-chrome'].find(existsSync)
let browser
try{
 browser=await chromium.launch({headless:true,...(executablePath?{executablePath}:{})})
 const page=await browser.newPage({viewport:{width:1400,height:1000}}),errors=[]
 page.on('pageerror',e=>errors.push(e.message))
 await page.addInitScript(()=>{localStorage.setItem('gemsnote:language','zh-CN');sessionStorage.setItem('gemsnote:api2-token','fixture-token')})
 const owner='507f1f77bcf86cd799439011',noteId='507f1f77bcf86cd799439012',book='507f1f77bcf86cd799439013',profileId='507f1f77bcf86cd799439014',sessionId='507f1f77bcf86cd799439015'
 let doc={Note:{NoteId:noteId,UserId:owner,NotebookId:book,Title:'Original',Tags:[],IsMarkdown:true,Usn:7},Content:'# Original body',Writable:true}
 let run,approvals=0,starts=0,saves=0,events=0
 let scopeBooks=[],scopeShared=[],scopeContent=false,scopeTransfers=false,scopeSelection,sessionsCreated=0,copyDoc,hasProfile=true
 const copyId='507f1f77bcf86cd799439088'
 const capabilities={Configured:true,Available:true,Tools:['propose_note_transfer']}
 const sharedId='507f1f77bcf86cd799439077'
 const scope=()=>({notebookIds:scopeBooks,...(scopeShared.length?{sharedNoteIds:scopeShared}:{}),includeContent:scopeContent,...(scopeTransfers?{allowTransfers:true}:{}),...(scopeSelection?{selection:scopeSelection}:{})})
 const desktop=process.env.GEMSNOTE_AI_TEST_DESKTOP==='true',remoteNote=desktop?'507f1f77bcf86cd799439099':noteId
 await page.route('**/api2/**',async route=>{
  const req=route.request(),url=new URL(req.url()),path=url.pathname
  expect(url.searchParams.has('token')).toBe(false)
  expect(req.headers().authorization).toBe('Bearer fixture-token')
  let data={Ok:true}
  if(path==='/api2/bootstrap')data={User:{UserId:owner},Host:desktop?'https://remote.example':undefined,Desktop:desktop,Notebooks:[{NotebookId:book,Title:'Book'}],SharedNotebooks:{},Tags:[],TotalNotes:1,AI:desktop?{Configured:false,Available:false,ProbeSupported:true}:capabilities}
  else if(path==='/api2/notes')data=[doc.Note]
  else if(path==='/api2/web/downloadStatus')data={Running:false}
  else if(path==='/api2/document')data=doc
  else if(path==='/api2/attachments')data={List:[]}
  else if(path==='/api2/ai/profiles')data={Ok:true,Profiles:hasProfile?[{id:profileId,label:'Fixture model',model:'fixture',version:1,default:true,baseUrl:'https://model.example/v1'}]:[]}
  else if(path==='/api2/ai/capabilities')data={Ok:true,AI:capabilities}
  else if(path==='/api2/ai/current-note'){expect(url.searchParams.get('noteId')).toBe(remoteNote);data={Ok:true,contentDigest:'d'.repeat(64),Note:{noteId:remoteNote,usn:doc.Note.Usn,content:doc.Content,markdown:true}}}
  else if(path==='/api2/ai/notebooks')data={Ok:true,Items:[{id:book,title:'Authorized book',parentId:''}],nextCursor:'',hasMore:false}
  else if(path==='/api2/ai/shared-notes')data={Ok:true,Items:[{id:sharedId,title:'Shared reference',ownerId:'507f1f77bcf86cd799439078',ownerName:'Another author'}],nextCursor:'',hasMore:false}
  else if(path==='/api2/desktop/ai/prepare')data={Ok:true,noteId:remoteNote,localNoteId:noteId,usn:doc.Note.Usn}
  else if(path==='/api2/desktop/ai/refresh'){
   const body=req.postDataJSON();expect(body.resultNoteId).toBe(run.resultNoteId);expect(Number(body.resultUsn)).toBe(run.resultUsn)
   if(copyDoc){expect(body.sourceNoteId).toBe(remoteNote);expect(body.targetNotebookId).toBe(book)}
   data={Ok:true,noteId:remoteNote,localNoteId:noteId,usn:doc.Note.Usn,resultLocalNoteId:copyDoc?copyId:noteId}
  }
  else if(path==='/api2/ai/sessions'){if(req.method()==='GET')data={Ok:true,Sessions:run&&['queued','running','awaiting_approval'].includes(run.status)?[{id:sessionId,profileId,profileVersion:1,activeRunId:run.id,scope:scope()}]:[]};else {const body=req.postDataJSON();expect(body.noteId).toBe(remoteNote);expect(body.scope).toEqual(scope());sessionsCreated++;data={Ok:true,Session:{id:sessionId}}}}
  else if(path===`/api2/ai/sessions/${sessionId}/runs`){
   if(req.method()==='GET'){await route.fulfill({json:{Ok:true,Runs:[run]}});return}
   const body=req.postDataJSON();expect(body.usn).toBe(doc.Note.Usn);if(scopeSelection)expect(body.includeContent).toBe(false);starts++
   run={id:`507f1f77bcf86cd7994390${20+starts}`,sessionId,noteId:remoteNote,status:'queued',error:'',message:body.message,answer:'',snapshot:{title:doc.Note.Title,content:doc.Content,tags:doc.Note.Tags,usn:doc.Note.Usn,markdown:true},proposal:null,proposalDigest:'a'.repeat(64),proposalStatus:''}
   data={Ok:true,Run:run}
  }else if(path.endsWith('/events')){
   const transfer=run.message==='Copy this note'?{operation:'copy',source:{noteId:remoteNote,notebookId:book,title:doc.Note.Title,tags:doc.Note.Tags,usn:doc.Note.Usn,markdown:true,contentDigest:'b'.repeat(64),metadataDigest:'c'.repeat(64)},sourceNotebook:{id:book,title:'Book',parentId:'',usn:1},targetNotebook:{id:book,title:'Authorized book',parentId:'',usn:1},resultNoteId:copyId,attachments:[],attachmentsDigest:'d'.repeat(64),totalBytes:0,access:{before:[{userId:owner,username:'Alice'}],after:[{userId:owner,username:'Bob'}],digest:'e'.repeat(64)}}:null
   events++;run={...run,status:'awaiting_approval',answer:'Review this draft <img src=x onerror=alert(1)>',proposal:transfer?{title:'',content:'',tags:null,transfer}:{title:'AI title',content:'# AI body',tags:['AI']},proposalStatus:'pending'}
   const frames=`id: ${events}-0\nevent: delta\ndata: ${JSON.stringify({text:run.answer})}\n\nevent: snapshot\ndata: ${JSON.stringify(run)}\n\nevent: end\ndata: {"status":"awaiting_approval"}\n\n`
   await route.fulfill({status:200,contentType:'text/event-stream',body:frames});return
  }else if(path.endsWith('/approve')){
   expect(req.postDataJSON().digest).toBe(run.proposalDigest);approvals++
   if(run.proposal.transfer)copyDoc={Note:{...doc.Note,NoteId:copyId,Usn:90},Content:doc.Content,Writable:true}
   else doc={Note:{...doc.Note,Title:run.proposal.title,Tags:run.proposal.tags,Usn:doc.Note.Usn+1},Content:run.proposal.content,Writable:true}
   run={...run,status:'completed',proposalStatus:'approved',resultUsn:copyDoc?90:doc.Note.Usn,resultNoteId:copyDoc?copyId:remoteNote};data={Ok:true,Run:run}
  }else if(path.endsWith('/cancel')||path.endsWith('/reject')){run={...run,status:'cancelled',proposalStatus:'rejected'};data={Ok:true,Run:run}}
  else if(path==='/api2/save'){saves++;const body=req.postDataJSON();doc={Note:{...doc.Note,Title:body.title,Usn:doc.Note.Usn+1},Content:body.content,Writable:true};data=doc}
  else if(path.includes('/ai/runs/'))data={Ok:true,Run:run}
  else{errors.push(`Unexpected API ${path}`)}
  await route.fulfill({json:data})
 })
 await page.goto(`${base}/note/${noteId}`)
 await page.getByRole('button',{name:'AI 助手',exact:true}).click()
 const panel=page.getByRole('region',{name:'AI 助手'})
 await panel.getByRole('textbox',{name:'给 AI 的消息'}).fill('Improve this note')
 await panel.getByRole('button',{name:'发送',exact:true}).click()
 await expect(panel.getByText('待确认的修改',{exact:true})).toBeVisible()
 const layout=await panel.evaluate(element=>{
  const messages=element.querySelector('.ai-messages'),header=element.querySelector('header'),form=element.querySelector('form'),select=header.querySelector('select'),style=getComputedStyle(select)
  return {messages:messages.getBoundingClientRect().height,header:header.getBoundingClientRect().height,form:form.getBoundingClientRect().height,color:style.color,background:style.backgroundColor}
 })
 expect(layout.messages).toBeGreaterThanOrEqual(120);expect(layout.header).toBeGreaterThan(20);expect(layout.form).toBeGreaterThan(50)
 expect(layout.color).not.toBe(layout.background)
 expect(doc.Content).toBe('# Original body');expect(approvals).toBe(0);expect(saves).toBe(0)
 await expect(panel.locator('img')).toHaveCount(0)
 await panel.getByRole('button',{name:'接受并保存'}).click()
 await expect(page.getByRole('textbox',{name:'笔记标题',exact:true})).toHaveValue('AI title')
 await expect(panel.getByText('已保存至服务端',{exact:true})).toBeVisible()
 expect(doc.Content).toBe('# AI body');expect(approvals).toBe(1)
 await panel.getByText('其他笔记本授权范围',{exact:false}).click()
 await panel.getByLabel('Authorized book',{exact:true}).check()
 await panel.getByLabel('Shared reference · Another author',{exact:true}).check()
 await panel.getByLabel('允许发送所选笔记本和共享笔记的正文',{exact:true}).check()
 scopeBooks=[book];scopeShared=[sharedId];scopeContent=true
 await panel.getByRole('textbox',{name:'给 AI 的消息'}).fill('Another change')
 await panel.getByRole('button',{name:'发送',exact:true}).click()
 await expect(panel.getByText('待确认的修改',{exact:true})).toBeVisible()
 expect(sessionsCreated).toBe(2)
 await page.getByRole('textbox',{name:'笔记标题',exact:true}).fill('My newer title')
 await panel.getByRole('button',{name:'接受并保存'}).click()
 await expect(panel.getByRole('alert')).toContainText('笔记已发生变化')
 expect(approvals).toBe(1)
 await panel.getByRole('button',{name:'拒绝',exact:true}).click()
 await expect(panel.getByText('待确认的修改',{exact:true})).toHaveCount(0)
 await panel.getByRole('textbox',{name:'给 AI 的消息'}).fill('Restore this scoped task')
 await panel.getByRole('button',{name:'发送',exact:true}).click()
 await expect(panel.getByText('待确认的修改',{exact:true})).toBeVisible()
 const startedBeforeReload=starts
 await page.reload()
 await page.getByRole('button',{name:'AI 助手',exact:true}).click()
 const restored=page.getByRole('region',{name:'AI 助手'})
 await expect(restored.getByText('待确认的修改',{exact:true})).toBeVisible()
 await expect(restored.locator('summary').filter({hasText:'其他笔记本授权范围'})).toContainText('(2/10)')
 await expect(restored.locator('summary').filter({hasText:'其他笔记本授权范围'})).toContainText('共享只读 1')
 await expect(restored.locator('summary').filter({hasText:'其他笔记本授权范围'})).toContainText('含正文')
 expect(starts).toBe(startedBeforeReload)
 await restored.getByRole('button',{name:'拒绝',exact:true}).click()
 await restored.locator('summary').filter({hasText:'其他笔记本授权范围'}).click()
 await restored.getByLabel('允许提出复制或移动提案（仍需逐次确认）',{exact:true}).check()
 scopeTransfers=true
 await restored.getByRole('textbox',{name:'给 AI 的消息'}).fill('Copy this note')
 await restored.getByRole('button',{name:'发送',exact:true}).click()
 await expect(restored.getByText('待确认的复制',{exact:true})).toBeVisible()
 await expect(restored.getByText('目标笔记本：Authorized book',{exact:true})).toBeVisible()
 await expect(restored.getByText('操作前可读取来源笔记：本人，以及：Alice',{exact:true})).toBeVisible()
 await expect(restored.getByText('操作后可读取结果笔记：本人，以及：Bob',{exact:true})).toBeVisible()
 const original=structuredClone(doc)
 await restored.getByRole('button',{name:'确认复制',exact:true}).click()
 await expect(restored.getByText('已保存至服务端',{exact:true})).toBeVisible()
 expect(approvals).toBe(2);expect(copyDoc.Note.NoteId).toBe(copyId);expect(doc).toEqual(original)
 await expect(page.getByRole('textbox',{name:'笔记标题',exact:true})).toHaveValue(original.Note.Title)
 await restored.getByRole('button',{name:'选择正文片段',exact:true}).click()
 const selectionDialog=page.getByRole('dialog',{name:'选择正文片段',exact:true})
 await expect(selectionDialog).toBeVisible()
 await expect(selectionDialog.getByRole('button',{name:'使用此片段'})).toBeDisabled()
 await selectionDialog.getByRole('textbox',{name:'选区原文'}).evaluate(field=>{field.setSelectionRange(2,4);field.dispatchEvent(new Event('select',{bubbles:true}))})
 await selectionDialog.getByLabel('允许提出替换此片段的提案',{exact:true}).check()
 await selectionDialog.getByRole('button',{name:'使用此片段'}).click()
 scopeSelection={usn:doc.Note.Usn,contentDigest:'d'.repeat(64),start:2,end:4,mode:'replace'}
 await expect(restored.getByLabel('包含当前笔记正文',{exact:true})).toBeDisabled()
 await expect(restored.getByLabel('包含当前笔记正文',{exact:true})).not.toBeChecked()
 await restored.getByRole('textbox',{name:'给 AI 的消息'}).fill('Use selected passage')
 await restored.getByRole('button',{name:'发送',exact:true}).click()
 await expect(restored.getByText('待确认的修改',{exact:true})).toBeVisible()
 const beforeSelectionReload=starts
 await page.reload();await page.getByRole('button',{name:'AI 助手',exact:true}).click()
 await expect(restored.getByText('仅替换选区',{exact:false})).toBeVisible()
 await expect(restored.getByLabel('包含当前笔记正文',{exact:true})).toBeDisabled()
 expect(starts).toBe(beforeSelectionReload)
 await restored.getByRole('button',{name:'拒绝',exact:true}).click()
 hasProfile=false
 const beforeEmpty=starts
 await page.reload();await page.getByRole('button',{name:'AI 助手',exact:true}).click()
 await expect(page.getByRole('link',{name:'前往账号配置 AI 模型',exact:true})).toHaveAttribute('href','/user/account')
 expect(starts).toBe(beforeEmpty)
 expect(errors).toEqual([])
 await page.close()
 console.log(`AI ${desktop?'Desktop':'Web'}: authenticated stream, server ID mapping, edit conflict and scoped copy confirmation/refresh verified`)
}finally{await browser?.close();await server.close()}
}
