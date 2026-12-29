import {chromium,expect} from '@playwright/test'
import {preview} from 'vite'
import {fileURLToPath} from 'node:url'
import {existsSync} from 'node:fs'
const server=await preview({root:fileURLToPath(new URL('..',import.meta.url)),configFile:false,preview:{host:'127.0.0.1',port:0}})
const executablePath=['/usr/bin/chromium','/usr/bin/google-chrome'].find(existsSync)
const browser=await chromium.launch({headless:true,...(executablePath?{executablePath}:{})})
try{
 for(const desktop of [false,true])for(const english of [false,true]){
  const page=await browser.newPage({viewport:{width:1400,height:950}}),errors=[]
  page.on('pageerror',error=>errors.push(error.message))
  const owner='507f1f77bcf86cd799439011',id='507f1f77bcf86cd799439012',profile='507f1f77bcf86cd799439014',host=desktop?'https://fixture.example':''
  await page.addInitScript(({owner,id,profile,host,english})=>{
   localStorage.setItem('gemsnote:language',english?'en-US':'zh-CN')
   sessionStorage.setItem('gemsnote:api2-token','fixture-token')
   const messages=Array.from({length:40},(_,i)=>({role:i%2?'assistant':'user',text:`History ${i}\n`+'Previously discussed text.\n'.repeat(5)}))
   const key=`gemsnote:ai-harness:${host}:${owner}:global`
   if(!sessionStorage.getItem(key)&&!sessionStorage.getItem('fixture-account-only'))sessionStorage.setItem(key,JSON.stringify({version:2,activeSessionId:profile,sessions:[{id:profile,noteId:id,title:'Recent conversation',updatedAt:2000,state:{conversationId:profile,messages:messages.map(m=>({role:m.role,content:m.text}))},messages,profile,grants:[],mcpDisabled:[],mcpDisabledTools:[]}]}))
  },{owner,id,profile,host,english})
  let releaseRead,releaseProxy,holdRead=false,holdProxy=false,fail=false,proxyCalls=0,lastProxyRequest,accountOnly=false,accountSaves=0,requestedNoteId
  let releaseSessions,holdSessions=false
  const nextProfile='507f1f77bcf86cd799439015'
  const doc={Note:{NoteId:id,UserId:owner,NotebookId:profile,Title:'Fixture',Tags:[],Usn:1,IsMarkdown:true},Content:'Body',Writable:true}
  const secondNote='507f1f77bcf86cd799439016',secondSession='507f1f77bcf86cd799439017',thirdNote='507f1f77bcf86cd799439018'
  const secondDoc={...doc,Note:{...doc.Note,NoteId:secondNote,Title:'Other note'}}
  const thirdDoc={...doc,Note:{...doc.Note,NoteId:thirdNote,Title:'Unlinked note'}}
  await page.route('**/api2/**',async route=>{
   const url=new URL(route.request().url())
   const path=url.pathname
   if(path==='/api2/ai/client-sessions'&&route.request().method()==='GET'){
    requestedNoteId=url.searchParams.get('noteId')
    if(holdSessions){holdSessions=false;await new Promise(resolve=>releaseSessions=resolve)}
   }
   let data={Ok:true}
   if(path==='/api2/bootstrap')data={Desktop:desktop,Host:host,User:{UserId:owner},AI:{Configured:true},Notebooks:[{NotebookId:profile,Title:"Fixture book",NumberNotes:1}],Tags:[]}
   else if(path==='/api2/notes')data=[doc.Note,secondDoc.Note,thirdDoc.Note]
   else if(path==='/api2/document'){
    if(holdRead){holdRead=false;await new Promise(resolve=>releaseRead=resolve)}
    const noteId=route.request().postDataJSON()?.noteId
    data=noteId===secondNote?secondDoc:noteId===thirdNote?thirdDoc:doc
   }
   else if(path==='/api2/attachments')data=[]
   else if(path==='/api2/ai/profiles')data={Ok:true,Profiles:[{id:profile,label:'Fixture',model:'fixture',version:1,default:true},{id:nextProfile,label:'Second model',model:'other',version:2}]}
   else if(path==='/api2/ai/client-sessions'&&route.request().method()==='GET')data={Ok:true,Sessions:[{id:profile,noteId:id,title:'Account conversation',updatedAt:'1970-01-01T00:00:01Z',snapshot:accountOnly?{state:{},messages:[{role:'user',text:'Saved question'},{role:'assistant',text:'Saved answer'}],profile,mode:'read'}:JSON.stringify({id:profile,noteId:id,title:'Old conversation',updatedAt:1000,state:{conversationId:profile,messages:[]},messages:[{role:'user',text:'Old history'}],profile,grants:[],mcpDisabled:[],mcpDisabledTools:[]})},...(accountOnly?[{id:secondSession,noteId:secondNote,title:'Other conversation',updatedAt:'1970-01-01T00:00:01Z',snapshot:{state:{},messages:[{role:'user',text:'Saved for other note'}],profile,mode:'full'}}]:[])]}
   else if(path==='/api2/ai/client-sessions'){if(accountOnly)accountSaves++;await route.fulfill({status:500,json:{Ok:false,Msg:'aiOperationFailed'}});return}
   else if(path==='/api2/ai/proxy'){
    proxyCalls++
    lastProxyRequest=route.request().postDataJSON()
    if(holdProxy){holdProxy=false;await new Promise(resolve=>releaseProxy=resolve)}
    if(fail){await route.fulfill({status:502,json:{Ok:false,Msg:'aiProviderUnavailable'}});return}
    await route.fulfill({contentType:'text/event-stream',body:'event: result\ndata: '+JSON.stringify({message:{role:'assistant',content:'New answer\n'+'More answer text.\n'.repeat(70)}})+'\n\n'});return
   }
   await route.fulfill({json:data})
  })
  await page.goto(`http://127.0.0.1:${server.httpServer.address().port}/note/${id}`)
  await expect(page.locator('.toolbar-title')).toHaveValue('Fixture')
  const entry=page.getByRole('button',{name:english?'AI assistant':'AI 助手',exact:true})
  await entry.click()
  const panel=page.getByRole('dialog',{name:english?'AI assistant':'AI 助手',exact:true}),history=panel.locator('.conversation'),jump=panel.getByRole('button',{name:english?'Jump to latest message':'跳到最新消息'}),input=panel.getByRole('textbox',{name:english?'Message to AI':'给 AI 的消息'})
  await expect(panel.locator('article')).toHaveCount(40)
  await expect(panel.getByRole('combobox',{name:english?'Model':'模型'})).toContainText('Fixture')
  const distance=()=>history.evaluate(el=>el.scrollHeight-el.scrollTop-el.clientHeight)
  await expect.poll(distance).toBeLessThan(2)
  await history.evaluate(el=>el.scrollTop=0);await expect(jump).toBeVisible()
  await page.getByRole('button',{name:/^Other note/}).click()
  await expect(page.locator('.toolbar-title')).toHaveValue('Other note')
  const switchPrompt=panel.locator('.session-switch')
  await expect(switchPrompt).toBeInViewport()
  await expect.poll(distance).toBeLessThan(2)
  await page.locator('.note-item').filter({hasText:'Fixture'}).click()
  await expect(page.locator('.toolbar-title')).toHaveValue('Fixture')
  await panel.getByRole('button',{name:english?'Close':'收起',exact:true}).click();await entry.click()
  await expect.poll(distance).toBeLessThan(2);await expect(jump).toHaveCount(0)
  const model=panel.getByRole('combobox',{name:english?'Model':'模型'})
  const authorization=panel.getByRole('combobox',{name:english?'Authorization':'授权'})
  await expect(authorization).toHaveValue('ask')
  await authorization.selectOption('read')
  await model.selectOption(nextProfile)
  await expect(model).toHaveValue(nextProfile)
  await expect(authorization).toHaveValue('read')
  await expect(panel.locator('article')).toHaveCount(40)
  expect(proxyCalls).toBe(0)
  const saved=await page.evaluate(key=>JSON.parse(sessionStorage.getItem(key)),`gemsnote:ai-harness:${host}:${owner}:global`)
  expect(saved.activeSessionId).toBe(profile)
  expect(saved.sessions).toHaveLength(1)
  expect(saved.sessions[0].profile).toBe(nextProfile)
  expect(saved.sessions[0].mode).toBe('read')
  await history.evaluate(el=>el.scrollTop=0);await expect(jump).toBeVisible()
  holdRead=true;holdProxy=true
  await input.fill('New request');await input.press('Enter')
  await expect(panel.getByRole('status')).toContainText(english?'Working':'正在处理')
  await expect.poll(distance).toBeLessThan(2)
  await expect.poll(()=>!!releaseRead).toBe(true)
  expect(proxyCalls).toBe(0) // Feedback must precede metadata checks and LLM response.
  releaseRead();await expect.poll(()=>!!releaseProxy).toBe(true)
  expect(lastProxyRequest).toMatchObject({profileId:nextProfile,profileVersion:2,conversationId:profile})
  expect(lastProxyRequest.messages).toContainEqual(expect.objectContaining({role:'user',content:expect.stringContaining('History 0')}))
  expect(lastProxyRequest.messages.at(-1)).toEqual({role:'user',content:'New request'})
  await history.evaluate(el=>el.scrollTop=0);await expect(jump).toBeVisible()
  releaseProxy();await expect(panel.getByRole('status')).toHaveCount(0)
  await expect.poll(()=>history.evaluate(el=>el.scrollTop)).toBe(0)
  await jump.click();await expect.poll(distance).toBeLessThan(2);await expect(jump).toHaveCount(0)
  {
   const stop=panel.getByRole('button',{name:english?'Stop current AI operation':'停止当前 AI 操作'})
   await expect(stop).toHaveCount(0)
   const assistantReplies=await panel.locator('article.assistant').count()
   const cancelled=page.waitForEvent('requestfailed',request=>new URL(request.url()).pathname==='/api2/ai/proxy')
   releaseProxy=undefined;holdProxy=true
   await input.fill('Request to stop');await input.press('Enter')
   await expect.poll(()=>!!releaseProxy).toBe(true)
   const status=panel.locator('.status')
   await expect(stop).toBeVisible()
   const rightInset=await status.evaluate(row=>row.getBoundingClientRect().right-row.querySelector('button').getBoundingClientRect().right)
   expect(rightInset).toBeLessThanOrEqual(16)
   await stop.click()
   await cancelled
   releaseProxy()
   await expect(stop).toHaveCount(0)
   await expect(input).toBeEnabled()
   await expect(panel.locator('article.assistant')).toHaveCount(assistantReplies)
  }
  fail=true
  await input.fill('Fail request');await input.press('Enter')
  await expect(panel.getByRole('alert')).toBeVisible();await expect(panel.getByRole('status')).toHaveCount(0)
  await expect.poll(distance).toBeLessThan(2)
  expect(errors).toEqual([])
  await panel.evaluate(async el=>{await Promise.all(el.getAnimations().map(a=>a.finished.catch(()=>{})))})
  const before=await panel.boundingBox()
  await page.mouse.move(before.x+30,before.y+15);await page.mouse.down();await page.mouse.move(350,150,{steps:8});await page.mouse.up()
  const moved=await panel.boundingBox()
  await panel.getByRole('button',{name:english?'Close':'收起',exact:true}).click()
  await expect(panel).toHaveCount(0)
  await entry.click()
  await panel.evaluate(async el=>{await Promise.all(el.getAnimations().map(a=>a.finished.catch(()=>{})))})
  await expect.poll(async()=>Math.round((await panel.boundingBox()).x)).toBe(Math.round(moved.x))
  await page.reload();await entry.click()
  await expect(authorization).toHaveValue('read')
  await panel.evaluate(async el=>{await Promise.all(el.getAnimations().map(a=>a.finished.catch(()=>{})))})
  await expect.poll(async()=>Math.round((await panel.boundingBox()).x)).toBe(Math.round(moved.x))
  await expect.poll(async()=>Math.round((await panel.boundingBox()).y)).toBe(Math.round(moved.y))
  await panel.getByRole('button',{name:english?'New conversation':'新建会话',exact:true}).click()
  await expect(authorization).toHaveValue('ask')
  await authorization.selectOption('full')
  const sessionList=panel.getByRole('button',{name:english?'Conversation list':'会话列表',exact:true})
  await sessionList.click()
  await panel.locator('.session-select').filter({hasText:'History 0'}).click()
  await expect(authorization).toHaveValue('read')
  await sessionList.click()
  await panel.locator('.session-select').filter({hasText:english?'New session':'新会话'}).click()
  await expect(authorization).toHaveValue('full')
  accountOnly=true
  await page.evaluate(key=>{
   sessionStorage.removeItem(key)
   sessionStorage.setItem('fixture-account-only','true')
  },`gemsnote:ai-harness:${host}:${owner}:global`)
  await page.reload()
  holdSessions=true
  await entry.click()
  await expect.poll(()=>!!releaseSessions).toBe(true)
  await expect(panel.getByRole('status')).toHaveText(english?'Loading…':'正在加载…')
  await expect(input).toBeDisabled()
  await expect(panel.getByText('Saved question',{exact:true})).toBeHidden()
  releaseSessions()
  await expect(panel.getByText('Saved question',{exact:true})).toBeVisible()
  await expect(panel.getByRole('status')).toHaveCount(0)
  await expect(panel.getByText('Saved answer',{exact:true})).toBeVisible()
  await expect(authorization).toHaveValue('read')
  accountSaves=0
  const close=panel.getByRole('button',{name:english?'Close':'收起',exact:true})
  await close.click()
  holdRead=true
  releaseRead=undefined
  await page.getByRole('button',{name:/^Other note/}).click()
  await expect.poll(()=>!!releaseRead).toBe(true)
  await entry.click()
  await expect(input).toBeDisabled()
  await expect(panel.getByRole('status')).toHaveText(english?'Loading…':'正在加载…')
  await expect(panel.getByText('Saved question',{exact:true})).toBeHidden()
  releaseRead()
  await expect(page.locator('.toolbar-title')).toHaveValue('Other note')
  await expect(panel.getByText('Saved for other note',{exact:true})).toBeVisible()
  expect(requestedNoteId).toBe(secondNote)
  await expect(panel.getByText('Saved question',{exact:true})).toHaveCount(0)
  await expect(authorization).toHaveValue('full')
  await close.click()
  await page.getByRole('button',{name:/^Unlinked note/}).click()
  await expect(page.locator('.toolbar-title')).toHaveValue('Unlinked note')
  await entry.click()
  await expect(input).toBeEnabled()
  await expect(panel.getByRole('status')).toHaveCount(0)
  await expect(panel.locator('article')).toHaveCount(0)
  await authorization.selectOption('full')
  await close.click()
  const cacheKey=`gemsnote:ai-harness:${host}:${owner}:global`
  const cached=()=>page.evaluate(key=>JSON.parse(sessionStorage.getItem(key)),cacheKey)
  expect((await cached()).sessions.some(item=>item.noteId===thirdNote)).toBe(false)
  await entry.click()
  await expect(input).toBeEnabled()
  await expect(authorization).toHaveValue('ask')
  await close.click()
  await page.locator('.note-item').filter({hasText:'Fixture'}).click()
  await expect(page.locator('.toolbar-title')).toHaveValue('Fixture')
  await entry.click()
  await expect(panel.getByText('Saved question',{exact:true})).toBeVisible()
  expect(accountSaves).toBe(0)
  await close.click()
  const noNoteURL=new URL('/note',page.url()).href
  await page.goto(noNoteURL)
  await entry.click()
  await expect(input).toBeEnabled()
  await expect(panel.locator('article')).toHaveCount(0)
  await close.click()
  expect(requestedNoteId).toBe('unlinked')
  expect((await cached()).sessions.every(item=>item.noteId)).toBe(true)
  await page.evaluate(({key,profile})=>{
   const cache=JSON.parse(sessionStorage.getItem(key))
   cache.activeSessionId=profile
   cache.sessions.push({id:'507f1f77bcf86cd799439021',noteId:' '.repeat(24),title:'General',state:{},updatedAt:1,profile,messages:[{role:'user',text:'General question'}]})
   sessionStorage.setItem(key,JSON.stringify(cache))
  },{key:cacheKey,profile})
  await page.reload()
  await entry.click()
  await expect(panel.getByText('General question',{exact:true})).toBeVisible()
  await expect(panel.getByText('Saved question',{exact:true})).toHaveCount(0)
  await close.click()
  // Thirty newer cached sessions must not hide the matching account session.
  await page.evaluate(({key,profile,thirdNote})=>{
   const sessions=Array.from({length:30},(_,index)=>({
    id:index.toString(16).padStart(24,'0'),noteId:thirdNote,title:'Newer',updatedAt:Date.now()+index,
    messages:[{role:'user',text:'Recent history'}],profile,state:{}
   }))
   sessionStorage.setItem(key,JSON.stringify({version:2,activeSessionId:sessions[0].id,sessions}))
  },{key:cacheKey,profile,thirdNote})
  await page.goto(new URL('/note/'+id,page.url()).href)
  await entry.click()
  await expect(panel.getByText('Saved question',{exact:true})).toBeVisible()
  expect((await cached()).activeSessionId).toBe(profile)
  expect((await cached()).sessions).toHaveLength(30)
  expect(errors).toEqual([])
  await page.close();console.log(`${desktop?'Desktop':'Web'} ${english?'English':'Chinese'}: open/send scroll, note-switch prompt, manual history reading, jump button and error cleanup passed`)
 }
}finally{await browser.close();await server.close()}
