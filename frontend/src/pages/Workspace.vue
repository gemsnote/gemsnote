<script setup lang="ts">
import {errorMessage,errorCode} from '../errors'
import {ref,computed,nextTick,onMounted,onBeforeUnmount,watch} from 'vue'
import {useRoute,useRouter,onBeforeRouteLeave} from 'vue-router'
import NoteListViewport from '../components/NoteListViewport.vue'
import CommandPalette,{type CommandItem} from '../components/CommandPalette.vue'
import {
  DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuPortal,
  DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuRoot, DropdownMenuSeparator,
  DropdownMenuTrigger,
  DialogContent, DialogOverlay, DialogPortal, DialogRoot, DialogTitle,
} from 'reka-ui'
import NotePreview from '../components/NotePreview.vue'
import {request,objectId,upload} from '../api'
import {htmlToRtf} from '../richDocument'
import {hugoMarkdown,notebookZip,exportName,base64Bytes} from '../noteExport'
import Navigation from '../components/Navigation.vue'
import brandMark from '../assets/gemsnote_s.png'
import RichEditor from '../components/RichEditor.vue'
import NotebookPicker from '../components/NotebookPicker.vue'
import TagInput from '../components/TagInput.vue'
import ShareRecipientInput from '../components/ShareRecipientInput.vue'
import {copyReceived,cancelNotebookCopy,type NotebookCopyOperation} from '../sharedCopy'
import ImportDialog from '../components/ImportDialog.vue'
import {setAssistantAccount,assistantContext,attachAssistantWorkspace} from '../globalAssistant'
import UiIcon from '../components/UiIcon.vue'
import type {AIRequest} from '../ai'
import type {ImportJob} from '../importJob'
import NoteBatchDialog from '../components/NoteBatchDialog.vue'
import {selectNote,type NoteSelection} from '../noteSelection'
import {ownsNote,type BatchAction,type BatchNote} from '../noteBatch'
import {language,t,formatDate} from '../i18n'
import {activeDialog,confirmAction,confirmNotebookDelete,promptText} from '../dialogs'
const restoringHistory=ref(false)
const aiApplying=ref(false)
const route=useRoute(),router=useRouter(),boot=ref<any>({}),notes=ref<any[]>([]),current=ref<any>(null),authenticated=ref(false)
const notebook=ref(''),notebookSearch=ref(''),search=ref(''),tagFilter=ref(''),trash=ref(false),starred=ref(false),sharedOwner=ref(''),sharingRecipient=ref('')
const title=ref(''),content=ref(''),tags=ref(''),dirty=ref(false),saving=ref(false),error=ref(''),preview=ref(false),panel=ref(''),destination=ref(''),shareEmail=ref(''),histories=ref<any[]>([]),members=ref<any[]>([]),attachments=ref<any[]>([]),sort=ref<'UpdatedTime'|'CreatedTime'|'Title'>('UpdatedTime'),sortAsc=ref(false),sidebar=ref(false)
const notebooksVisible=ref(true),notesVisible=ref(true),notebooksWidth=ref(230),notesWidth=ref(290),bookMenu=ref('')
const tr=(zh:string,en:string)=>language.value==='en-US'?en:zh
// The global copy confirmation owns the modal focus trap while it is open.
// Keep the destination state, but do not stack two independent modal dialogs.
const choosingSharedCopy=computed(()=>activeDialog.value?.kind==='shared-copy')
const notebookDialog=ref<null|{id:string;title:string;owner:string;copy:boolean}>(null),notebookSharingBusy=ref(false),notebookSharingError=ref(''),notebookShareIdentity=ref(''),notebookCopyParent=ref(''),notebookIncludeChildren=ref(true),notebookShareUsers=ref<any[]>([])
const notebookCopyOperation=ref<NotebookCopyOperation>({})
const notebookCopyCancelling=ref(false)
const outgoingUnshareBusy=ref(false)
let notebookSharingRun=0
async function showNotebookSharing(book:any,owner=''){
 if(!await flush())return
 bookMenu.value='';notebookSharingError.value='';notebookShareIdentity.value='';notebookCopyParent.value='';notebookIncludeChildren.value=true;notebookShareUsers.value=[]
 notebookDialog.value={id:book.NotebookId,title:book.Title,owner,copy:!!owner}
 notebookCopyOperation.value={}
 notebookCopyCancelling.value=false;notebookSharingRun++
 if(!owner)try{const r=await request('/notebook/shareMembers',{notebookId:book.NotebookId});notebookShareUsers.value=r.Users||[]}catch(e){notebookSharingError.value=errorMessage(e)}
}
async function submitNotebookSharing(){
 const dialog=notebookDialog.value;if(!dialog||notebookSharingBusy.value)return
 const run=++notebookSharingRun
 notebookSharingBusy.value=true;notebookSharingError.value=''
 try{
  if(dialog.copy){const result=await copyReceived(request,'notebook',dialog.owner,dialog.id,{notebookId:dialog.id,ownerId:dialog.owner,parentNotebookId:notebookCopyParent.value,includeChildren:notebookIncludeChildren.value},{operation:notebookCopyOperation.value});if(run!==notebookSharingRun||!result)return;await bootstrap();if(result.Cancelled)return;await select(result.NotebookId);notebookDialog.value=null}
  else{await request('/notebook/share',{notebookId:dialog.id,identity:notebookShareIdentity.value.trim(),includeChildren:notebookIncludeChildren.value});notebookShareIdentity.value='';const r=await request('/notebook/shareMembers',{notebookId:dialog.id});notebookShareUsers.value=r.Users||[];await bootstrap()}
 }catch(e){if(run===notebookSharingRun){notebookSharingError.value=errorMessage(e);await bootstrap()}}finally{if(run===notebookSharingRun)notebookSharingBusy.value=false}
}
async function cancelNotebookSharing(){
 if(notebookCopyCancelling.value)return
 const operation=notebookCopyOperation.value
 if(operation.cancelled||!operation.id&&!notebookSharingBusy.value){notebookDialog.value=null;return}
 notebookCopyCancelling.value=true;notebookSharingError.value=''
 try{
  const result=await cancelNotebookCopy(request,operation)
  notebookSharingRun++;notebookSharingBusy.value=false
  if(!operation.id){notebookDialog.value=null;return}
  await bootstrap()
  if(result.Complete){await select(result.NotebookId);notebookDialog.value=null}
 }catch(e){notebookSharingError.value=errorMessage(e)}finally{notebookCopyCancelling.value=false}
}
async function revokeNotebookShare(id:string){
 const dialog=notebookDialog.value;if(!dialog||notebookSharingBusy.value||!await confirmAction(tr('取消对该用户的笔记本共享？','Stop sharing this notebook with this user?')))return
 notebookSharingBusy.value=true
 try{await request('/notebook/unshare',{notebookId:dialog.id,toUserId:id,includeChildren:notebookIncludeChildren.value});const r=await request('/notebook/shareMembers',{notebookId:dialog.id});notebookShareUsers.value=r.Users||[];await bootstrap()}catch(e){notebookSharingError.value=errorMessage(e)}finally{notebookSharingBusy.value=false}
}
async function unshareOutgoingNotebook(book:any,recipient:any){
 bookMenu.value=''
 if(outgoingUnshareBusy.value||!await flush())return
 if(!await confirmAction(t('取消将“{notebook}”及其子笔记本共享给 {username}？单篇笔记的独立共享不受影响。',{notebook:book.Title,username:recipient.Username})))return
 outgoingUnshareBusy.value=true
 try{
  await request('/notebook/unshare',{notebookId:book.NotebookId,toUserId:recipient.UserId,includeChildren:true})
  await bootstrap()
  if(sharingRecipient.value===recipient.UserId){if(!(boot.value.Sharing?.Recipients||[]).some((u:any)=>u.UserId===recipient.UserId))await select();else await load()}
 }catch(e){error.value=errorMessage(e);await bootstrap()}finally{outgoingUnshareBusy.value=false}
}
const globalSearchInput=ref<HTMLInputElement>()
function focusGlobalSearch(){globalSearchInput.value?.focus();globalSearchInput.value?.select()}
function globalSearchTyping(){searchAllNotebooks.value=true;starred.value=false;scheduleSearch()}
function clearGlobalSearch(){if(!search.value)return;search.value='';clearTimeout(searchTimer);void load()}
function toggleSpace(){notebooksVisible.value?hideNotebooks():showNotebooks()}
const relativeFormatter=computed(()=>new Intl.RelativeTimeFormat(language.value,{numeric:'auto'}))
function relativeTime(value:string|number|undefined){
 const time=typeof value==='number'?value:Date.parse(String(value||''))
 if(!Number.isFinite(time))return''
 const diff=Date.now()-time,minute=60_000,hour=3_600_000,day=86_400_000
 if(diff<minute)return tr('刚刚','just now')
 if(diff<hour)return relativeFormatter.value.format(-Math.floor(diff/minute),'minute')
 if(diff<day)return relativeFormatter.value.format(-Math.floor(diff/hour),'hour')
 if(diff<7*day)return relativeFormatter.value.format(-Math.floor(diff/day),'day')
 return formatDate(value as string|number)
}
const noteCharCount=computed(()=>String(content.value||'').replace(/\s+/g,'').length)
const commandOpen=ref(false),commandQuery=ref('')
const commandItems=computed<CommandItem[]>(()=>{
 const items:CommandItem[]=[]
 const query=commandQuery.value.trim()
 if(!trash.value){
  items.push({id:'new-rich',group:tr('操作','Actions'),label:t('新建富文本笔记'),icon:'plus',run:()=>{void create(false)}})
  items.push({id:'new-markdown',group:tr('操作','Actions'),label:t('新建 Markdown 笔记'),icon:'markdown',run:()=>{void create(true)}})
 }
 items.push({id:'go-all',group:tr('跳转','Go to'),label:t('所有笔记'),icon:'file-text',hint:String(totalNotes.value),run:()=>{void select()}})
 items.push({id:'go-starred',group:tr('跳转','Go to'),label:t('已加星'),icon:'star',hint:String(boot.value.TotalStarred||0),run:()=>{void select('','',false,true)}})
 items.push({id:'go-trash',group:tr('跳转','Go to'),label:t('回收站'),icon:'delete',run:()=>{void select('','',true)}})
 items.push({id:'go-account',group:tr('跳转','Go to'),label:t('账号'),icon:'user',run:()=>{void router.push('/member')}})
 if(boot.value.IsAdmin&&!boot.value.Desktop)items.push({id:'go-admin',group:tr('跳转','Go to'),label:t('管理'),icon:'settings',run:()=>{void router.push('/admin')}})
 for(const book of notebooks.value)items.push({id:`nb-${book.NotebookId}`,group:tr('笔记本','Notebooks'),label:`${'　'.repeat(book.depth||0)}${book.Title||t('未命名')}`,hint:String(book.NumberNotes||0),icon:'folder',run:()=>{void select(book.NotebookId)}})
 for(const tag of (boot.value.Tags||[]).slice(0,30))items.push({id:`tag-${tag.Tag}`,group:tr('标签','Tags'),label:`#${tag.Tag}`,hint:String(tag.Count||0),icon:'tag',run:()=>{void selectTag(tag.Tag)}})
 for(const note of notes.value.slice(0,60))items.push({id:`note-${note.NoteId}`,group:tr('笔记','Notes'),label:note.Title||t('未命名'),hint:notebooks.value.find(book=>book.NotebookId===note.NotebookId)?.Title||'',icon:'file-text',run:()=>{void open(note.NoteId)}})
 // Full-text search is the fallback, kept last so Enter prefers a direct hit.
 if(query)items.push({id:'search-all',group:tr('搜索','Search'),label:tr(`在全部笔记中搜索「${query}」`,`Search all notes for “${query}”`),icon:'search',run:()=>{searchAllNotebooks.value=true;starred.value=false;search.value=query;runSearch()}})
 return items
})
function closeCommands(){commandOpen.value=false}
const expandedNotebooks=ref<Set<string>>(new Set())
const searchAllNotebooks=ref(false)
const noteSelection=ref<NoteSelection>({ids:new Set(),anchor:''})
const selectionMenu=ref<{x:number;y:number}|null>(null),batchAction=ref<BatchAction|null>(null),batchNotes=ref<BatchNote[]>([])
const selectedNotes=computed(()=>sorted.value.filter(note=>noteSelection.value.ids.has(note.NoteId)))
const selectedOwned=computed(()=>selectedNotes.value.length>0&&selectedNotes.value.every(note=>ownsNote(note,boot.value.User?.UserId)))
const selectedReceived=computed(()=>selectedNotes.value.length>0&&selectedNotes.value.every(note=>!ownsNote(note,boot.value.User?.UserId)))
function clearNoteSelection(){noteSelection.value={ids:new Set(),anchor:''};selectionMenu.value=null}
function showSelectionMenu(event:MouseEvent){
 const edge=(event.target instanceof Element?event.target.closest('.note-list')?.getBoundingClientRect().right:undefined)??event.clientX
 selectionMenu.value={x:Math.max(8,Math.min(edge+8,window.innerWidth-230)),y:Math.max(8,Math.min(event.clientY,window.innerHeight-230))}
 bookMenu.value='';sortOpen.value=false
}
async function selectNoteRow(note:any,event:MouseEvent){
 if(!event.ctrlKey&&!event.metaKey&&!event.shiftKey){selectionMenu.value=null;await open(note.NoteId);return}
 if(!await flush())return
 const order=sorted.value.map(note=>note.NoteId)
 if(!order.includes(note.NoteId))return
 noteSelection.value=selectNote(noteSelection.value,order,note.NoteId,{toggle:event.ctrlKey||event.metaKey,range:event.shiftKey})
 if(noteSelection.value.ids.size)showSelectionMenu(event);else selectionMenu.value=null
}
async function noteContextMenu(note:any,event:MouseEvent){
 if(!await flush()||!sorted.value.some(item=>item.NoteId===note.NoteId))return
 if(!noteSelection.value.ids.has(note.NoteId))noteSelection.value={ids:new Set([note.NoteId]),anchor:note.NoteId}
 showSelectionMenu(event)
}
async function showBatch(action:BatchAction){
 selectionMenu.value=null
 if(!selectedNotes.value.length||(action==='copy'?!selectedReceived.value:!selectedOwned.value)||action!=='delete'&&trash.value)return
 if(!await flush())return
 batchNotes.value=selectedNotes.value.map(note=>({...note}))
 batchAction.value=action
}
async function batchChanged(ids:string[],action:BatchAction){
 const completed=new Set(ids)
 noteSelection.value={ids:new Set([...noteSelection.value.ids].filter(id=>!completed.has(id))),anchor:''}
 if(action==='delete'){
  loadId++
  if(completed.has(current.value?.Note.NoteId)){dirty.value=false;current.value=null}
 }
 try{
  if(!await bootstrap())return
  await load()
  const id=current.value?.Note.NoteId
  if(action==='move'&&id&&completed.has(id)){
   const doc=await request('/web/document',{noteId:id})
   if(current.value?.Note.NoteId===id&&!dirty.value)current.value=doc
  }
 }catch(e){error.value=errorMessage(e)}
}
const importing=ref(false),importTarget=ref('')
const importDialog=ref<InstanceType<typeof ImportDialog>>()
async function showImport(target:string){bookMenu.value='';if(await flush()){importTarget.value=target;importing.value=true}}
async function imported(job:ImportJob,complete:boolean){
 try{
  if(!await bootstrap())return
  expandedNotebooks.value=new Set([...expandedNotebooks.value,job.rootId,...job.bookIds])
  let parent=notebooks.value.find(n=>n.NotebookId===job.rootId)?.ParentNotebookId
  const seen=new Set<string>()
  while(parent&&!seen.has(parent)){seen.add(parent);expandedNotebooks.value.add(parent);parent=notebooks.value.find(n=>n.NotebookId===parent)?.ParentNotebookId}
  if(complete){notebookSearch.value='';await select(job.rootId);if(job.noteId)await open(job.noteId)}else await load()
 }catch(e){error.value=errorMessage(e)}
}
const mobileNotesVisible=ref(false)
const tagInput=ref<InstanceType<typeof TagInput>>()
const tagSearch=ref('')
const filteredTags=computed(()=>{const key=tagSearch.value.trim().toLocaleLowerCase();const result=[...(boot.value.Tags||[])].filter((tag:any)=>String(tag.Tag).toLocaleLowerCase().includes(key)).sort((a:any,b:any)=>(Number(b.Count)||0)-(Number(a.Count)||0)||String(a.Tag).localeCompare(String(b.Tag),language.value,{numeric:true,sensitivity:'base'})||String(a.Tag).localeCompare(String(b.Tag)));return key?result:result.slice(0,10)})
async function refreshTags(){try{const data=await request('/web/bootstrap');if(data.User?.UserId===boot.value.User?.UserId)boot.value.Tags=data.Tags||[]}catch(e){error.value=t('笔记已保存，但标签列表刷新失败：{error}',{error:errorMessage(e)})}}
const movingBook=ref(''),bookDestination=ref(''),movingBookBusy=ref(false)
function showBookMove(id:string){bookMenu.value='';movingBook.value=id;bookDestination.value=notebooks.value.find(n=>n.NotebookId===id)?.ParentNotebookId||''}
async function moveBook(){if(movingBookBusy.value)return;movingBookBusy.value=true;try{await request('/notebook/moveNotebook',{notebookId:movingBook.value,parentNotebookId:bookDestination.value});movingBook.value='';await bootstrap()}catch(e){error.value=errorMessage(e)}finally{movingBookBusy.value=false}}
const sortOpen=ref(false)
let layoutReady=false

const imageInput=ref<HTMLInputElement>(),attachInput=ref<HTMLInputElement>(),sharedQueueMsg=ref('')
const isSharedNote=computed(()=>!!current.value&&(!!current.value.Note.IsShared||current.value.Note.UserId!==boot.value.User?.UserId))
const shareBusy=ref(false)
const shareSuggestions=computed<string[]>(()=>[...(boot.value.Sharing?.Suggestions||[]),...(boot.value.Sharing?.Recipients||[])].map((u:any)=>u.Username).filter(Boolean))
const sharedRecipients=computed(()=>(boot.value.Sharing?.Recipients||[]).filter((u:any)=>u.NoteIds?.includes(current.value?.Note.NoteId)).map((u:any)=>u.Username).join(', '))
const sharedBy=computed(()=>isSharedNote.value?[...(boot.value.Sharing?.Owners||[]),...(boot.value.SharedUsers||[])].find((u:any)=>u.UserId===current.value?.Note.UserId)?.Username||current.value?.Note.OwnerUsername||'':'')
const totalNotes=computed(()=>Number(boot.value.TotalNotes||0))
const expandedSharedOwners=ref(new Set<string>())
const expandedSharingRecipients=ref(new Set<string>())
function sentBooks(recipient:any){
 const ids=new Set<string>(recipient.NotebookIds||[])
 const items=notebooks.value.filter(n=>ids.has(n.NotebookId))
 function depth(book:any,seen=new Set<string>()):number{if(seen.has(book.NotebookId))return 0;seen.add(book.NotebookId);const parent=items.find(n=>n.NotebookId===book.ParentNotebookId);return parent?1+depth(parent,seen):0}
 return items.map(n=>({...n,depth:depth(n)}))
}
async function selectSharingRecipient(id:string){const next=new Set(expandedSharingRecipients.value);next.has(id)?next.delete(id):next.add(id);expandedSharingRecipients.value=next;await select('','',false,false,id)}
const receivedOwners=computed(()=>{
 const users=new Map<string,any>()
 for(const user of [...(boot.value.SharedUsers||[]),...(boot.value.Sharing?.Owners||[])])if(user.UserId)users.set(user.UserId,user)
 for(const id of Object.keys(boot.value.SharedNotebooks||{}))if(!users.has(id))users.set(id,{UserId:id,Username:t('共享用户'),NoteIds:[]})
 return [...users.values()].sort((a,b)=>String(a.Username).localeCompare(String(b.Username),language.value))
})
function receivedBooks(owner:string){return flatten(sortBookTree(boot.value.SharedNotebooks?.[owner]||[])).filter(n=>!n.IsDefault)}
async function selectReceivedOwner(owner:string){const expanded=new Set(expandedSharedOwners.value);expanded.has(owner)?expanded.delete(owner):expanded.add(owner);expandedSharedOwners.value=expanded;await select('',owner)}
const sharedCacheLabel=computed(()=>{if(!isSharedNote.value)return'';const state=current.value?.Note.CacheState as string|undefined;const at=current.value?.Note.CachedAt as string|undefined;switch(state){case 'ready':return at?t('离线缓存 {date}',{date:formatDate(at)}):t('离线缓存');case 'stale':return t('缓存待更新');case 'pending':return t('未下载，请先同步');case 'revoked':return t('已撤销访问');default:return''}})
function cacheStateLabel(a:any){switch(a.CacheState){case 'ready':return t('已缓存');case 'pending':return t('未下载');case 'failed':return t('下载失败');case 'missing':return t('文件已丢失');default:return''}}
const retryingAttachment=ref('')
async function retryAttachment(attachId:string){if(retryingAttachment.value)return;retryingAttachment.value=attachId;try{await request('/desktop/attachments/retry',{attachId});if(current.value)await attachmentsFor(current.value.Note.NoteId)}catch(e){error.value=errorMessage(e)}finally{retryingAttachment.value=''}}
function imageUnavailable(event:Event){const img=event.target;if(!(img instanceof HTMLImageElement)||img.dataset.unavailable)return;img.dataset.unavailable='true';img.alt=t('图片无法加载');img.title=t('图片无法加载');img.style.maxWidth='160px';const tokens=getComputedStyle(document.documentElement);const paper=tokens.getPropertyValue('--surface-3').trim()||'#edf1ee';const ink=tokens.getPropertyValue('--text-2').trim()||'#52665c';img.src='data:image/svg+xml,'+encodeURIComponent(`<svg xmlns="http://www.w3.org/2000/svg" width="120" height="80" viewBox="0 0 120 80"><rect width="120" height="80" rx="6" fill="${paper}"/><path d="M25 55V25h40v30H25l12-14 10 10 8-8 10 12M75 25v18m0 7v4" fill="none" stroke="${ink}" stroke-width="3"/></svg>`)}
async function queueSharedDownload(attachId:string){try{await request('/attach/queueSharedDownload',{attachId});sharedQueueMsg.value=t('已加入离线下载队列，稍后自动下载');attachmentsFor(current.value?.Note.NoteId||'')}catch(e){error.value=errorMessage(e)}}
let saveTimer:ReturnType<typeof setTimeout>|undefined,searchTimer:ReturnType<typeof setTimeout>|undefined,loadId=0,notesLoadId=0,savePromise:Promise<boolean>|undefined
const runtimeUnsubscribers:Array<()=>void>=[]
const draggingBook=ref(''),bookOrderBusy=ref(false),dropBook=ref(''),dropAfter=ref(false)
function canDropBook(target:any){const source=notebooks.value.find(n=>n.NotebookId===draggingBook.value);return !!source&&!bookOrderBusy.value&&source.NotebookId!==target.NotebookId&&(source.ParentNotebookId||'')===(target.ParentNotebookId||'')}
function dragOverBook(target:any,event:DragEvent){if(!canDropBook(target)){dropBook.value='';return}event.preventDefault();dropBook.value=target.NotebookId;const box=(event.currentTarget as HTMLElement).getBoundingClientRect();dropAfter.value=event.clientY>box.top+box.height/2}
async function reorderBook(target:any){
 if(!canDropBook(target))return
 const source=draggingBook.value;draggingBook.value='';dropBook.value=''
 const siblings=notebooks.value.filter(n=>(n.ParentNotebookId||'')===(target.ParentNotebookId||''))
 const ids=siblings.map(n=>n.NotebookId).filter(id=>id!==source);ids.splice(ids.indexOf(target.NotebookId)+(dropAfter.value?1:0),0,source)
 bookOrderBusy.value=true
 try{await request('/notebook/reorder',{notebookIds:ids});await bootstrap()}catch(e){error.value=errorMessage(e)}finally{bookOrderBusy.value=false}
}
function compareBooks(a:any,b:any){return (Number(a.Seq)||0)-(Number(b.Seq)||0)||String(a.Title||'').localeCompare(String(b.Title||''),language.value,{sensitivity:'base',numeric:true})||String(a.NotebookId||'').localeCompare(String(b.NotebookId||''))}
function sortBookTree(items:any[]):any[]{return [...(items||[])].sort(compareBooks).map(n=>({...n,Subs:sortBookTree(n.Subs||[])}))}
function flatten(items:any[],depth=0):any[]{return (items||[]).flatMap(n=>[{...n,depth},...flatten(n.Subs,depth+1)])}
const notebookTree=computed(()=>sortBookTree(boot.value.Notebooks||[]))
const trashTree=computed(()=>sortBookTree(boot.value.TrashNotebooks||[]))
const trashBooks=computed(()=>flatten(trashTree.value))
const trashExpanded=ref(false),expandedTrashBooks=ref<Set<string>>(new Set())
const visibleTrashBooks=computed(()=>flattenVisible(trashTree.value,0,expandedTrashBooks.value))
async function selectTrashRoot(){trashExpanded.value=!trashExpanded.value;await select('','',true)}
async function selectTrashBook(book:any){
 if(hasChildren(book)){const next=new Set(expandedTrashBooks.value);if(next.has(book.NotebookId))next.delete(book.NotebookId);else next.add(book.NotebookId);expandedTrashBooks.value=next}
 await select(book.NotebookId,'',true)
}
const trashActionBusy=ref(false)
async function emptyTrash(){
 if(trashActionBusy.value)return
 trashActionBusy.value=true
 try{if(!await confirmAction(t('永久删除回收站中的所有笔记本和笔记？此操作不可撤销。')))return;await request('/trash/empty',{confirmed:true});current.value=null;notebook.value='';await bootstrap();await load()}catch(e){error.value=errorMessage(e)}finally{trashActionBusy.value=false}
}
async function trashBookAction(book:any,purge=false){
 if(!book||trashActionBusy.value||!await confirmAction(t(purge?'永久删除此笔记本、子笔记本及其中所有笔记？此操作不可撤销。':'恢复此笔记本、子笔记本及其中所有笔记？')))return
 trashActionBusy.value=true
 try{await request(purge?'/notebook/deleteTrash':'/notebook/restore',{notebookId:book.NotebookId});await bootstrap();if(trash.value&&notebook.value&&!trashBooks.value.some(n=>n.NotebookId===notebook.value)){notebook.value='';current.value=null};await load()}catch(e){error.value=errorMessage(e)}finally{trashActionBusy.value=false}
}
const notebooks=computed(()=>flatten(notebookTree.value))
const currentNotebookTitle=computed(()=>{
 const id=current.value?.Note?.NotebookId
 if(!id)return t(isSharedNote.value?'共享笔记':'未知笔记本')
 const ownBook=[...notebooks.value,...trashBooks.value].find(n=>n.NotebookId===id)
 if(ownBook)return ownBook.Title
 for(const books of Object.values(boot.value.SharedNotebooks||{})){
  const sharedBook=flatten(books as any[]).find(n=>n.NotebookId===id)
  if(sharedBook)return sharedBook.Title
 }
 return t(isSharedNote.value?'共享笔记本':'未知笔记本')
})
function flattenVisible(items:any[],depth=0,expanded=expandedNotebooks.value):any[]{return (items||[]).flatMap(n=>[{...n,depth},...(expanded.has(n.NotebookId)?flattenVisible(n.Subs,depth+1,expanded):[])])}
function flattenMatches(items:any[],key:string,depth=0):any[]{return (items||[]).flatMap(n=>{const children=flattenMatches(n.Subs,key,depth+1);const match=String(n.Title||'').toLowerCase().includes(key);return match||children.length?[{...n,depth},...children]:[]})}
const filteredBooks=computed(()=>{const key=notebookSearch.value.trim().toLowerCase();return key?flattenMatches(notebookTree.value,key):flattenVisible(notebookTree.value)})
const notesHeading=computed(()=>{
 if(sharingRecipient.value&&notebook.value)return notebooks.value.find(n=>n.NotebookId===notebook.value)?.Title||t('我共享的')
 if(sharingRecipient.value)return (boot.value.Sharing?.Recipients||[]).find((u:any)=>u.UserId===sharingRecipient.value)?.Username||t('我共享的')
 if(trash.value)return trashBooks.value.find((b:any)=>b.NotebookId===notebook.value)?.Title||t('回收站')
 if(starred.value)return t('已加星')
 if(tagFilter.value)return`#${tagFilter.value}`
 if(notebook.value){
  const books=sharedOwner.value?flatten(boot.value.SharedNotebooks?.[sharedOwner.value]||[]):notebooks.value
  return books.find((n:any)=>n.NotebookId===notebook.value)?.Title||t('共享笔记')
 }
 if(sharedOwner.value)return receivedOwners.value.find(u=>u.UserId===sharedOwner.value)?.Username||t('共享笔记')
 return t('所有笔记')
})
function compareNotes(a:any,b:any){
 const result=sort.value==='Title'
  ?String(a.Title||'').localeCompare(String(b.Title||''),language.value,{sensitivity:'base',numeric:true})
  :(Date.parse(String(a[sort.value]||''))||0)-(Date.parse(String(b[sort.value]||''))||0)
 return (sortAsc.value?result:-result)||String(a.NoteId||'').localeCompare(String(b.NoteId||''))
}
const sorted=computed(()=>[...notes.value].sort(compareNotes))
const sortOptions=[['UpdatedTime',false,'修改时间：降序'],['UpdatedTime',true,'修改时间：升序'],['CreatedTime',false,'创建时间：降序'],['CreatedTime',true,'创建时间：升序'],['Title',false,'标题：降序'],['Title',true,'标题：升序']] as const
const sortValue=computed(()=>`${sort.value}:${sortAsc.value?'asc':'desc'}`)
function setSort(field:'UpdatedTime'|'CreatedTime'|'Title',ascending:boolean){sort.value=field;sortAsc.value=ascending;sortOpen.value=false;void load()}
function applySort(value:unknown){const [field,order]=String(value).split(':');setSort(field as typeof sort.value,order==='asc')}
const writable=computed(()=>!!current.value?.Writable&&!restoringHistory.value)
const own=computed(()=>current.value?.Note.UserId===boot.value.User?.UserId)
const syncPending=computed(()=>dirty.value||!!boot.value.PendingChanges)
function layoutKey(){return `gemsnote:workspace:${boot.value.User?.UserId||'guest'}`}
function persistLayout(){if(!layoutReady)return;localStorage.setItem(layoutKey(),JSON.stringify({notebooksVisible:notebooksVisible.value,notesVisible:notesVisible.value,notebooksWidth:notebooksWidth.value,notesWidth:notesWidth.value}))}
function restoreLayout(){
 if(layoutReady)return
 notebooksWidth.value=Math.min(520,Math.max(180,Number(boot.value.User?.NotebookWidth)||230))
 notesWidth.value=Math.min(520,Math.max(180,Number(boot.value.User?.NoteListWidth)||290))
 // Space visibility is scoped to this workspace view. Returning from account
 // or admin should always start with the space panel visible.
 notebooksVisible.value=true
 try{const saved=JSON.parse(localStorage.getItem(layoutKey())||'null');if(saved){notesVisible.value=saved.notesVisible!==false;notebooksWidth.value=Math.min(520,Math.max(180,Number(saved.notebooksWidth)||notebooksWidth.value));notesWidth.value=Math.min(520,Math.max(180,Number(saved.notesWidth)||notesWidth.value))}}catch{}
 layoutReady=true
}
function showNotebooks(){notebooksVisible.value=true;if(window.innerWidth<=1100)sidebar.value=true;persistLayout()}
function hideNotebooks(){notebooksVisible.value=false;sidebar.value=false;persistLayout()}
function hideNotes(){notesVisible.value=false;persistLayout()}
function showNotes(){notesVisible.value=true;mobileNotesVisible.value=window.innerWidth<=700;sidebar.value=false;persistLayout()}
async function bootstrap(){const previous=boot.value;boot.value=await request('/web/bootstrap');if(boot.value.Desktop&&boot.value.User?.UserId===previous.User?.UserId&&boot.value.Host===previous.Host&&previous.AI?.Configured)boot.value.AI={...previous.AI,...{ProbeSupported:boot.value.AI?.ProbeSupported}};if(!boot.value.User){authenticated.value=false;await router.replace('/login');return false}authenticated.value=true;restoreLayout();return true}
const listBatchSize=20,listLoading=ref(false),listHasMore=ref(false),listError=ref(''),listKey=ref(0)
let listBuffer:any[]=[],listNextPage=1,listVisibleLimit=listBatchSize,remoteHasMore=true,noteListAbort:AbortController|undefined
function publishNotes(){
 const all=[...listBuffer]
 let filtered=all
 if(sharingRecipient.value){const recipient=(boot.value.Sharing?.Recipients||[]).find((u:any)=>u.UserId===sharingRecipient.value);const ids=new Set(notebook.value?recipient?.NoteIds||[]:recipient?.DirectNoteIds??recipient?.NoteIds??[]);filtered=filtered.filter(n=>ids.has(n.NoteId)&&(!notebook.value||n.NotebookId===notebook.value))}
 const key=search.value.trim().toLocaleLowerCase()
 if(sharedOwner.value&&key)filtered=filtered.filter(n=>`${n.Title||''} ${n.Desc||''}`.toLocaleLowerCase().includes(key))
 filtered.sort(compareNotes)
 notes.value=filtered.slice(0,listVisibleLimit)
 listHasMore.value=remoteHasMore||filtered.length>listVisibleLimit
}
async function fetchNotePage(token:number){
 const path=sharedOwner.value?'/share/listShareNotes':'/web/notes'
 const page=listNextPage
 const params=sharedOwner.value
  ?{userId:sharedOwner.value,notebookId:notebook.value,page,pageSize:listBatchSize,sortField:sort.value,isAsc:sortAsc.value}
  :{notebookId:!trash.value&&search.value.trim()&&searchAllNotebooks.value?'':notebook.value,key:search.value,tag:tagFilter.value,trash:trash.value,starred:starred.value,page,pageSize:listBatchSize,sort:sort.value,isAsc:sortAsc.value}
 const batch=await request<any[]>(path,params,{signal:noteListAbort?.signal})
 if(token!==notesLoadId)return
 if(!Array.isArray(batch))throw new Error(t('笔记接口返回的数据格式不正确'))
 const seen=new Set(listBuffer.map(n=>n.NoteId));let added=0
 for(const item of batch){if(item?.NoteId&&!seen.has(item.NoteId)){seen.add(item.NoteId);listBuffer.push(item);added++}}
 remoteHasMore=batch.length>=listBatchSize&&added>0
 listNextPage=page+1
}
async function load(){
 noteListAbort?.abort();noteListAbort=new AbortController()
 const token=++notesLoadId
 listBuffer=[];listNextPage=1;listVisibleLimit=listBatchSize;remoteHasMore=true;listError.value='';notes.value=[];listHasMore.value=true;listLoading.value=true;listKey.value++
 try{await fetchNotePage(token);if(token===notesLoadId)publishNotes()}
 catch(e){if(token===notesLoadId&&!noteListAbort.signal.aborted)listError.value=errorMessage(e)}
 finally{if(token===notesLoadId)listLoading.value=false}
}
async function loadMoreNotes(){
 if(listLoading.value||!listHasMore.value)return
 const token=notesLoadId;listLoading.value=true;listError.value=''
 try{
  const nextLimit=listNextPage===1?listBatchSize:listVisibleLimit+listBatchSize
  if(remoteHasMore)await fetchNotePage(token)
  if(token!==notesLoadId)return
  listVisibleLimit=nextLimit;publishNotes()
 }catch(e){if(token===notesLoadId&&!noteListAbort?.signal.aborted)listError.value=errorMessage(e)}
 finally{if(token===notesLoadId)listLoading.value=false}
}
onBeforeUnmount(()=>{noteListAbort?.abort();notesLoadId++})
function runSearch(){clearTimeout(searchTimer);starred.value=false;void load()}
function scheduleSearch(){clearTimeout(searchTimer);searchTimer=setTimeout(runSearch,300)}
async function setStar(n:any){if(sharedOwner.value||n.IsShared)return;try{const next=!n.IsStar;await request('/web/star',{noteId:n.NoteId,starred:next});n.IsStar=next;boot.value.TotalStarred=Math.max(0,Number(boot.value.TotalStarred||0)+(next?1:-1));if(boot.value.Desktop)boot.value.PendingChanges=true;if(starred.value)await load()}catch(e){error.value=errorMessage(e)}}
async function attachmentsFor(noteId:string){try{const r:any=await request('/attach/getAttachs',{noteId});if(current.value?.Note.NoteId===noteId)attachments.value=r.List||[]}catch(e){if(current.value?.Note.NoteId===noteId){attachments.value=[];error.value=errorMessage(e)}}}
async function refreshDocument(){if(!current.value)return;current.value=await request('/web/document',{noteId:current.value.Note.NoteId})}
const noteTitleInput = ref<HTMLInputElement>()
const openingNote = ref(!!route.params.noteId)
let openAttempt = 0
async function open(id:string, initialMode:'preview'|'edit' = 'preview'){
 const attempt = ++openAttempt
 openingNote.value = true
 try {
  if(!await flush() || attempt !== openAttempt)return
  noteSelection.value={ids:new Set([id]),anchor:id}
  selectionMenu.value=null
  const token=++loadId
  const doc=await request('/web/document',{noteId:id})
  if(token!==loadId || attempt !== openAttempt)return
  preview.value=initialMode==='preview'
  current.value=doc
  mobileNotesVisible.value=false
  title.value=doc.Note.Title
  content.value=doc.Content||''
  tags.value=(doc.Note.Tags||[]).join(',')
  dirty.value=false
  panel.value=''
  openingNote.value=false
  if(initialMode==='edit')void nextTick(()=>{
   if(attempt===openAttempt && current.value?.Note.NoteId===id && writable.value)noteTitleInput.value?.select()
  })
  await attachmentsFor(id)
  if(token===loadId && attempt===openAttempt)await router.replace(`/note/${id}`)
 }catch(e){error.value=errorMessage(e)}
 finally{if(attempt===openAttempt)openingNote.value=false}
}
async function select(id='',owner='',isTrash=false,isStar=false,recipient=''){if(!await flush())return;clearNoteSelection();clearTimeout(searchTimer);showNotes();notebook.value=id;sharedOwner.value=owner;sharingRecipient.value=recipient;trash.value=isTrash;starred.value=isStar;search.value='';tagFilter.value='';bookMenu.value='';await load();sidebar.value=false}
async function selectTag(tag:string){if(!await flush())return;clearNoteSelection();clearTimeout(searchTimer);showNotes();notebook.value='';sharedOwner.value='';sharingRecipient.value='';trash.value=false;starred.value=false;search.value='';tagFilter.value=tag;await load();sidebar.value=false}
function hasChildren(n:any){return Array.isArray(n.Subs)&&n.Subs.length>0}
async function selectBook(n:any){if(hasChildren(n)){const next=new Set(expandedNotebooks.value);if(next.has(n.NotebookId))next.delete(n.NotebookId);else next.add(n.NotebookId);expandedNotebooks.value=next}await select(n.NotebookId)}
let stopResize:(()=>void)|undefined
function resizeBy(panelName:'notebooks'|'notes',delta:number){if(panelName==='notebooks')notebooksWidth.value=Math.min(520,Math.max(180,notebooksWidth.value+delta));else notesWidth.value=Math.min(520,Math.max(180,notesWidth.value+delta));persistLayout()}
function resizePanel(panelName:'notebooks'|'notes',event:PointerEvent){
 const startX=event.clientX,startWidth=panelName==='notebooks'?notebooksWidth.value:notesWidth.value
 const move=(e:PointerEvent)=>{const width=Math.min(520,Math.max(180,startWidth+e.clientX-startX));if(panelName==='notebooks')notebooksWidth.value=width;else notesWidth.value=width}
 const stop=()=>{persistLayout();document.body.classList.remove('panel-resizing');window.removeEventListener('pointermove',move);window.removeEventListener('pointerup',stop);window.removeEventListener('pointercancel',stop);stopResize=undefined}
 stopResize=stop
 document.body.classList.add('panel-resizing')
 window.addEventListener('pointermove',move);window.addEventListener('pointerup',stop)
 window.addEventListener('pointercancel',stop)
}
function changed(){dirty.value=true;clearTimeout(saveTimer);saveTimer=setTimeout(()=>save(),1200)}
async function save():Promise<boolean>{
 if(aiApplying.value)return false
 if(savePromise)return savePromise
 if(!dirty.value||!current.value||!writable.value)return true
 const note=current.value.Note
 const snapshot={title:title.value,content:content.value,tags:tags.value,isMarkdown:!!note.IsMarkdown}
 const tagsChanged=snapshot.tags!==(note.Tags||[]).join(',')
 saving.value=true;error.value=''
 savePromise=(async()=>{
  try{
   const doc=await request('/web/save',{noteId:note.NoteId,usn:note.Usn,...snapshot})
   if(current.value?.Note.NoteId===note.NoteId){
    current.value=doc
    dirty.value=title.value!==snapshot.title||content.value!==snapshot.content||tags.value!==snapshot.tags
   }
   if(boot.value.Desktop)boot.value.PendingChanges=true
   if(tagsChanged)await refreshTags()
   if(doc.Note.Title!==note.Title)await load()
   return true
  }catch(e){
   const message=errorMessage(e)
   error.value=(errorCode(e)==='conflict'||message===t('conflict'))?t('此笔记已在其他端修改。请先导出本地内容，再重新加载笔记。'):message
   return false
  }finally{
   saving.value=false
   savePromise=undefined
  }
 })()
 return savePromise
}
async function flush(){tagInput.value?.commit();clearTimeout(saveTimer);if(!await save())return false;return dirty.value?save():true}
async function prepareHarnessAI(){
 const id=current.value?.Note.NoteId
 if(!await flush()||dirty.value||current.value?.Note.NoteId!==id)throw new Error('aiNoteChanged')
 return {noteId:id,usn:current.value?.Note.Usn}
}
async function harnessChanged(id:string){
 if(current.value?.Note.NoteId===id&&!dirty.value){
  let doc:any
  try{doc=await request('/web/document',{noteId:id})}
  catch(e){if(['notExists','noteIdNotExists','notFound'].includes(errorCode(e))){current.value=null}else throw e}
  if(current.value?.Note.NoteId===id&&!dirty.value){
   if(!doc||doc.Note.IsTrash||doc.Note.IsDeleted){
    current.value=null
   }else{
    current.value=doc
    title.value=doc.Note.Title
    content.value=doc.Content||''
    tags.value=(doc.Note.Tags||[]).join(',')
   }
  }
 }
 await bootstrap()
 await load()
}
async function harnessSave(payload:import('../api').Params,signal:AbortSignal,saveRequest:AIRequest){
 await prepareHarnessAI()
 signal.throwIfAborted()
 if(payload.noteId===current.value?.Note.NoteId&&payload.usn!==current.value.Note.Usn)throw new Error('aiNoteChanged')
 aiApplying.value=true
 try{
  return await saveRequest('/web/save',boot.value.Desktop?{...payload,expectedLocalUsn:payload.usn}:payload,{signal})
 }finally{
  aiApplying.value=false
 }
}
let detachAssistant=()=>{}
onBeforeUnmount(()=>{detachAssistant();assistantContext.value={}})
async function create(markdown:boolean){
 if(!await flush())return
 let id=notebook.value||(!sharedOwner.value?notebooks.value[0]?.NotebookId:'')
 if(!id&&!sharedOwner.value){await addBook();id=notebooks.value[0]?.NotebookId}
 if(!id){error.value=t('请先选择一个可编辑的共享笔记本');return}
 try{
  const doc=await request('/web/save',{noteId:objectId(),notebookId:id,ownerId:sharedOwner.value,title:t('未命名笔记'),content:'',tags:'',isNew:true,isMarkdown:markdown})
  await bootstrap()
  await load()
  await open(doc.Note.NoteId,'edit')
 }catch(e){error.value=errorMessage(e)}
}
async function addBook(parentNotebookId=''){const name=await promptText(t(parentNotebookId?'子笔记本名称':'笔记本名称'));if(!name)return;bookMenu.value='';try{await request('/notebook/addNotebook',{notebookId:objectId(),title:name,parentNotebookId});await bootstrap()}catch(e){error.value=errorMessage(e)}}
async function bookAction(id:string,remove=false){bookMenu.value='';try{if(remove){const choice=await confirmNotebookDelete(t('将此笔记本放入回收站？包含内容时请勾选同时删除，原有层级会保留。'));if(choice===null)return;await request('/notebook/deleteNotebook',{notebookId:id,deleteNotes:choice==='true'});if(notebook.value===id)notebook.value='';current.value=null}else{const name=await promptText(t('笔记本名称'),notebooks.value.find(n=>n.NotebookId===id)?.Title);if(!name)return;await request('/notebook/updateNotebookTitle',{notebookId:id,title:name})}await bootstrap();await load()}catch(e){error.value=errorMessage(e)}}
function privateBook(id:string){
 const seen=new Set<string>()
 while(id&&!seen.has(id)){
  seen.add(id)
  const book=notebooks.value.find(n=>n.NotebookId===id)
  if(!book)return true
  if(book.IsPrivate)return true
  id=book.ParentNotebookId||''
 }
 return !!id
}
function privateNote(note:any){return !!note?.IsPrivate||(!note?.IsShared&&!!note?.NotebookId&&privateBook(note.NotebookId))}
async function setBookPrivate(book:any){bookMenu.value='';try{await request('/notebook/private',{notebookId:book.NotebookId,private:!book.IsPrivate,usn:book.Usn});await bootstrap();await load();if(current.value?.Note)await refreshDocument()}catch(e){error.value=errorMessage(e)}}
async function setNotePrivate(){if(!current.value||!await flush())return;const note=current.value.Note;try{await request('/note/private',{noteId:note.NoteId,private:!note.IsPrivate,usn:note.Usn});await refreshDocument();await bootstrap();await load()}catch(e){error.value=errorMessage(e)}}
async function remove(){if(!current.value||!await confirmAction(t(own.value?(trash.value?'永久删除这篇笔记？此操作不可撤销。':'将笔记放入回收站？'):'从共享列表移除这篇笔记？')))return;try{if(own.value&&trash.value)await request('/note/deleteTrash',{noteId:current.value.Note.NoteId});else if(own.value)await request('/note/deleteNote',{noteIds:[current.value.Note.NoteId],isShared:false});else await request('/share/deleteShareNoteBySharedUser',{noteId:current.value.Note.NoteId,fromUserId:current.value.Note.UserId});dirty.value=false;current.value=null;await bootstrap();await load()}catch(e){error.value=errorMessage(e)}}
async function restore(){if(!notebooks.value.some(n=>n.NotebookId===current.value.Note.NotebookId)){destination.value='';panel.value='restore';return}try{await request(boot.value.Desktop?'/trash/restoreNote':'/web/restore',{noteId:current.value.Note.NoteId});current.value=null;await bootstrap();await load()}catch(e){error.value=errorMessage(e)}}
async function move(copy=false){if(isSharedNote.value&&!copy||!await flush()||!destination.value)return;const restoring=panel.value==='restore';try{const noteId=current.value.Note.NoteId;if(isSharedNote.value){if(!await copyReceived(request,'note',current.value.Note.UserId,noteId,{noteIds:[noteId],notebookId:destination.value,fromUserId:current.value.Note.UserId}))return}else if(restoring&&boot.value.Desktop)await request('/trash/restoreNote',{noteId,notebookId:destination.value});else await request(copy?'/note/copyNote':'/note/moveNote',{noteIds:[noteId],notebookId:destination.value});panel.value='';await bootstrap();await load();if(restoring){current.value=null;return}await open(noteId)}catch(e){error.value=errorMessage(e)}}
async function share(){if(shareBusy.value||!shareEmail.value.trim())return;shareBusy.value=true;try{const result=await request('/share/addShareNote',{noteId:current.value.Note.NoteId,emails:[shareEmail.value.trim()],perm:0});const failures=Object.values(result).filter((r:any)=>!r.Ok);if(failures.length)throw new Error(String((failures[0] as any).Msg||'sharingLoadFailed'));shareEmail.value='';await bootstrap();await showShare()}catch(e){error.value=errorMessage(e)}finally{shareBusy.value=false}}
async function showShare(){panel.value='share';try{const r=await request('/web/shareMembers',{noteId:current.value.Note.NoteId});members.value=r.Users||[]}catch(e){error.value=errorMessage(e)}}
async function revoke(id:string){try{await request('/share/deleteShareNote',{noteId:current.value.Note.NoteId,toUserId:id});await bootstrap();await showShare()}catch(e){error.value=errorMessage(e)}}
async function history(){panel.value='history';try{histories.value=await request('/noteContentHistory/listHistories',{noteId:current.value.Note.NoteId})||[]}catch(e){error.value=errorMessage(e)}}
async function restoreFullHistory(h:any){
 if(restoringHistory.value||!writable.value||!h.FilesComplete)return
 if(!await confirmAction(t('恢复此版本的正文、格式和附件？当前版本会保留在历史中。')))return
 if(!await flush())return
 const noteId=current.value.Note.NoteId
 restoringHistory.value=true
 try{
  await request('/noteContentHistory/restore',{noteId,historyId:h.HistoryId||h.Id,usn:current.value.Note.Usn})
  if(current.value?.Note.NoteId===noteId){
   const doc=await request('/web/document',{noteId})
   if(current.value?.Note.NoteId===noteId){current.value=doc;title.value=doc.Note.Title;content.value=doc.Content||'';tags.value=(doc.Note.Tags||[]).join(',');dirty.value=false;await attachmentsFor(noteId);panel.value=''}
  }
  await load()
 }catch(e){error.value=errorMessage(e)}finally{restoringHistory.value=false}
}
function chooseImage(){imageInput.value?.click()}
function chooseAttach(){attachInput.value?.click()}
function appendUpload(value:string){content.value+=(content.value&& !content.value.endsWith('\n')?'\n':'')+value;changed()}
async function uploadImage(event:Event){const input=event.target as HTMLInputElement,file=input.files?.[0];input.value='';if(!file||!current.value)return;try{const result:any=await upload('/file/pasteImage',file,{noteId:current.value.Note.NoteId});if(!result.Id)throw new Error(result.Msg||t('图片上传失败'));const src='/api2/file/getImage?fileId='+encodeURIComponent(result.Id);appendUpload(current.value.Note.IsMarkdown?`![${file.name}](${src})`:`<img src="${src}" alt="${file.name}">`)}catch(e){error.value=errorMessage(e)}}
async function uploadAttach(event:Event){const input=event.target as HTMLInputElement,file=input.files?.[0];input.value='';if(!file||!current.value||!await flush())return;try{await upload('/attach/uploadAttach',file,{noteId:current.value.Note.NoteId});await refreshDocument();await attachmentsFor(current.value.Note.NoteId);panel.value='attachments'}catch(e){error.value=errorMessage(e)}}
async function deleteAttach(attachId:string){if(!await confirmAction(t('删除此附件？'))||!await flush())return;try{await request('/attach/deleteAttach',{attachId});await refreshDocument();await attachmentsFor(current.value.Note.NoteId)}catch(e){error.value=errorMessage(e)}}
const exporting=ref(false),exportNotice=ref('')
async function saveExport(filename:string,bytes:Uint8Array){
 if(boot.value.Desktop){
  const result=await request('/desktop/exportFile',{filename,data:base64Bytes(bytes)})
  if(!result.Cancelled)exportNotice.value=t('笔记已导出')
  return
 }
 const blob=new Blob([new Uint8Array(bytes)],{type:filename.endsWith('.zip')?'application/zip':filename.endsWith('.rtf')?'application/rtf':'text/markdown;charset=utf-8'}),url=URL.createObjectURL(blob),a=document.createElement('a')
 a.href=url;a.download=filename;document.body.append(a);a.click();a.remove();setTimeout(()=>URL.revokeObjectURL(url),1000)
}
async function download(){
 if(!current.value||exporting.value)return
 exporting.value=true;exportNotice.value='';error.value=''
 try{
  if(!await flush())return
  const md=current.value.Note.IsMarkdown
  await saveExport(exportName(title.value)+(md?'.md':'.rtf'),new TextEncoder().encode(md?hugoMarkdown(current.value.Note,content.value,currentNotebookTitle.value):htmlToRtf(content.value,title.value)))
 }catch(e){error.value=errorMessage(e)}finally{exporting.value=false}
}
async function downloadBook(id:string){
 bookMenu.value=''
 if(exporting.value)return
 exporting.value=true;exportNotice.value='';error.value=''
 try{
  if(!await flush())return
  const book=notebooks.value.find(n=>n.NotebookId===id)
  if(!book)return
  const bytes=await notebookZip(book,async function*(selected){
   const seen=new Set<string>()
   for(let page=1;;page++){
    const batch=await request<any[]>('/web/notes',{notebookId:selected.NotebookId,page,trash:false,starred:false,sort:'Title'})
    if(!Array.isArray(batch))throw new Error('invalidExportResponse')
    for(const n of batch){
     if(seen.has(n.NoteId))throw new Error('invalidExportResponse')
     seen.add(n.NoteId)
     const doc=await request('/web/document',{noteId:n.NoteId})
     if(!doc.Note||typeof doc.Content!=='string'||doc.Note.NotebookId!==selected.NotebookId)throw new Error('invalidExportResponse')
     yield doc
    }
    if(batch.length<100)break
   }
  })
  await saveExport(exportName(book.Title,'notebook')+'.zip',bytes)
 }catch(e){error.value=errorMessage(e)}finally{exporting.value=false}
}

function leave(e:BeforeUnloadEvent){if(dirty.value||saving.value||importDialog.value?.pending){e.preventDefault();e.returnValue=''}}
function isEditable(target:EventTarget|null){const el=target as HTMLElement|null;return !!el&&(el.isContentEditable||['INPUT','TEXTAREA','SELECT'].includes(el.tagName))}
function shortcut(e:KeyboardEvent){if((e.key==='/'||e.key==='F3')&&!isEditable(e.target)&&!e.metaKey&&!e.ctrlKey&&!e.altKey){e.preventDefault();focusGlobalSearch();return}if((e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==='k'){e.preventDefault();commandOpen.value=true;return}if(e.key==='Escape'){bookMenu.value='';clearNoteSelection();sortOpen.value=false}if((e.ctrlKey||e.metaKey)&&e.key==='s'){e.preventDefault();flush()}}
function handleSyncResult(result:any){
 const value=result?.detail||result||{}
 if(value.Ok===false){error.value=errorMessage(value.Msg||'syncFailed');return}
 if(value.Full)error.value=''
}
// Media is downloaded after reset-sync returns. Refresh only profile and
// attachment metadata; never replace the editor's unsaved text or selection.
let mediaTimer:ReturnType<typeof setTimeout>|undefined,mediaUnmounted=false,lastMediaState=''
async function pollMedia(){
 if(mediaUnmounted)return
 if(!boot.value.Desktop){if(!authenticated.value)mediaTimer=setTimeout(pollMedia,1000);return}
 try{
  const status=await request('/web/downloadStatus')
  if(mediaUnmounted)return
  const state=JSON.stringify(status)
  if(state!==lastMediaState&&(status.Completed||status.ProfileReady)){
   if(!await bootstrap())return
   if(current.value)await attachmentsFor(current.value.Note.NoteId)
  }
  lastMediaState=state
  if(status.Running&&!mediaUnmounted)mediaTimer=setTimeout(pollMedia,1000)
 }catch{/* A failed media poll must not turn local note sync into a failure. */}
}
onMounted(()=>{mediaTimer=setTimeout(pollMedia,1000)})
onBeforeUnmount(()=>{mediaUnmounted=true;clearTimeout(mediaTimer)})
onMounted(async()=>{(window as any).__gemsnoteBeforeLogout=flush;(window as any).__gemsnoteBeforeReset=flush;(window as any).__gemsnoteAfterReset=()=>{dirty.value=false;current.value=null;loadId++;notesLoadId++};(window as any).__gemsnoteSyncNow=async()=>{if(!await flush())return false;if(!await bootstrap())return false;await load();return true};window.addEventListener('sync-result',handleSyncResult as EventListener);window.addEventListener('beforeunload',leave);window.addEventListener('keydown',shortcut);const wails=(window as any).runtime;if(wails?.EventsOn){const offRevoked=wails.EventsOn('shared-notes-revoked',(ids:string[])=>{if(ids?.includes(current.value?.Note?.NoteId)){error.value=t('该共享笔记已被撤销访问权限');current.value=null;attachments.value=[]}});const offSync=wails.EventsOn('sync-finished',async(result:any)=>{handleSyncResult(result);if(result?.Reset){if(result?.Ok===false){dirty.value=false;current.value=null;try{if(await bootstrap())await load()}catch(e){error.value=errorMessage(e)}}return}try{if(!await bootstrap())return;await load();if(current.value&&!dirty.value){const noteId=current.value.Note.NoteId;const doc=await request('/web/document',{noteId});if(current.value?.Note.NoteId===noteId&&!dirty.value){current.value=doc;title.value=doc.Note.Title;content.value=doc.Content||'';tags.value=(doc.Note.Tags||[]).join(',')}}}catch(e){error.value=errorMessage(e)}});if(typeof offRevoked==='function')runtimeUnsubscribers.push(offRevoked);if(typeof offSync==='function')runtimeUnsubscribers.push(offSync)}try{if(await bootstrap()){await load();if(route.params.noteId)await open(String(route.params.noteId))}}catch(e){error.value=errorMessage(e)}finally{if(!openAttempt)openingNote.value=false}})
onBeforeUnmount(()=>{delete (window as any).__gemsnoteBeforeLogout;delete (window as any).__gemsnoteBeforeReset;delete (window as any).__gemsnoteAfterReset;delete (window as any).__gemsnoteSyncNow;clearTimeout(saveTimer);clearTimeout(searchTimer);stopResize?.();runtimeUnsubscribers.splice(0).forEach(unsubscribe=>unsubscribe());document.body.classList.remove('panel-resizing');window.removeEventListener('sync-result',handleSyncResult as EventListener);window.removeEventListener('beforeunload',leave);window.removeEventListener('keydown',shortcut);})
onBeforeRouteLeave(async(to)=>{if(to.path!=='/login'&&importDialog.value?.pending&&!await confirmAction(t('关闭后将无法继续本次导入，已导入内容会保留。确认关闭？')))return false;return await flush()})
watch(()=>route.params.noteId,id=>{if(id&&id!==current.value?.Note.NoteId)open(String(id));else if(!id)flush().then(ok=>{if(ok)current.value=null})})
watch(()=>sorted.value.map(note=>note.NoteId).join(','),()=>{
 const visible=new Set(notes.value.map(note=>note.NoteId))
 noteSelection.value={ids:new Set([...noteSelection.value.ids].filter(id=>visible.has(id))),anchor:visible.has(noteSelection.value.anchor)?noteSelection.value.anchor:''}
 selectionMenu.value=null
})
watch(boot,value=>{setAssistantAccount(value);detachAssistant();if(value.User)detachAssistant=attachAssistantWorkspace({prepare:prepareHarnessAI,changed:harnessChanged,save:harnessSave})})
watch(()=>({openingNote:openingNote.value,id:current.value?.Note.NoteId||'',title:current.value?title.value:'',notebookId:current.value?.Note.NotebookId||'',selectedNotebookId:notebook.value,selectedNotebookTitle:notebooks.value.find(n=>n.NotebookId===notebook.value)?.Title||'',privateNotebook:!!notebook.value&&privateBook(notebook.value),markdown:!!current.value?.Note.IsMarkdown,private:!!current.value&&(!!current.value.AIPrivate||privateNote(current.value.Note)),writable:!!current.value&&writable.value&&!trash.value}),value=>{assistantContext.value=value},{deep:true})
</script>
<template>
<main v-if="!authenticated" class="auth-shell" aria-busy="true"></main>
<div v-else class="app-shell">
<header class="topbar">
<RouterLink to="/note" class="space-brand topbar-brand" :title="t('珠玑笔记')"><img :src="brandMark" :alt="t('珠玑笔记')"><span>{{t('珠玑笔记')}}</span></RouterLink>
<button class="topbar-toggle" :title="t(notebooksVisible?'隐藏我的空间':'展开我的空间')" :aria-label="t(notebooksVisible?'隐藏我的空间':'展开我的空间')" :aria-expanded="notebooksVisible" @click="toggleSpace"><UiIcon :name="notebooksVisible?'panel-left-close':'panel-left'"/></button>
<div class="global-search">
<UiIcon name="search"/>
<input ref="globalSearchInput" class="global-search-input" v-model="search" type="search" :placeholder="tr('搜索全部笔记…','Search all notes…')" :aria-label="tr('全局搜索','Global search')" @input="globalSearchTyping" @keydown.enter.prevent="runSearch" @keydown.esc.prevent="clearGlobalSearch">
<kbd v-if="!search" aria-hidden="true">/</kbd>
</div>
<Navigation workspace :admin="boot.IsAdmin" :user="boot.User" :pending="syncPending" :desktop="boot.Desktop" @synced="bootstrap"/>
</header>
<CommandPalette v-model:query="commandQuery" :open="commandOpen" :items="commandItems" :label="tr('命令面板','Command palette')" :placeholder="tr('搜索笔记，或输入命令…','Search notes or run a command…')" :empty-text="tr('没有匹配项','No matches')" :search-text="tr('搜索笔记或命令','Search notes or commands')" :hints="{select:tr('选择','select'),open:tr('打开','open'),close:tr('关闭','close')}" @close="closeCommands"/>
<div class="shell workspace" :class="{'mobile-list-open':mobileNotesVisible,'has-note':!!current}">
<div v-if="sidebar" class="drawer-backdrop" @click="sidebar=false"></div>
<aside v-if="notebooksVisible" class="notebooks" :class="{mobileOpen:sidebar}" :style="{width:notebooksWidth+'px'}">
<div class="side-head"><span>{{t('我的空间')}}</span><div class="panel-actions"><button class="icon-button" @click="addBook()" :title="t('新建笔记本')" :aria-label="t('新建笔记本')"><UiIcon name="plus"/></button></div></div>
<div class="notebook-scroll">
<p v-if="exporting" role="status">{{t('正在导出…')}}</p>
<p v-if="error&&!current" class="error" role="alert">{{error}}</p>
<p v-if="exportNotice&&!current" role="status">{{exportNotice}}</p>
<input class="notebook-search" v-model="notebookSearch" :placeholder="t('搜索笔记本')" :aria-label="t('搜索笔记本')">
<button :class="{selected:!notebook&&!trash&&!starred&&!sharedOwner&&!sharingRecipient}" @click="select()">{{t('所有笔记')}} <small>{{totalNotes}}</small></button>
<button :class="{selected:starred}" @click="select('','',false,true)"><UiIcon name="star" filled class="inline"/>{{t('已加星')}} <small>{{boot.TotalStarred||0}}</small></button>
<h3 v-if="filteredBooks.length" class="side-group">{{tr('笔记本','Notebooks')}}</h3>
<div v-for="n in filteredBooks" :key="n.NotebookId" class="notebook-row" :class="{selected:notebook===n.NotebookId,'notebook-drop-target':dropBook===n.NotebookId,'notebook-drop-after':dropAfter}" :draggable="!bookOrderBusy" @dragstart="draggingBook=n.NotebookId;$event.dataTransfer?.setData('text/plain',n.NotebookId)" @dragend="draggingBook='';dropBook=''" @dragover="dragOverBook(n,$event)" @drop.prevent="reorderBook(n)" :style="{paddingLeft:4+n.depth*16+'px'}">
<button class="notebook-select" @click="selectBook(n)"><span class="tree-toggle" :aria-hidden="true"><UiIcon v-if="hasChildren(n)" :name="expandedNotebooks.has(n.NotebookId)?'chevron-down':'chevron-right'"/></span> <span class="private-title" :title="n.Title"><UiIcon v-if="privateBook(n.NotebookId)" name="lock"/>{{n.Title}}</span><small>{{n.NumberNotes}}</small></button>
<DropdownMenuRoot :modal="false" :open="bookMenu===n.NotebookId" @update:open="value=>bookMenu=value?n.NotebookId:''">
<DropdownMenuTrigger as-child><button class="notebook-more" :aria-label="t('{name} 菜单',{name:n.Title})"><UiIcon name="more"/></button></DropdownMenuTrigger>
<DropdownMenuPortal>
<DropdownMenuContent class="notebook-menu" :aria-label="t('{name} 菜单',{name:n.Title})" align="start" :side-offset="4" :collision-padding="8">
<DropdownMenuItem :aria-label="t('新增子笔记本')" @select="addBook(n.NotebookId)">{{t('新增')}}</DropdownMenuItem>
<DropdownMenuItem @select="bookAction(n.NotebookId)">{{t('重命名')}}</DropdownMenuItem>
<DropdownMenuItem @select="showBookMove(n.NotebookId)">{{t('移动')}}</DropdownMenuItem>
<DropdownMenuItem @select="showNotebookSharing(n)">{{t('共享')}}</DropdownMenuItem>
<DropdownMenuItem @select="setBookPrivate(n)">{{t(n.IsPrivate?'取消私有':'设为私有')}}</DropdownMenuItem>
<DropdownMenuItem @select="bookAction(n.NotebookId,true)">{{t('删除')}}</DropdownMenuItem>
<DropdownMenuSeparator/>
<DropdownMenuItem :aria-label="t('导入笔记/笔记本')" @select="showImport(n.NotebookId)">{{t('导入')}}</DropdownMenuItem>
<DropdownMenuItem :aria-label="t('导出笔记本（ZIP）')" :disabled="exporting" @select="downloadBook(n.NotebookId)">{{t('导出')}}</DropdownMenuItem>
</DropdownMenuContent>
</DropdownMenuPortal>
</DropdownMenuRoot>
</div>
<h3 class="side-group">{{t('共享给我')}}</h3>
<p v-if="boot.SharedCache==='unsupported'" class="muted">{{t('服务端不支持共享离线缓存')}}</p>
<div v-for="owner in receivedOwners" :key="owner.UserId" class="sharing-owner">
<button :class="{selected:sharedOwner===owner.UserId&&!notebook}" @click="selectReceivedOwner(owner.UserId)" :title="owner.Username"><UiIcon v-if="receivedBooks(owner.UserId).length" :name="expandedSharedOwners.has(owner.UserId)?'chevron-down':'chevron-right'" class="inline"/><UiIcon v-else name="share" class="inline"/>{{owner.Username}} <small>{{owner.NoteIds?.length||0}}</small></button>
<template v-if="expandedSharedOwners.has(owner.UserId)">
<div v-for="n in receivedBooks(owner.UserId)" :key="n.NotebookId" class="shared-notebook-row" :style="{paddingLeft:16+n.depth*16+'px'}">
<button :class="{selected:sharedOwner===owner.UserId&&notebook===n.NotebookId}" @click="select(n.NotebookId,owner.UserId)" :title="n.Title"><UiIcon name="folder" class="inline"/>{{n.Title}}</button>
<DropdownMenuRoot><DropdownMenuTrigger as-child><button class="notebook-more" :aria-label="t('{name} 菜单',{name:n.Title})"><UiIcon name="more"/></button></DropdownMenuTrigger><DropdownMenuPortal><DropdownMenuContent class="notebook-menu"><DropdownMenuItem @select="showNotebookSharing(n,owner.UserId)">{{tr('复制到我的账号','Copy to my account')}}</DropdownMenuItem></DropdownMenuContent></DropdownMenuPortal></DropdownMenuRoot>
</div>
</template>
</div>
<p v-if="!receivedOwners.length" class="muted">{{t('暂无共享内容')}}</p>
<h3 class="side-group">{{t('我共享的')}}</h3>
<div v-for="u in boot.Sharing?.Recipients||[]" :key="u.UserId" class="sharing-recipient">
<button :class="{selected:sharingRecipient===u.UserId&&!notebook}" @click="selectSharingRecipient(u.UserId)" :title="u.Username"><UiIcon v-if="sentBooks(u).length" :name="expandedSharingRecipients.has(u.UserId)?'chevron-down':'chevron-right'" class="inline"/><UiIcon v-else name="share" class="inline"/>{{u.Username}} <small>{{u.NoteIds.length}}</small></button>
<template v-if="expandedSharingRecipients.has(u.UserId)">
<div v-for="n in sentBooks(u)" :key="n.NotebookId" class="shared-notebook-row" :style="{paddingLeft:16+n.depth*16+'px'}">
<button :class="{selected:sharingRecipient===u.UserId&&notebook===n.NotebookId}" :title="n.Title" @click="select(n.NotebookId,'',false,false,u.UserId)"><UiIcon name="folder" class="inline"/>{{n.Title}}</button>
<DropdownMenuRoot :modal="false"><DropdownMenuTrigger as-child><button class="notebook-more" :aria-label="t('{name} 菜单',{name:n.Title})" :disabled="outgoingUnshareBusy"><UiIcon name="more"/></button></DropdownMenuTrigger><DropdownMenuPortal><DropdownMenuContent class="notebook-menu"><DropdownMenuItem @select="unshareOutgoingNotebook(n,u)">{{t('取消共享')}}</DropdownMenuItem></DropdownMenuContent></DropdownMenuPortal></DropdownMenuRoot>
</div>
</template></div>
<p v-if="!boot.Sharing?.Recipients?.length" class="muted">{{t('暂无共享内容')}}</p>
<h3 class="side-group">{{t('标签')}}</h3>
<input class="tag-filter" v-model="tagSearch" type="search" :placeholder="t('过滤标签')" :aria-label="t('过滤标签')">
<p v-if="!tagSearch.trim()&&(boot.Tags||[]).length>10" class="muted">{{t('显示笔记最多的 10 个标签，其他请过滤查找')}}</p>
<div class="tags sidebar-tags">
<button v-for="tag in filteredTags" :key="tag.Tag" :class="{selected:tagFilter===tag.Tag}" :title="`${tag.Tag} (${t('{count}篇笔记',{count:tag.Count||0})})`" @click="selectTag(tag.Tag)"><span>#{{tag.Tag}}</span><small>{{tag.Count||0}}</small></button>
<p v-if="!filteredTags.length" class="muted">{{t(tagSearch.trim()?'没有匹配的标签':'暂无标签')}}</p>
</div>
<div class="trash-tree">
<button class="trash-root" :class="{selected:trash&&!notebook}" :aria-expanded="trashExpanded" @click="selectTrashRoot"><UiIcon v-if="trashTree.length" :name="trashExpanded?'chevron-down':'chevron-right'" class="inline"/><UiIcon name="delete" class="inline"/>{{t('回收站')}}</button>
<template v-if="trashExpanded">
<div v-for="n in visibleTrashBooks" :key="n.NotebookId" class="notebook-row trash-notebook-row" :class="{selected:trash&&notebook===n.NotebookId}" :style="{paddingLeft:4+(n.depth+1)*16+'px'}">
<button class="notebook-select" :aria-expanded="hasChildren(n)?expandedTrashBooks.has(n.NotebookId):undefined" @click="selectTrashBook(n)"><span class="tree-toggle" :aria-hidden="true"><UiIcon v-if="hasChildren(n)" :name="expandedTrashBooks.has(n.NotebookId)?'chevron-down':'chevron-right'"/></span><span class="private-title" :title="n.Title"><UiIcon name="folder"/>{{n.Title}}</span><small>{{n.NumberNotes||0}}</small></button>
<DropdownMenuRoot :modal="false"><DropdownMenuTrigger as-child><button class="notebook-more" :aria-label="t('{name} 菜单',{name:n.Title})" :disabled="trashActionBusy"><UiIcon name="more"/></button></DropdownMenuTrigger><DropdownMenuPortal><DropdownMenuContent class="notebook-menu" :aria-label="t('{name} 菜单',{name:n.Title})" align="start" :side-offset="4" :collision-padding="8"><DropdownMenuItem :disabled="trashActionBusy" @select="trashBookAction(n)">{{t('恢复笔记本')}}</DropdownMenuItem><DropdownMenuItem :disabled="trashActionBusy" @select="trashBookAction(n,true)">{{t('永久删除')}}</DropdownMenuItem></DropdownMenuContent></DropdownMenuPortal></DropdownMenuRoot>
</div>
</template>
</div>
</div>
<div class="resize-handle" role="separator" tabindex="0" aria-orientation="vertical" :aria-label="t('调节我的空间宽度')" :aria-valuenow="notebooksWidth" aria-valuemin="180" aria-valuemax="520" @keydown.arrow-left.prevent="resizeBy('notebooks',-10)" @keydown.arrow-right.prevent="resizeBy('notebooks',10)" @pointerdown.prevent="resizePanel('notebooks',$event)"></div>
</aside>
<section v-if="notesVisible" class="note-list" :style="{width:notesWidth+'px'}">
<div class="list-head">
<div class="note-sort-menu"><DropdownMenuRoot v-model:open="sortOpen" :modal="false">
<DropdownMenuTrigger as-child><button class="icon-button" :title="t('排序方式')" :aria-label="t('排序方式')"><UiIcon name="sort"/></button></DropdownMenuTrigger>
<DropdownMenuPortal>
<DropdownMenuContent class="note-sort-options" :aria-label="t('排序方式')" align="start" :side-offset="6" :collision-padding="8">
<DropdownMenuRadioGroup :model-value="sortValue" @update:model-value="applySort">
<DropdownMenuRadioItem v-for="option in sortOptions" :key="`${option[0]}:${option[1]}`" :value="`${option[0]}:${option[1]?'asc':'desc'}`">{{t(option[2])}}</DropdownMenuRadioItem>
</DropdownMenuRadioGroup>
</DropdownMenuContent>
</DropdownMenuPortal>
</DropdownMenuRoot></div>
<h2 :title="notesHeading">{{notesHeading}}</h2>
<span class="list-count">{{sorted.length}}</span>
<div class="note-header-actions">
<button v-if="trash" class="icon-button" :disabled="trashActionBusy" @click="emptyTrash" :title="t('清空回收站')" :aria-label="t('清空回收站')"><UiIcon name="delete"/></button>
<button v-if="!trash" class="icon-button" @click="create(false)" :title="t('新建富文本笔记')" :aria-label="t('新建富文本笔记')"><UiIcon name="plus"/></button>
<button v-if="!trash" class="icon-button" @click="create(true)" :title="t('新建 Markdown 笔记')" :aria-label="t('新建 Markdown 笔记')"><UiIcon name="markdown"/></button>
<button class="icon-button desktop-only" @click="hideNotes" :title="t('隐藏笔记栏')" :aria-label="t('隐藏笔记栏')"><UiIcon name="chevron-left"/></button>
</div>
</div>
<div class="note-search-row">
<input class="note-search" v-model="search" type="search" :placeholder="t('搜索笔记')" :aria-label="t('搜索笔记')" @input="scheduleSearch" @keydown.enter.prevent="runSearch">
<label v-if="!sharedOwner" class="search-scope"><input type="checkbox" v-model="searchAllNotebooks" @change="runSearch">{{t('搜索所有笔记本')}}</label>
</div>
<div v-if="selectedNotes.length>1" class="note-selection-bar" role="status">
<span>{{t('已选中 {count} 篇笔记',{count:selectedNotes.length})}}</span>
<button class="icon-button" :aria-label="t('所选笔记操作')" @click="showSelectionMenu($event)"><UiIcon name="more"/></button>
<button class="icon-button" :aria-label="t('取消选择')" @click="clearNoteSelection"><UiIcon name="close"/></button>
</div>
<NoteListViewport :items="sorted" :reset-key="listKey" :loading="listLoading" :has-more="listHasMore&&!listError" @load-more="loadMoreNotes" :aria-label="t('笔记列表')">
<template #default="{item:n}">
<div class="note-row">
<button v-if="!sharedOwner&&!trash&&!n.IsShared" class="star-button" :aria-label="t(n.IsStar?'取消加星':'加星')" @click="setStar(n)"><UiIcon name="star" :filled="n.IsStar"/></button>
<button class="note-item" :class="{selected:noteSelection.ids.has(n.NoteId),current:current?.Note.NoteId===n.NoteId}" :aria-pressed="noteSelection.ids.has(n.NoteId)" :aria-current="current?.Note.NoteId===n.NoteId?'true':undefined" @mousedown="($event.ctrlKey||$event.metaKey||$event.shiftKey)&&$event.preventDefault()" @click="selectNoteRow(n,$event)" @contextmenu.prevent="noteContextMenu(n,$event)">
<strong :title="n.Title||t('未命名')"><UiIcon v-if="privateNote(n)" name="lock" class="private-lock"/><span v-if="n.IsDirty" class="note-pending-dot" :aria-label="t('有未同步的更改')"></span>{{n.Title||t('未命名')}}</strong>
<p class="note-desc">{{n.Desc||t('暂无摘要')}}</p>
<div class="note-meta"><span v-for="tag in (n.Tags||[]).slice(0,2)" :key="tag" class="note-tag">{{tag}}</span><span class="note-time">{{relativeTime(n.UpdatedTime)}}</span><span class="note-format">{{n.IsMarkdown?'MD':'RT'}}</span><span v-if="n.Perm===0" class="note-readonly">{{t('只读')}}</span></div>
</button>
</div>
</template>
<template #empty><div v-if="listLoading" class="note-load-status" role="status">{{t('正在加载…')}}</div><div v-if="listError" class="note-load-status error" role="alert">{{listError}} <button @click="loadMoreNotes">{{t('重试')}}</button></div><div v-if="!notes.length&&!listLoading&&!listError" class="empty"><UiIcon :name="search.trim()?'search':'file-text'"/><p>{{search.trim()?tr('没有匹配的笔记','No matching notes'):t('这里还没有笔记')}}</p></div></template>
</NoteListViewport>
<div class="resize-handle" role="separator" tabindex="0" aria-orientation="vertical" :aria-label="t('调节笔记栏宽度')" :aria-valuenow="notesWidth" aria-valuemin="180" aria-valuemax="520" @keydown.arrow-left.prevent="resizeBy('notes',-10)" @keydown.arrow-right.prevent="resizeBy('notes',10)" @pointerdown.prevent="resizePanel('notes',$event)"></div>
</section>
<main class="editor" :inert="aiApplying||undefined" :aria-busy="aiApplying">
<p v-if="exportNotice" class="sync-success" role="status">{{exportNotice}} <button @click="exportNotice=''">{{t('关闭')}}</button></p>
<p v-if="error" role="alert" class="error">{{error}} <button @click="error=''">{{t('关闭')}}</button>
</p>
<template v-if="current">
<header class="doc-head">
<div class="doc-crumb"><span class="crumb-book"><UiIcon name="folder"/>{{currentNotebookTitle}}</span><span v-if="isSharedNote&&sharedBy" class="crumb-shared">{{t('共享自：')}}{{sharedBy}}</span><span class="note-id" :title="current.Note.NoteId">{{current.Note.NoteId}}</span></div>
<div class="doc-title-row">
<UiIcon v-if="current.AIPrivate||privateNote(current.Note)" name="lock" class="private-lock"/>
<input ref="noteTitleInput" class="toolbar-title" v-model="title" :readonly="!writable" @input="changed" :aria-label="t('笔记标题')">
<span v-if="isSharedNote" class="shared-cache-label">{{sharedCacheLabel}}</span>
<button class="icon-button mobile-only" :title="tr('返回笔记列表','Back to notes')" :aria-label="tr('返回笔记列表','Back to notes')" @click="showNotes"><UiIcon name="chevron-left"/></button>
</div>
<div class="toolbar">
<div class="toolbar-actions">
<button v-if="writable" class="title-icon-button" :title="t(preview?'编辑':'预览')" :aria-label="t(preview?'编辑':'预览')" @click="preview=!preview"><UiIcon :name="preview?'edit':'preview'"/></button>
<span v-if="writable||attachments.length" class="group-sep" aria-hidden="true"></span>
<button v-if="writable&&!trash" class="title-icon-button" :title="t('图片')" :aria-label="t('图片')" @click="chooseImage"><UiIcon name="image"/></button>
<button v-if="writable&&!trash" class="title-icon-button" :title="t('附件')+(attachments.length?` (${attachments.length})`:'')" :aria-label="t('附件')" @click="panel='attachments'"><UiIcon name="attachment"/></button>
<button v-else-if="attachments.length" class="title-icon-button" :title="t('附件')+` (${attachments.length})`" :aria-label="t('附件')" @click="panel='attachments'"><UiIcon name="attachment"/></button>
<span v-if="own&&!trash" class="group-sep" aria-hidden="true"></span>
<button v-if="own&&!trash" class="title-icon-button" :title="t('移动/复制')" :aria-label="t('移动/复制')" @click="panel='move'"><UiIcon name="move"/></button>
<button v-else-if="isSharedNote" class="title-icon-button" :title="t('复制到我的笔记本')" :aria-label="t('复制到我的笔记本')" @click="destination='';panel='move'"><UiIcon name="copy"/></button>
<button v-if="own&&!trash" class="title-icon-button" :title="t('共享')" :aria-label="t('共享')" @click="showShare"><UiIcon name="share"/></button>
<button v-if="own&&!trash" class="title-icon-button" :title="t(current.Note.IsPrivate?'取消私有':'设为私有')" :aria-label="t(current.Note.IsPrivate?'取消私有':'设为私有')" @click="setNotePrivate"><UiIcon :name="current.Note.IsPrivate?'lock':'unlock'"/></button>
<button v-if="own&&!(boot.Desktop&&current.Note.IsTrash)" class="title-icon-button" :title="t('历史')" :aria-label="t('历史')" @click="history"><UiIcon name="history"/></button>
<button v-if="!(boot.Desktop&&current.Note.IsTrash)" class="title-icon-button" :disabled="exporting" :title="t('导出')" :aria-label="t('导出')" @click="download"><UiIcon name="export"/></button>
<button v-if="trash&&own" class="title-icon-button" :title="t('恢复')" :aria-label="t('恢复')" @click="restore"><UiIcon name="restore"/></button>
<span v-if="own||writable" class="group-sep" aria-hidden="true"></span>
<button v-if="own||writable" class="title-icon-button" :title="t('删除')" :aria-label="t('删除')" @click="remove"><UiIcon name="delete"/></button>
</div>
<span class="toolbar-spacer"></span>
<input ref="imageInput" class="visually-hidden" type="file" accept="image/*" :aria-label="t('选择图片')" @change="uploadImage">
<input ref="attachInput" class="visually-hidden" type="file" :aria-label="t('选择附件')" @change="uploadAttach">
</div>
</header>
<div class="note-info-line" :aria-label="t('笔记基本信息')">
<span :title="currentNotebookTitle">{{t('笔记本：')}}{{currentNotebookTitle}}</span>
<span>{{t('创建：')}}{{formatDate(current.Note.CreatedTime)}}</span>
<span>{{t('修改：')}}{{formatDate(current.Note.UpdatedTime)}}</span>
<span>{{t('格式：')}}{{current.Note.IsMarkdown?'MD':'RT'}}</span>
<span v-if="sharedRecipients" :title="sharedRecipients">{{t('已共享给：')}}{{sharedRecipients}}</span>
<span v-if="sharedBy" :title="sharedBy">{{t('共享自：')}}{{sharedBy}}</span>
</div>
<p v-if="boot.Desktop&&current.Note.IsTrash" class="muted">{{t('回收站仅同步标题，正文保存在服务端。恢复后可查看内容。')}}</p>
<NotePreview v-else-if="preview||!writable" :key="current.Note.NoteId" :content="content" :markdown="current.Note.IsMarkdown" :block-external-media="current.BlockExternalMedia||current.Note.BlockExternalMedia" @error.capture="imageUnavailable"/>
<RichEditor v-else-if="!current.Note.IsMarkdown" :key="`${current.Note.NoteId}:${language}:${current.BlockExternalMedia||current.Note.BlockExternalMedia}`" v-model="content" :block-external-media="current.BlockExternalMedia||current.Note.BlockExternalMedia" @update:model-value="changed"/>
<textarea v-else v-model="content" class="content-editor" @input="changed" :aria-label="t(current.Note.IsMarkdown?'Markdown 正文':'HTML 正文')" spellcheck="false">
</textarea>
<div class="note-tag-line"><span>{{t('标签')}}</span><TagInput :key="current.Note.NoteId" ref="tagInput" v-model="tags" :suggestions="(boot.Tags||[]).map((tag:any)=>tag.Tag)" :readonly="!writable" @update:model-value="changed"/><span class="note-stats">{{noteCharCount}} {{tr('字','chars')}}<template v-if="current.Note.UpdatedTime"> · {{relativeTime(current.Note.UpdatedTime)}}</template></span></div>
<DialogRoot :open="!!panel&&!choosingSharedCopy" @update:open="value=>{if(!value&&!choosingSharedCopy)panel=''}">
<DialogPortal>
<DialogOverlay class="dialog-overlay"/>
<DialogContent class="dialog dialog-surface" :aria-label="t('笔记操作')">
<DialogTitle class="visually-hidden">{{t('笔记操作')}}</DialogTitle>
<button v-if="panel!=='move'&&panel!=='restore'" class="close" @click="panel=''">{{t('关闭')}}</button>
<template v-if="panel==='move'||panel==='restore'">
<h2>{{t(panel==='restore'?'恢复':isSharedNote?'复制到我的笔记本':'移动或复制笔记')}}</h2>
<NotebookPicker v-model="destination" :items="notebookTree"/>
<div class="choice-dialog-actions">
<button v-if="!isSharedNote" :disabled="!destination" @click="move()">{{t(panel==='restore'?'恢复':'移动')}}</button>
<button v-if="panel!=='restore'" :disabled="!destination" @click="move(true)">{{t(isSharedNote?'复制到我的笔记本':'复制')}}</button>
<button @click="panel=''">{{t('取消')}}</button>
</div>
</template>
<template v-if="panel==='share'">
<h2>{{t('共享笔记')}}</h2>
<form @submit.prevent="share">
<label>{{t('用户名或邮箱')}}<ShareRecipientInput v-model="shareEmail" :suggestions="shareSuggestions" :disabled="shareBusy"/></label>
<button :disabled="shareBusy||!shareEmail.trim()">{{t('添加共享')}}</button>
</form>
<p v-for="m in members" :key="m.ToUserId">{{m.Email}} · {{t('只读')}} <button v-if="!m.NotebookHasShared" @click="revoke(m.ToUserId)">{{t('取消共享')}}</button>
</p>
</template>
<template v-if="panel==='attachments'">
<h2>{{t('附件')}}</h2>
<button v-if="writable&&!trash" @click="chooseAttach">{{t('添加附件')}}</button>
<p v-if="sharedQueueMsg" role="status" class="muted">{{sharedQueueMsg}}</p>
<p v-if="!attachments.length" class="muted">{{t('暂无附件')}}</p>
<ul class="attachments">
<li v-for="attachment in attachments" :key="attachment.AttachId">
<span v-if="attachment.CacheState==='missing'" class="missing-attachment" :title="attachment.Title"><UiIcon name="warning"/>{{attachment.Title}}</span>
<a v-else :href="`/api2/attachments/download?attachId=${attachment.AttachId}`">{{attachment.Title}}</a>
<small v-if="attachment.CacheState!=='missing'">{{Math.ceil((attachment.Size||0)/1024)}} KB</small>
<small v-if="isSharedNote||attachment.CacheState==='missing'" class="muted">{{cacheStateLabel(attachment)}}</small>
<button v-if="boot.Desktop&&!isSharedNote&&attachment.CacheState==='missing'" :disabled="!!retryingAttachment" @click="retryAttachment(attachment.AttachId)">{{t('重试下载')}}</button>
<button v-if="isSharedNote&&attachment.CacheState!=='ready'" @click="queueSharedDownload(attachment.AttachId)">{{t('下载供离线使用')}}</button>
<button v-if="writable" @click="deleteAttach(attachment.AttachId)">{{t('删除')}}</button>
</li>
</ul>
</template>
<template v-if="panel==='history'">
<h2>{{t('历史版本')}}</h2>
<p v-if="!histories.length">{{t('暂无历史')}}</p>
<details v-for="h in histories" :key="h.UpdatedTime">
<summary>{{formatDate(h.UpdatedTime)}}</summary>
<pre>{{h.Content}}</pre>
<button v-if="h.FilesComplete" :disabled="!writable||restoringHistory" @click="restoreFullHistory(h)">{{t('恢复正文和附件')}}</button>
<p v-else>{{t('此旧版本没有完整附件快照，仅支持恢复正文。')}}</p>
<button :disabled="!writable" @click="content=h.Content;current.Note.IsMarkdown=typeof h.IsMarkdown==='boolean'?h.IsMarkdown:current.Note.IsMarkdown;changed();panel=''">{{t('恢复到编辑器')}}</button>
</details>
</template>
</DialogContent>
</DialogPortal>
</DialogRoot>
</template>
<div v-else class="welcome">
<img class="welcome-icon" :src="brandMark" :alt="t('珠玑笔记')" />
<h1>{{t('日积字句，终得珠玑。')}}</h1>
<p>{{t('选择笔记或开始全新记录。')}}</p>
<button class="primary" @click="create(true)">{{t('新建笔记')}}</button>
</div>
</main>
<DialogRoot :open="!!notebookDialog&&!choosingSharedCopy" @update:open="value=>{if(!value&&!choosingSharedCopy&&!notebookSharingBusy)notebookDialog=null}">
<DialogPortal><DialogOverlay class="dialog-overlay"/><DialogContent class="dialog dialog-surface" :aria-label="tr('笔记本共享与复制','Notebook sharing and copying')" @escape-key-down="notebookSharingBusy&&$event.preventDefault()" @pointer-down-outside="notebookSharingBusy&&$event.preventDefault()">
<template v-if="notebookDialog">
<DialogTitle>{{notebookDialog.copy?tr('复制共享笔记本','Copy shared notebook'):tr('共享笔记本','Share notebook')}} · {{notebookDialog.title}}</DialogTitle>
<form @submit.prevent="submitNotebookSharing">
<NotebookPicker v-if="notebookDialog.copy" v-model="notebookCopyParent" :items="notebookTree" root :disabled="notebookSharingBusy||!!notebookCopyOperation.id"/>
<label v-else>{{t('用户名或邮箱')}}<ShareRecipientInput v-model="notebookShareIdentity" :suggestions="shareSuggestions" :disabled="notebookSharingBusy"/></label>
<label class="notebook-share-children"><input type="checkbox" v-model="notebookIncludeChildren" :disabled="notebookSharingBusy||!!notebookCopyOperation.id">{{tr('包含当前已有的子笔记本','Include existing subnotebooks')}}</label>
<div v-if="notebookDialog.copy&&notebookCopyOperation.id" role="status"><p>{{t(notebookCopyCancelling||notebookCopyOperation.cancelRequested&&!notebookCopyOperation.cancelled?'正在取消复制：{current} / {total} 篇':notebookCopyOperation.cancelled?'已取消复制：{current} / {total} 篇':'正在分批复制：{current} / {total} 篇',{current:notebookCopyOperation.copied||0,total:notebookCopyOperation.total??'…'})}}</p><progress :value="notebookCopyOperation.copied||0" :max="notebookCopyOperation.total||1"/></div>
<p v-if="!notebookDialog.copy||!notebookCopyOperation.id" class="muted">{{notebookDialog.copy?tr('复制后属于你的账号，可独立编辑，不影响原共享内容。','The copy belongs to your account and can be edited independently.'):tr('共享为只读，笔记本内新增的笔记也会共享。新增子笔记本需要再次共享。','Sharing is read-only and includes new notes in this notebook. Share again to include newly created subnotebooks.')}}</p>
<p v-if="notebookSharingError" class="error" role="alert">{{notebookSharingError}}</p>
<p v-for="member in notebookShareUsers" :key="member.UserId">{{member.Username}} · {{t('只读')}} <button type="button" :disabled="notebookSharingBusy" @click="revokeNotebookShare(member.UserId)">{{t('取消共享')}}</button></p>
<div class="choice-dialog-actions"><button type="submit" :disabled="notebookSharingBusy||notebookCopyCancelling||notebookCopyOperation.cancelRequested&&!notebookCopyOperation.cancelled||(!notebookDialog.copy&&!notebookShareIdentity.trim())">{{notebookDialog.copy?t(notebookCopyOperation.id?'继续复制':'复制'):t('添加共享')}}</button><button type="button" :disabled="notebookCopyCancelling||!notebookDialog.copy&&notebookSharingBusy" @click="notebookDialog.copy?cancelNotebookSharing():notebookDialog=null">{{t(notebookCopyCancelling?'正在取消…':notebookCopyOperation.cancelled?'关闭':notebookDialog.copy&&(notebookSharingBusy||notebookCopyOperation.id)?'取消复制':'取消')}}</button></div>
</form></template>
</DialogContent></DialogPortal></DialogRoot>
<ImportDialog v-if="importing" ref="importDialog" :selected="importTarget" :user-id="boot.User.UserId" :desktop="!!boot.Desktop" @close="importing=false" @changed="imported"/>
<DropdownMenuRoot :modal="false" :open="!!selectionMenu&&selectedNotes.length>0" @update:open="value=>{if(!value)selectionMenu=null}">
<DropdownMenuTrigger as-child><span class="selection-anchor" :style="selectionMenu?{left:selectionMenu.x+'px',top:selectionMenu.y+'px'}:{display:'none'}"/></DropdownMenuTrigger>
<DropdownMenuPortal>
<DropdownMenuContent class="note-selection-menu" :aria-label="t('所选笔记操作')" align="start" :side-offset="2" :collision-padding="8">
<DropdownMenuLabel class="selection-label">{{t('已选中 {count} 篇笔记',{count:selectedNotes.length})}}</DropdownMenuLabel>
<DropdownMenuItem v-if="selectedReceived" :disabled="trash" @select="showBatch('copy')">{{t('复制到我的笔记本')}}</DropdownMenuItem>
<DropdownMenuItem v-else :disabled="trash||!selectedOwned" @select="showBatch('move')">{{t('移动')}}</DropdownMenuItem>
<DropdownMenuItem :disabled="trash||!selectedOwned" :title="!selectedOwned?t('只能共享或删除自己的笔记'):''" @select="showBatch('share')">{{t('共享')}}</DropdownMenuItem>
<DropdownMenuItem :disabled="!selectedOwned" :title="!selectedOwned?t('只能共享或删除自己的笔记'):''" @select="showBatch('delete')">{{t('删除')}}</DropdownMenuItem>
</DropdownMenuContent>
</DropdownMenuPortal>
</DropdownMenuRoot>
<NoteBatchDialog v-if="batchAction" :action="batchAction" :notes="batchNotes" :user-id="boot.User.UserId" :notebooks="notebookTree" :suggestions="shareSuggestions" :trash="trash" @changed="batchChanged" @close="batchAction=null"/>
<DialogRoot :open="!!movingBook" @update:open="value=>{if(!value&&!movingBookBusy)movingBook=''}">
<DialogPortal>
<DialogOverlay class="dialog-overlay"/>
<DialogContent class="dialog dialog-surface" :aria-label="t('移动笔记本')" @pointer-down-outside="movingBookBusy&&$event.preventDefault()">
<DialogTitle as-child><h2>{{t('移动笔记本')}}</h2></DialogTitle>
<NotebookPicker v-model="bookDestination" :items="notebookTree" :exclude="movingBook" root/>
<p v-if="error" role="alert">{{error}}</p>
<div class="choice-dialog-actions">
<button :disabled="movingBookBusy" @click="moveBook">{{t('移动')}}</button>
<button :disabled="movingBookBusy" @click="movingBook=''">{{t('取消')}}</button>
</div>
</DialogContent>
</DialogPortal>
</DialogRoot>
</div>
</div>
</template>
<style scoped>.shared-notebook-row{display:flex;align-items:center}.shared-notebook-row>button:first-child{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis}.shared-notebook-row .notebook-more{flex:none;width:28px}.notebook-share-children{display:flex;align-items:center;gap:8px}.notebook-share-children input{width:auto;margin:0}.note-load-status{padding:10px 12px;font-size:12px;color:var(--text-muted)}.note-load-status.error{color:var(--danger)}.visually-hidden{position:absolute;width:1px;height:1px;padding:0;margin:-1px;overflow:hidden;clip:rect(0,0,0,0);white-space:nowrap;border:0}.note-row{position:relative}.star-button{position:absolute;z-index:1;right:10px;top:9px;padding:2px;border:0;background:transparent;color:var(--warning);opacity:.45;cursor:pointer}.star-button .ui-icon{width:15px;height:15px}.note-row:hover .star-button,.star-button:focus-visible,.star-button[aria-label*="取消"]{opacity:1}.star-button:focus-visible{outline:2px solid currentColor;outline-offset:2px;border-radius:2px}.attachments{padding:0;list-style:none}.attachments li{display:flex;align-items:center;gap:10px;padding:10px 0;border-bottom:1px solid var(--border-soft)}.attachments li a{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.attachments li small{margin-left:auto}.attachments li button{padding:4px 8px;font-size:12px}</style>

<style scoped>
.trash-notebook-row{display:flex;min-width:0}
.trash-notebook-row .notebook-select{margin:0;padding:6px 8px;font-size:13px;line-height:1.45}
.trash-notebook-row .notebook-select:hover{background:var(--surface-hover)}
.trash-notebook-row .notebook-more{flex:none;width:28px;padding:4px}
</style>
