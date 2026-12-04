import {createServer} from 'node:http'
import {existsSync} from 'node:fs'
import {fileURLToPath} from 'node:url'
import {chromium,expect} from '@playwright/test'
import {preview} from 'vite'

const png=Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jE9sAAAAASUVORK5CYII=','base64')
const hits=[]
const trap=createServer((req,res)=>{hits.push({path:req.url,referrer:req.headers.referer});res.writeHead(200,{'Content-Type':'image/png','Cache-Control':'no-store'});res.end(png)})
await new Promise(resolve=>trap.listen(0,'127.0.0.1',resolve))
const remote=`http://127.0.0.1:${trap.address().port}`
const server=await preview({root:fileURLToPath(new URL('..',import.meta.url)),configFile:false,preview:{host:'127.0.0.1',port:0}})
const base=`http://127.0.0.1:${server.httpServer.address().port}`
let browser
try {
 const executablePath=['/usr/bin/chromium','/usr/bin/google-chrome'].find(existsSync)
 browser=await chromium.launch({headless:true,...(executablePath?{executablePath}:{})})
 for(const desktop of [false,true])for(const markdown of [false,true]) {
  hits.length=0
  const page=await browser.newPage({viewport:{width:1400,height:1000}}),errors=[]
  page.on('pageerror',e=>errors.push(e.message))
  const note='507f1f77bcf86cd799439012',owner='507f1f77bcf86cd799439011',book='507f1f77bcf86cd799439013',image='507f1f77bcf86cd799439014'
  const content=`<p>Protected source</p><img src="${remote}/image-primary"><img srcset="${remote}/srcset-leak 1x" src="${remote}/image-second"><div style="background-image:url(${remote}/css-leak)">Style</div><style>@import '${remote}/import-leak';</style><svg><image href="${remote}/svg-leak"/></svg><video poster="${remote}/poster-leak"><source src="${remote}/video-leak"></video><iframe src="${remote}/frame-leak"></iframe><link rel="preload" as="image" href="${remote}/preload-leak"><img src="/api/file/getImage?fileId=${image}"><a href="${remote}/click-only">Link</a><img src="/api2/should-not-fetch"><img src="data:image/svg+xml,%3Csvg%2F%3E">`
  const doc={Note:{NoteId:note,UserId:owner,NotebookId:book,Title:'Media policy',Tags:[],IsMarkdown:markdown,Usn:7},Content:content,Writable:true,BlockExternalMedia:true}
  await page.addInitScript(()=>{localStorage.setItem('gemsnote:language','zh-CN');sessionStorage.setItem('gemsnote:api2-token','fixture-token')})
  let reads=0
  await page.route('**/api2/**',async route=>{
   const path=new URL(route.request().url()).pathname
   if(path==='/api2/file/getImage'){reads++;await route.fulfill({contentType:'image/png',body:png});return}
   let data={Ok:true}
   if(path==='/api2/bootstrap')data={User:{UserId:owner},Desktop:desktop,Notebooks:[{NotebookId:book,Title:'Book'}],SharedNotebooks:{},Tags:[],TotalNotes:1,AI:{Configured:false,Available:false}}
   else if(path==='/api2/notes')data=[doc.Note]
   else if(path==='/api2/document')data=doc
   else if(path==='/api2/attachments')data={List:[]}
   else if(path==='/api2/web/downloadStatus')data={Running:false}
   else if(path==='/api2/file/imageToken')data={Ok:true,Item:{Url:`/api2/file/getImage?fileId=${image}&token=fixture-signature`,ExpiresIn:600}}
   else errors.push(`Unexpected API ${path}`)
   await route.fulfill({json:data})
  })
  await page.goto(`${base}/note/${note}`)
  await expect(page.getByRole('button',{name:'加载外部图片',exact:true})).toBeVisible()
  await expect.poll(()=>reads).toBeGreaterThan(0)
  await page.waitForTimeout(200)
  expect(hits).toEqual([])
  await page.getByRole('button',{name:'加载外部图片',exact:true}).click()
  await expect.poll(()=>hits.length).toBeGreaterThan(0)
  // Both approved images must finish before taking the baseline. Otherwise a
  // request started by the old document can arrive after reload and look like
  // a new, unauthorized load from the refreshed document.
  await page.waitForLoadState('networkidle')
  expect(hits.every(h=>h.path.startsWith('/image-')&&!h.referrer)).toBe(true)
  const count=hits.length
  await page.reload()
  await expect(page.getByRole('button',{name:'加载外部图片',exact:true})).toBeVisible()
  await page.waitForLoadState('networkidle');expect(hits.length).toBe(count)
  if(!markdown){await page.getByRole('button',{name:'编辑',exact:true}).click();await expect(page.getByRole('textbox',{name:'富文本正文',exact:true})).toHaveValue(content);expect(hits.length).toBe(count)}
  expect(errors).toEqual([])
  await page.close()
 }
 console.log('AI media: Web/Desktop Markdown and HTML block images/srcset/CSS/SVG/embedded resources before consent; managed images, manual image-only consent, reload reset and lossless source editing passed')
}finally {await browser?.close();await server.close();trap.closeAllConnections();await new Promise(resolve=>trap.close(resolve))}
