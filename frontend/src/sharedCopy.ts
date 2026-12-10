import {objectId,type Params} from './api'
import {chooseSharedCopy} from './dialogs'
import {t} from './i18n'
import {errorCode} from './errors'
type API=(path:string,params:Params,options?:{signal?:AbortSignal})=>Promise<any>
export type NotebookCopyOperation={id?:string;params?:Params;copied?:number;total?:number;cancelRequested?:boolean;cancelled?:boolean;controller?:AbortController;cancelPromise?:Promise<any>}
const pause=(ms:number)=>new Promise(resolve=>setTimeout(resolve,ms))
const retryable=(error:unknown)=>['networkUnavailable','requestTimeout','saveFailed','notebookCopyBusy'].includes(errorCode(error))||/\((502|503|504)\)/.test(String(error))
function progress(operation:NotebookCopyOperation,result:any,pendingCancel=false){
 if(pendingCancel&&result.Cancelled!==true&&!result.Complete&&Number.isInteger(result.CopiedNotes)&&result.CopiedNotes<(operation.copied??0))return
 if(result.CopyId!==operation.id||typeof result.Complete!=='boolean'||!Number.isInteger(result.CopiedNotes)||!Number.isInteger(result.TotalNotes)||result.CopiedNotes<(operation.copied??0)||result.CopiedNotes>result.TotalNotes||result.Complete&&result.CopiedNotes!==result.TotalNotes)throw Error('notebookCopyIncomplete')
 operation.copied=result.CopiedNotes;operation.total=result.TotalNotes
 if(result.Cancelled===true){operation.cancelled=true;operation.cancelRequested=true}
}
export async function cancelNotebookCopy(api:API,operation:NotebookCopyOperation){
 operation.cancelRequested=true;operation.controller?.abort()
 if(operation.cancelPromise)return operation.cancelPromise
 if(!operation.id){operation.cancelled=true;return {Cancelled:true,Complete:false}}
 const pending=(async()=>{
  for(;;){
   let result:any
   for(let attempt=0;;attempt++){
    try{result=await api('/notebook/cancelCopy',{copyId:operation.id});break}
    catch(error){if(attempt>=3||!retryable(error))throw new Error('notebookCopyCancelFailed');await pause(500*2**attempt)}
   }
   progress(operation,result,true)
   if(result.Cancelled||result.Complete)return result
   await pause(300)
  }
 })()
 operation.cancelPromise=pending
 try{return await pending}finally{if(operation.cancelPromise===pending)operation.cancelPromise=undefined}
}
export async function copyNotebookBatches(api:API,operation:NotebookCopyOperation,onProgress?:(copied:number,total:number)=>void){
 for(;;){
  if(operation.cancelRequested)return cancelNotebookCopy(api,operation)
  let result:any
  for(let attempt=0;;attempt++){
   if(operation.cancelRequested)return cancelNotebookCopy(api,operation)
   const controller=new AbortController();operation.controller=controller
   try{result=await api('/notebook/copyShared',operation.params!,{signal:controller.signal});break}
   catch(error){
    if(operation.cancelRequested)return cancelNotebookCopy(api,operation)
    if(attempt>=3||!retryable(error))throw error
    await pause(500*2**attempt)
   }finally{if(operation.controller===controller)operation.controller=undefined}
  }
  if(operation.cancelRequested)return cancelNotebookCopy(api,operation)
  progress(operation,result)
  onProgress?.(result.CopiedNotes,result.TotalNotes)
  if(result.Complete||result.Cancelled)return result
 }
}
export async function copyReceived(api:API,kind:'note'|'notebook',ownerId:string,sourceId:string,params:Params,options?:{operation:NotebookCopyOperation;onProgress?:(copied:number,total:number)=>void}){
 if(kind==='notebook'&&options?.operation.cancelled){
  const operation=options.operation
  if(operation.id){const result=await api('/notebook/resumeCopy',{copyId:operation.id});if(result.Complete)return result;if(result.RestartRequired){operation.id=undefined;operation.params=undefined;operation.copied=0;operation.total=undefined}}
  operation.cancelRequested=false;operation.cancelled=false
 }
 if(kind==='notebook'&&options?.operation.params)return copyNotebookBatches(api,options.operation,options.onProgress)
 const result=await api('/share/copyTargets',{ownerId,sourceId,kind})
 if(kind==='notebook'&&options?.operation.cancelRequested)return cancelNotebookCopy(api,options.operation)
 const targets=result.Targets||[]
 let policy:Params={}
 if(targets.length){
  const choice=await chooseSharedCopy(t('此共享内容已有副本。请选择复制新副本，或更新旧副本。'),targets)
  if(!choice)return null
  if(choice==='new')policy={copyMode:'new'}
  else {const target=targets.find((item:any)=>item.id===choice);if(!target)return null;policy={copyMode:'update',targetId:target.id,usn:target.usn}}
 }
 if(kind==='notebook'&&options?.operation.cancelRequested)return cancelNotebookCopy(api,options.operation)
 if(kind==='note')return api('/note/copySharedNote',{...params,...policy})
 const operation=options?.operation??{}
 operation.id=objectId();operation.params={...params,...policy,copyId:operation.id,batchSize:100}
 return copyNotebookBatches(api,operation,options?.onProgress)
}
