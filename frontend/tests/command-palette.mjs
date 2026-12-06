import {chromium,expect} from '@playwright/test'
import {existsSync} from 'node:fs'
import {fileURLToPath} from 'node:url'
import {preview} from 'vite'

const server=await preview({root:fileURLToPath(new URL('..',import.meta.url)),configFile:false,preview:{host:'127.0.0.1',port:0}})
const baseURL=`http://127.0.0.1:${server.httpServer.address().port}`
const executablePath=[process.env.GEMSNOTE_CHROMIUM_PATH,'/usr/bin/chromium','/usr/bin/google-chrome'].find(path=>path&&existsSync(path))
let browser
try{
 browser=await chromium.launch({headless:true,...(executablePath?{executablePath}:{})})
 for(const lang of ['zh-CN','en-US']){
  const zh=lang==='zh-CN'
  const page=await browser.newPage({viewport:{width:1280,height:820}})
  page.setDefaultTimeout(10000)
  await page.addInitScript(value=>localStorage.setItem('gemsnote:language',value),lang)
  const errors=[]
  page.on('pageerror',error=>errors.push(error.message))
  const notes=[
   {NoteId:'n0',Title:'Alpha note',Desc:'first',NotebookId:'b1',UserId:'u1',Tags:['技术'],UpdatedTime:_iso(3_600_000),CreatedTime:_iso(7_200_000),Usn:1,Perm:1},
   {NoteId:'n1',Title:'Beta note',Desc:'second',NotebookId:'b1',UserId:'u1',Tags:[],UpdatedTime:_iso(7_200_000),CreatedTime:_iso(9_000_000),Usn:2,Perm:1},
  ]
  await page.route('**/api2/**',async route=>{
   const path=new URL(route.request().url()).pathname
   const body=JSON.parse(route.request().postData()||'{}')
   let data={}
   if(path==='/api2/bootstrap')data={User:{UserId:'u1',Username:'Tester'},Notebooks:[{NotebookId:'b1',Title:'Book',NumberNotes:2}],Tags:[{Tag:'技术',Count:1}],TotalNotes:2,TotalStarred:0,Sharing:{Recipients:[]},AI:{Configured:true}}
   else if(path==='/api2/notes')data=body.trash?[]:notes
   else if(path==='/api2/document')data={Note:notes.find(note=>note.NoteId===body.noteId)||notes[0],Content:'body',Writable:true}
   else if(path==='/api2/attachments')data={List:[]}
   else if(path==='/api2/ai/profiles')data={Profiles:[]}
   await route.fulfill({json:data})
  })
  await page.goto(baseURL+'/note')
  await expect(page.locator('.note-item')).toHaveCount(2)

  // Cmd/Ctrl+K opens the palette with the first item active and the input focused.
  await page.keyboard.press('Control+k')
  const dialog=page.getByRole('dialog',{name:zh?'命令面板':'Command palette'})
  await expect(dialog).toBeVisible()
  await expect(dialog.locator('.command-input input')).toBeFocused()
  await expect(dialog.locator('.command-item').first()).toHaveAttribute('aria-selected','true')

  // Escape closes without running anything.
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  await expect(page.locator('.toolbar-title')).toHaveCount(0)

  // Keyboard-only navigation: filter to the trash action, then Enter.
  await page.keyboard.press('Control+k')
  await dialog.locator('.command-input input').fill(zh?'回收站':'Trash')
  // The direct hit stays first; the full-text search fallback is appended last.
  await expect(dialog.locator('.command-item').first()).toContainText(zh?'回收站':'Trash')
  await expect(dialog.locator('.command-item').last()).toContainText(zh?'在全部笔记中搜索':'Search all notes for')
  await page.keyboard.press('Enter')
  await expect(dialog).toHaveCount(0)
  await expect(page.locator('.list-head h2')).toHaveText(zh?'回收站':'Trash')
  await expect(page.locator('.note-item')).toHaveCount(0)

  // Back to all notes through the palette, then open a note by title.
  await page.keyboard.press('Control+k')
  await dialog.locator('.command-input input').fill(zh?'所有笔记':'All notes')
  await page.keyboard.press('Enter')
  await expect(page.locator('.note-item')).toHaveCount(2)
  await page.keyboard.press('Control+k')
  await dialog.locator('.command-input input').fill('Beta')
  const option=dialog.locator('.command-item').filter({hasText:'Beta note'})
  await expect(option).toHaveCount(1)
  await expect(dialog.locator('.command-item').first()).toHaveText(/Beta note/)
  await page.keyboard.press('ArrowDown')
  await page.keyboard.press('ArrowUp')
  await page.keyboard.press('Enter')
  await expect(dialog).toHaveCount(0)
  await expect(page.locator('.toolbar-title')).toHaveValue('Beta note')

  // The "/" shortcut focuses the header search instead of opening the palette.
  await page.locator('body').click({position:{x:5,y:5}})
  await page.keyboard.press('/')
  await expect(page.locator('.global-search-input')).toBeFocused()
  await expect(dialog).toHaveCount(0)

  expect(errors).toEqual([])
  await page.close()
  console.log(`${lang}: palette open/filter/escape/navigate/open, slash shortcut passed`)
 }
}finally{
 await browser.close()
 await server.close()
}

function _iso(offset){return new Date(Date.now()-offset).toISOString()}
