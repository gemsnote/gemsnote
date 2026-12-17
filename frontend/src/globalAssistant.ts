import {computed,ref,shallowRef} from 'vue'
import type {AIRequest} from './ai'
import type {Params} from './api'
import type {NoteDocument} from './aiHarness'
import {request} from './api'

export type AssistantContext={openingNote?:boolean;id?:string;title?:string;notebookId?:string;selectedNotebookId?:string;selectedNotebookTitle?:string;privateNotebook?:boolean;markdown?:boolean;private?:boolean;writable?:boolean}
type Workspace={prepare:()=>Promise<unknown>;changed:(id:string)=>Promise<void>;save:(payload:Params,signal:AbortSignal,request:AIRequest)=>Promise<NoteDocument>}
export const assistantBoot=shallowRef<any>(null)
export const assistantContext=ref<AssistantContext>({})
export const assistantOpen=ref(false)
export const assistantAccount=computed(()=>assistantBoot.value?.User?.UserId?`${assistantBoot.value.Host||''}:${assistantBoot.value.User.UserId}`:'')
export const assistantAvailable=computed(()=>!!assistantAccount.value&&!!(assistantBoot.value?.AI?.Configured||assistantBoot.value?.Desktop&&assistantBoot.value?.AI?.ProbeSupported))
let workspace:Workspace|undefined

export function setAssistantAccount(boot:any){
 const key=boot?.User?.UserId?`${boot.Host||''}:${boot.User.UserId}`:''
 if(key!==assistantAccount.value){assistantOpen.value=false;assistantContext.value={};workspace=undefined}
 assistantBoot.value=boot?.User?boot:null
}
export function attachAssistantWorkspace(value:Workspace){workspace=value;return()=>{if(workspace===value)workspace=undefined}}
export function prepareAssistant(){return workspace?.prepare()||Promise.resolve()}
export async function assistantChanged(id:string){
 if(workspace)return workspace.changed(id)
 const account=assistantAccount.value,boot=await request('/web/bootstrap')
 if(account!==assistantAccount.value)return
 setAssistantAccount(boot)
 const books:any[]=[]
 function visit(items:any[]){for(const book of items||[]){books.push(book);visit(book.Subs)}}
 visit(boot.Notebooks)
 if(assistantContext.value.selectedNotebookId){const book=books.find(book=>book.NotebookId===assistantContext.value.selectedNotebookId);assistantContext.value.selectedNotebookTitle=book?.Title||''}
 if(id&&id===assistantContext.value.id){
  try{const doc=await request('/web/document',{noteId:id});if(account===assistantAccount.value)Object.assign(assistantContext.value,{title:doc.Note.Title,notebookId:doc.Note.NotebookId,private:!!doc.AIPrivate,writable:doc.Writable!==false})}
  catch{if(account===assistantAccount.value)assistantContext.value={}}
 }
}
export function saveAssistant(payload:Params,signal:AbortSignal,request:AIRequest):Promise<NoteDocument>{
 if(workspace)return workspace.save(payload,signal,request)
 return request('/web/save',assistantBoot.value?.Desktop?{...payload,expectedLocalUsn:payload.usn}:payload,{signal})
}
