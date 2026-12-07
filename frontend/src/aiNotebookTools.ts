import {objectId} from './api'
import type {AIRequest} from './ai'

export type AssistantNotebook={id:string;title:string;parent:string;usn:number;private:boolean}
export type NotebookChange={notebookId:string;parentNotebookId?:string;title?:string}
type Step={operation:'move'|'rename';id:string;value:string}
type UI={
 authorize:(description:string,always?:boolean)=>Promise<boolean>;
 beforeWrite:()=>Promise<unknown>;changed:(id:string)=>Promise<void>;
 privateRead:(id:string)=>void;
 read?:(id:string)=>void;
}
const validId=(value:unknown):value is string=>typeof value==='string'&&/^[a-f\d]{24}$/.test(value)
const title=(value:unknown):value is string=>typeof value==='string'&&!!value.trim()&&value.length<=200

export function notebookSnapshot(tree:any[]):Map<string,AssistantNotebook>{
 const result=new Map<string,AssistantNotebook>()
 function visit(items:any[],parent=''){
  for(const item of items||[]){
   if(!validId(item.NotebookId)||result.has(item.NotebookId))throw new Error('aiInvalidTask')
   result.set(item.NotebookId,{id:item.NotebookId,title:item.Title||'',parent:item.ParentNotebookId||parent,usn:item.Usn||0,private:!!item.IsPrivate})
   visit(item.Subs||[],item.NotebookId)
  }
 }
 visit(tree);return result
}
function ancestors(books:Map<string,AssistantNotebook>,id:string){
 const result:AssistantNotebook[]=[],seen=new Set<string>()
 while(id){
  if(seen.has(id)||!books.has(id))throw new Error('aiInvalidTask')
  seen.add(id);const book=books.get(id)!;result.push(book);id=book.parent
 }
 return result
}
export function privateNotebook(books:Map<string,AssistantNotebook>,id:string){return ancestors(books,id).some(book=>book.private)}
function path(books:Map<string,AssistantNotebook>,id:string){return ancestors(books,id).reverse().map(book=>book.title).join(' / ')}
function fingerprint(books:Map<string,AssistantNotebook>){return JSON.stringify([...books.values()].sort((a,b)=>a.id.localeCompare(b.id)))}

// Validate the final graph, then find a sequence that also avoids temporary
// cycles (for example, promoting a child before moving its former parent).
export function planNotebookChanges(books:Map<string,AssistantNotebook>,changes:NotebookChange[]){
 if(!Array.isArray(changes)||!changes.length||changes.length>50)throw new Error('aiInvalidTask')
 const final=new Map([...books].map(([id,book])=>[id,{...book}])),seen=new Set<string>()
 for(const change of changes){
  if(!change||!validId(change.notebookId)||seen.has(change.notebookId)||!final.has(change.notebookId)||
   (change.title===undefined&&change.parentNotebookId===undefined))throw new Error('aiInvalidTask')
  seen.add(change.notebookId);const book=final.get(change.notebookId)!
  if(change.parentNotebookId!==undefined){
   if(change.parentNotebookId!==''&&(!validId(change.parentNotebookId)||!final.has(change.parentNotebookId)))throw new Error('aiInvalidTask')
   book.parent=change.parentNotebookId
  }
  if(change.title!==undefined){if(!title(change.title))throw new Error('aiInvalidTask');book.title=change.title.trim()}
 }
 for(const id of final.keys())ancestors(final,id)
 const current=new Map([...books].map(([id,book])=>[id,{...book}])),steps:Step[]=[]
 const pending=changes.filter(c=>current.get(c.notebookId)!.parent!==final.get(c.notebookId)!.parent)
 while(pending.length){
  const index=pending.findIndex(c=>!ancestors(current,final.get(c.notebookId)!.parent).some(book=>book.id===c.notebookId))
  if(index<0)throw new Error('aiInvalidTask')
  const [change]=pending.splice(index,1),book=final.get(change.notebookId)!
  steps.push({operation:'move',id:book.id,value:book.parent});current.get(book.id)!.parent=book.parent
 }
 for(const change of changes){const book=final.get(change.notebookId)!;if(books.get(book.id)!.title!==book.title)steps.push({operation:'rename',id:book.id,value:book.title})}
 return {final,steps,preview:changes.map(change=>({notebookId:change.notebookId,before:path(books,change.notebookId),after:path(final,change.notebookId)}))}
}

export class NotebookTools{
 // A partial or uncertain outcome stops further mutations for this turn.
 blocked=false
 constructor(private request:AIRequest,private ui:UI){}
 async snapshot(signal:AbortSignal){return notebookSnapshot((await this.request('/web/bootstrap',undefined,{signal})).Notebooks||[])}
 async guard(books:Map<string,AssistantNotebook>,ids:string[],signal:AbortSignal){
  const checked=new Set<string>()
  for(const id of ids){
   for(const book of ancestors(books,id)){
    if(checked.has(book.id)||!privateNotebook(books,book.id))continue
    checked.add(book.id)
    if(!await this.ui.authorize(`private-notebook:${book.id}`,true))throw new Error('permissionDenied')
    signal.throwIfAborted();this.ui.privateRead(book.id)
   }
  }
 }
 async read(name:string,args:any,signal:AbortSignal){
  if(name==='search_notebooks'&&(typeof args.query!=='string'||args.query.length>200||args.includePrivate!==undefined&&typeof args.includePrivate!=='boolean'))throw new Error('aiInvalidTask')
  const books=await this.snapshot(signal),result=[]
  const offset=args.offset??0
  if(!Number.isInteger(offset)||offset<0)throw new Error('aiInvalidTask')
  for(const book of books.values()){
   if(name==='search_notebooks'&&!path(books,book.id).toLocaleLowerCase().includes(args.query.toLocaleLowerCase()))continue
   if(privateNotebook(books,book.id)){
    if(!args.includePrivate)continue
   }
   result.push(book)
  }
  const page=result.slice(offset,offset+100),notebooks=[]
  for(const book of page){
   await this.guard(books,[book.id],signal)
   for(const ancestor of ancestors(books,book.id))this.ui.read?.(ancestor.id)
   notebooks.push({notebookId:book.id,title:book.title,parentNotebookId:book.parent,path:path(books,book.id)})
  }
  return {notebooks,total:result.length,nextOffset:offset+100<result.length?offset+100:null}
 }
 async execute(name:string,args:any,signal:AbortSignal){
  if(this.blocked)throw new Error('Notebook changes stopped. Inspect the current structure and ask the user before retrying.')
  const books=await this.snapshot(signal)
  if(name==='create_notebook'){
   const parent=args.parentNotebookId??''
   if(!title(args.title)||parent!==''&&(!validId(parent)||!books.has(parent)))throw new Error('aiInvalidTask')
   await this.guard(books,parent?[parent]:[],signal)
   const id=objectId(),label=args.title.trim()
   if(!await this.ui.authorize(JSON.stringify({operation:name,title:label,parent:path(books,parent),notebookId:id}),true))throw new Error('permissionDenied')
   signal.throwIfAborted();await this.ui.beforeWrite();signal.throwIfAborted()
   if(fingerprint(books)!==fingerprint(await this.snapshot(signal)))throw new Error('aiNoteChanged')
   try{await this.request('/notebook/addNotebook',{notebookId:id,title:label,parentNotebookId:parent},{signal})}
   catch(error){
    // The request may have committed before its response was lost. Never
    // blindly repeat a create or continue a plan with an unknown outcome.
    this.blocked=true
    if(!signal.aborted){
     try{const created=(await this.snapshot(signal)).get(id);if(created&&created.title===label&&created.parent===parent){await this.ui.changed('');return {created:true,notebookId:id,reconciled:true}}}catch{}
    }
    return {created:'unknown',notebookId:id,error:String(error),stop:true}
   }
   await this.refresh();return {created:true,notebookId:id}
  }
  const changes:NotebookChange[]=name==='organize_notebooks'?args.changes:
   name==='rename_notebook'?[{notebookId:args.notebookId,title:args.title}]:
   [{notebookId:args.notebookId,parentNotebookId:args.parentNotebookId}]
  const plan=planNotebookChanges(books,changes)
  // A private descendant's name/path can be exposed by moving its parent.
  const affected=[...books.keys()].filter(id=>path(books,id)!==path(plan.final,id))
  const targets=changes.flatMap(c=>c.parentNotebookId?[c.notebookId,c.parentNotebookId]:[c.notebookId])
  await this.guard(books,[...targets,...affected],signal)
  for(const id of [...targets,...affected])for(const ancestor of ancestors(books,id))this.ui.read?.(ancestor.id)
  if(!plan.steps.length)return {changed:false}
  if(!await this.ui.authorize(JSON.stringify({operation:name,changes:plan.preview,atomic:false}),true))throw new Error('permissionDenied')
  signal.throwIfAborted();await this.ui.beforeWrite();signal.throwIfAborted()
  if(fingerprint(books)!==fingerprint(await this.snapshot(signal)))throw new Error('aiNoteChanged')
  const completed:Step[]=[]
  for(const step of plan.steps){
   try{
    signal.throwIfAborted()
    await this.request(step.operation==='move'?'/notebook/moveNotebook':'/notebook/updateNotebookTitle',
     step.operation==='move'?{notebookId:step.id,parentNotebookId:step.value}:{notebookId:step.id,title:step.value},{signal})
    completed.push(step)
   }catch(error){this.blocked=true;await this.refresh();return {changed:completed.length>0,completed,unconfirmed:step,remaining:plan.steps.slice(completed.length+1),error:String(error),stop:true}}
  }
  await this.refresh();return {changed:true,completed}
 }
 private async refresh(){try{await this.ui.changed('')}catch{/* The caller can reload bootstrap; never repeat a successful mutation. */}}
}
