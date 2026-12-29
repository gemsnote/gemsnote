import {language} from './i18n'
import {ApiError} from './errors'
import {request as apiRequest,objectId} from './api'

export type AIRequest=typeof apiRequest
function browserToken(){try{return sessionStorage.getItem('gemsnote:api2-token')||''}catch{return ''}}

// Each mounted assistant/settings view owns a fixed authentication context.
// Cleanup cancellation uses the original credential even after logout. Other
// late actions/results are refused instead of borrowing the next account.
export function captureAIClient(){
 const token=browserToken(),lifecycle=new AbortController();let closed=false
 const current=()=>!closed&&browserToken()===token
 const request:AIRequest=async(path,params,options)=>{
  if(!current())throw new ApiError('NOTLOGIN')
  const pending=new AbortController(),abort=()=>pending.abort()
  lifecycle.signal.addEventListener('abort',abort,{once:true});options?.signal?.addEventListener('abort',abort,{once:true})
  if(lifecycle.signal.aborted||options?.signal?.aborted)pending.abort()
  try{
   const method=path==='/mcp/calls'?'StartMCPCall':path==='/ai/client-sessions'&&(options?.method??'POST')==='POST'?'StartAIClientSessionSave':undefined
   const native=method&&params?nativeAIProxy(params,()=>{},pending.signal,method):undefined
   const result=native?await native:await apiRequest(path,params,{...options,authToken:token,signal:pending.signal})
   if(!current())throw new ApiError('NOTLOGIN')
   return result
  }
  catch(error){if(current()&&error instanceof ApiError&&error.code==='NOTLOGIN'){try{sessionStorage.removeItem('gemsnote:api2-token')}catch{};window.dispatchEvent(new Event('session-expired'))}throw error}
  finally{lifecycle.signal.removeEventListener('abort',abort);options?.signal?.removeEventListener('abort',abort)}
 }
 return {request,async proxy(params:import('./api').Params,onText:(text:string)=>void,signal:AbortSignal,onRestart?:()=>void){
  if(!current())throw new ApiError('NOTLOGIN')
  const pending=new AbortController(),abort=()=>pending.abort()
  lifecycle.signal.addEventListener('abort',abort,{once:true});signal.addEventListener('abort',abort,{once:true})
  if(lifecycle.signal.aborted||signal.aborted)abort()
  try{
   const native=nativeAIProxy(params,text=>{if(!current())throw new ApiError('NOTLOGIN');onText(text)},pending.signal,'StartAIProxy',onRestart)
   if(native){const result=await native;if(!current())throw new ApiError('NOTLOGIN');return {Result:result}}
   const response=await fetch('/api2/ai/proxy',{method:'POST',headers:{'Content-Type':'application/json',Accept:'text/event-stream','Accept-Language':language.value,...(token?{Authorization:`Bearer ${token}`}:{})},body:JSON.stringify(params),signal:pending.signal,credentials:'same-origin'}).catch((error:unknown)=>{if(error instanceof Error&&error.name==='AbortError')throw error;throw new ApiError('networkUnavailable')})
   if(!response.ok){const data=await response.json().catch(()=>null);throw new ApiError(data?.Msg||'aiProviderUnavailable')}
   if(!response.body)throw new ApiError('aiEventsUnavailable')
   let result:any
   await readAIEvents(response.body,event=>{
    if(!current())throw new ApiError('NOTLOGIN')
    if(event.type==='delta')onText(String(event.data.text||''))
    if(event.type==='restart')onRestart?.()
    if(event.type==='error')throw new ApiError(event.data.code||'aiProviderUnavailable')
    if(event.type==='result')result=event.data
   },pending.signal).catch((error:unknown)=>{if(error instanceof ApiError||(error instanceof Error&&error.name==='AbortError'))throw error;throw new ApiError('aiEventsUnavailable')})
   pending.signal.throwIfAborted()
   if(!result)throw new ApiError('aiEventsUnavailable')
   return {Result:result}
  }finally{lifecycle.signal.removeEventListener('abort',abort);signal.removeEventListener('abort',abort)}
 },close(){closed=true;lifecycle.abort()},async cancel(id:string){
  if(!/^[a-f\d]{24}$/i.test(id))throw new ApiError('aiInvalidTask')
  const timeout=new AbortController(),timer=setTimeout(()=>timeout.abort(),3000)
  try{await apiRequest(`/ai/runs/${id}/cancel`,{},{authToken:token,signal:timeout.signal})}finally{clearTimeout(timer)}
 },async subscribe(id:string,cursor:string,onEvent:(event:AIEvent)=>void,signal:AbortSignal){
  if(!current())throw new ApiError('NOTLOGIN')
  return subscribeAIRun(id,cursor,event=>{if(!current())throw new ApiError('NOTLOGIN');onEvent(event)},signal,token)
 }}
}

export type AITransfer={operation:'copy'|'move';source:{noteId:string;notebookId:string;title:string;tags:string[];usn:number;markdown:boolean;contentDigest:string};sourceNotebook:{id:string;title:string}|null;targetNotebook:{id:string;title:string;usn:number};resultNoteId:string;attachments:{id:string;resultId:string;title:string;size:number;type:string}[];totalBytes:number;access:{before:{userId:string;username:string}[];after:{userId:string;username:string}[];digest:string}}
export type AIRichTextChange={operation:'replaceText'|'appendBlock';nodeId:string;kind?:string;before:string;after:string}
export type AIProposal={title:string;content:string;tags:string[];transfer?:AITransfer;richTextChanges?:AIRichTextChange[]}
export type AISelection={usn:number;contentDigest:string;start:number;end:number;mode:'reference'|'replace'}
export type AIScope={notebookIds:string[];sharedNoteIds?:string[];includeContent:boolean;allowTransfers?:boolean;selection?:AISelection}
export function aiScopeKey(scope?:Partial<AIScope>){const ids=[...new Set(scope?.notebookIds||[])].sort(),shared=[...new Set(scope?.sharedNoteIds||[])].sort(),s=scope?.selection;return JSON.stringify({notebookIds:ids,sharedNoteIds:shared,includeContent:!!(ids.length+shared.length)&&!!scope?.includeContent,allowTransfers:!!ids.length&&!!scope?.allowTransfers,...(s?{selection:{usn:s.usn,contentDigest:s.contentDigest,start:s.start,end:s.end,mode:s.mode}}:{})})}

// Textareas normalize CRLF/CR to LF and report UTF-16 positions. The server
// contract counts code points in the exact original source; never split an emoji.
export function aiSourceRange(source:string,start:number,end:number):{start:number;end:number}{
 const points=Array.from(source),boundaries=new Map<number,number>([[0,0]])
 let display=0
 for(let i=0;i<points.length;){const point=points[i++];if(point==='\r'&&points[i]==='\n')i++;display+=point.length;boundaries.set(display,i)}
 const a=boundaries.get(start),b=boundaries.get(end)
 if(a===undefined||b===undefined||a>=b||b-a>8000)throw new ApiError('aiInvalidTask')
 return {start:a,end:b}
}
export type AIRun={id:string;sessionId:string;noteId:string;status:string;error:string;message:string;answer:string;snapshot:AIProposal&{usn:number;markdown:boolean;notebookId?:string};proposal:AIProposal|null;proposalDigest:string;proposalStatus:string;resultUsn:number;resultNoteId?:string;scope?:AIScope}
export type AIEvent={id:string;type:string;data:any}

// Parse SSE frames incrementally: neither a UTF-8 code point nor a frame is
// guaranteed to align with a fetch reader chunk.
export async function readAIEvents(body:ReadableStream<Uint8Array>,onEvent:(event:AIEvent)=>void,signal:AbortSignal){
 const reader=body.getReader(),decoder=new TextDecoder();let buffer=''
 const abort=()=>{void reader.cancel().catch(()=>{})};signal.addEventListener('abort',abort,{once:true})
 try{while(!signal.aborted){const {value,done}=await reader.read();buffer+=decoder.decode(value,{stream:!done});buffer=buffer.replace(/\r\n/g,'\n');if(buffer.length>4*1024*1024)throw new ApiError('aiEventsUnavailable')
  let boundary:number
  while((boundary=buffer.indexOf('\n\n'))>=0){const frame=buffer.slice(0,boundary);buffer=buffer.slice(boundary+2);let type='message',id='';const data:string[]=[]
   for(const line of frame.split('\n')){if(line.startsWith('event:'))type=line.slice(6).trim();else if(line.startsWith('id:'))id=line.slice(3).trim();else if(line.startsWith('data:'))data.push(line.slice(5).trimStart())}
   if(data.length){let parsed:any;try{parsed=JSON.parse(data.join('\n'))}catch{throw new ApiError('aiEventsUnavailable')};onEvent({id,type,data:parsed})}
  }
  if(done)return
 }}finally{signal.removeEventListener('abort',abort);await reader.cancel().catch(()=>{});reader.releaseLock()}
}

function nativeAIProxy(params:import('./api').Params,onText:(text:string)=>void,signal:AbortSignal,method:'StartAIProxy'|'StartMCPCall'|'StartAIClientSessionSave',onRestart?:()=>void):Promise<any>|undefined{
 const native=typeof window==='undefined'?undefined:(window as any).go?.main?.App
 const runtime=typeof window==='undefined'?undefined:(window as any).runtime
 if(typeof native?.[method]!=='function'||typeof native?.CancelAIStream!=='function'||typeof runtime?.EventsOn!=='function')return
 return new Promise((resolve,reject)=>{
  if(signal.aborted){reject(new DOMException('Aborted','AbortError'));return}
  const streamID=objectId();let finished=false,result:any,unsubscribe:(()=>void)|undefined
  const finish=(error?:unknown)=>{if(finished)return;finished=true;signal.removeEventListener('abort',abort);try{unsubscribe?.()}catch{};Promise.resolve().then(()=>native.CancelAIStream(streamID)).catch(()=>{});error?reject(error):result?resolve(result):reject(new ApiError('aiEventsUnavailable'))}
  const abort=()=>finish(new DOMException('Aborted','AbortError'))
  unsubscribe=runtime.EventsOn(`gemsnote-ai-stream:${streamID}`,(event:AIEvent)=>{
   if(finished||signal.aborted)return
   try{
    if(event.type==='delta')onText(String(event.data.text||''))
    if(event.type==='restart')onRestart?.()
    if(event.type==='result')result=event.data
    if(event.type==='error')finish(new ApiError(event.data?.code||'aiProviderUnavailable'))
    if(event.type==='transportEnd')finish()
   }catch(error){finish(error)}
  })
  signal.addEventListener('abort',abort,{once:true})
  if(signal.aborted){abort();return}
  Promise.resolve().then(()=>finished?undefined:native[method](JSON.stringify(params),streamID)).then(response=>{if(response?.Ok===false)finish(new ApiError(response.Msg||'aiUnavailable'))},()=>finish(new ApiError('aiUnavailable')))
 })
}

function nativeAIStream(id:string,cursor:string,onEvent:(event:AIEvent)=>void,signal:AbortSignal):Promise<void>|undefined{
 const native=typeof window==='undefined'?undefined:(window as any).go?.main?.App
 const runtime=typeof window==='undefined'?undefined:(window as any).runtime
 if(typeof native?.StartAIStream!=='function'||typeof native?.CancelAIStream!=='function'||typeof runtime?.EventsOn!=='function')return
 return new Promise<void>((resolve,reject)=>{
  if(signal.aborted){reject(new DOMException('Aborted','AbortError'));return}
  const streamID=objectId();let finished=false,unsubscribe:(()=>void)|undefined
  const finish=(error?:unknown)=>{if(finished)return;finished=true;signal.removeEventListener('abort',abort);try{unsubscribe?.()}catch{};Promise.resolve().then(()=>native.CancelAIStream(streamID)).catch(()=>{});error?reject(error):resolve()}
  const abort=()=>finish(new DOMException('Aborted','AbortError'))
  unsubscribe=runtime.EventsOn(`gemsnote-ai-stream:${streamID}`,(event:AIEvent)=>{
   if(finished||signal.aborted)return
   try{
    if(event.type==='transportEnd'){finish();return}
    onEvent(event)
    if(event.type==='end')finish()
    else if(event.type==='error')finish(new ApiError(event.data?.code||'aiEventsUnavailable'))
   }catch(error){finish(error)}
  })
  signal.addEventListener('abort',abort,{once:true})
  if(signal.aborted){abort();return}
  Promise.resolve().then(()=>finished?undefined:native.StartAIStream(id,cursor,streamID)).then(result=>{if(result?.Ok===false)finish(new ApiError(result.Msg||'aiEventsUnavailable'))},()=>finish(new ApiError('aiEventsUnavailable')))
 })
}

export async function subscribeAIRun(id:string,cursor:string,onEvent:(event:AIEvent)=>void,signal:AbortSignal,authToken?:string){
 if(!/^[a-f\d]{24}$/i.test(id)||!/^\d{1,20}-\d{1,20}$/.test(cursor))throw new ApiError('aiInvalidTask')
 const native=nativeAIStream(id,cursor,onEvent,signal);if(native)return native
 const token=authToken??browserToken()
 const response=await fetch(`/api2/ai/runs/${id}/events?cursor=${encodeURIComponent(cursor)}`,{headers:{Accept:'text/event-stream','Accept-Language':language.value,...(token?{Authorization:`Bearer ${token}`}:{})},signal,credentials:'same-origin'})
 if(!response.ok){const data=await response.json().catch(()=>null);throw new ApiError(data?.Msg||'aiEventsUnavailable')}
 if(!response.body)throw new ApiError('aiEventsUnavailable')
 await readAIEvents(response.body,onEvent,signal)
}
