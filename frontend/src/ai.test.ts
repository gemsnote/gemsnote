import {afterEach,describe,expect,it,vi} from 'vitest'
import {readAIEvents,aiScopeKey,captureAIClient,aiSourceRange,subscribeAIRun} from './ai'

afterEach(()=>vi.unstubAllGlobals())

describe('client harness proxy stream',()=>{
 it('uses native Wails proxy events for Desktop without a custom-scheme fetch',async()=>{
  vi.stubGlobal('sessionStorage',{getItem:()=>''})
  let listener:(event:any)=>void=()=>{}
  const cancel=vi.fn(),fetch=vi.fn(),start=vi.fn(async(payload:string,id:string)=>{
   expect(JSON.parse(payload)).toEqual({profileId:'profile'});expect(id).toMatch(/^[a-f\d]{24}$/)
   listener({type:'delta',data:{text:'partial'}})
   listener({type:'restart',data:{}})
   listener({type:'result',data:{message:{role:'assistant',content:'done'}}})
   listener({type:'transportEnd',data:{}})
   return {Ok:true}
  })
  vi.stubGlobal('fetch',fetch)
  vi.stubGlobal('window',{go:{main:{App:{StartAIProxy:start,CancelAIStream:cancel}}},runtime:{EventsOn:(_name:string,fn:(event:any)=>void)=>{listener=fn;return vi.fn()}}})
  const client=captureAIClient(),parts:string[]=[]
  const restart=vi.fn(()=>{parts.length=0})
  const result=await client.proxy({profileId:'profile'},text=>parts.push(text),new AbortController().signal,restart)
  expect(restart).toHaveBeenCalledOnce();expect(parts).toEqual([]);expect(result.Result.message.content).toBe('done');expect(fetch).not.toHaveBeenCalled()
  expect(start).toHaveBeenCalledOnce();client.close()
 })
 it('uses the cancellable native MCP channel without custom-scheme fetch',async()=>{
  vi.stubGlobal('sessionStorage',{getItem:()=>''});let listener:(event:any)=>void=()=>{};
  const cancel=vi.fn(),fetch=vi.fn(),start=vi.fn(async(raw:string)=>{
   expect(JSON.parse(raw).tool).toBe('fixture');listener({type:'result',data:{Ok:true,Call:{status:'completed',result:{text:'native MCP'}}}});listener({type:'transportEnd',data:{}});return {Ok:true};
  });
  vi.stubGlobal('fetch',fetch);vi.stubGlobal('window',{go:{main:{App:{StartMCPCall:start,CancelAIStream:cancel}}},runtime:{EventsOn:(_name:string,fn:(event:any)=>void)=>{listener=fn;return vi.fn()}}});
  const client=captureAIClient();const result=await client.request('/mcp/calls',{tool:'fixture'});expect(result.Call.result.text).toBe('native MCP');expect(fetch).not.toHaveBeenCalled();client.close();
 });
 it('uses native Desktop transport for a large AI history save',async()=>{
  vi.stubGlobal('sessionStorage',{getItem:()=>''})
  const snapshot={messages:[{role:'assistant',text:'长篇历史😀'.repeat(20000)}]}
  let listener:(event:any)=>void=()=>{}
  const fetch=vi.fn(),start=vi.fn(async(payload:string)=>{
   expect(JSON.parse(payload).snapshot).toEqual(snapshot)
   listener({type:'result',data:{Ok:true}});listener({type:'transportEnd',data:{}})
   return {Ok:true}
  })
  vi.stubGlobal('fetch',fetch)
  vi.stubGlobal('window',{go:{main:{App:{StartAIClientSessionSave:start,CancelAIStream:vi.fn()}}},runtime:{EventsOn:(_name:string,fn:(event:any)=>void)=>{listener=fn;return vi.fn()}}})
  const client=captureAIClient()
  await expect(client.request('/ai/client-sessions',{snapshot},{method:'POST'})).resolves.toEqual({Ok:true})
  expect(start).toHaveBeenCalledOnce()
  expect(fetch).not.toHaveBeenCalled()
  client.close()
 })
 it('cancels a native Desktop proxy when its assistant closes',async()=>{
  vi.stubGlobal('sessionStorage',{getItem:()=>''})
  const cancel=vi.fn(),started=vi.fn(async()=>({Ok:true}))
  vi.stubGlobal('window',{go:{main:{App:{StartAIProxy:started,CancelAIStream:cancel}}},runtime:{EventsOn:()=>vi.fn()}})
  const client=captureAIClient(),pending=client.proxy({},()=>{},new AbortController().signal)
  await vi.waitFor(()=>expect(started).toHaveBeenCalledOnce());client.close()
  await expect(pending).rejects.toMatchObject({name:'AbortError'});expect(cancel).toHaveBeenCalled()
 })
 it('localizes a connection lost while reading the provider stream',async()=>{
  vi.stubGlobal('sessionStorage',{getItem:()=> ''})
  const body=new ReadableStream<Uint8Array>({start(controller){controller.error(new TypeError('private browser network message'))}})
  vi.stubGlobal('fetch',vi.fn().mockResolvedValue(new Response(body)))
  const client=captureAIClient()
  await expect(client.proxy({},()=>{},new AbortController().signal)).rejects.toMatchObject({code:'aiEventsUnavailable'})
  client.close()
 })
 it('reads text and the final neutral result through the captured account',async()=>{
  vi.stubGlobal('sessionStorage',{getItem:()=> 'proxy-token'})
  const fetch=vi.fn().mockResolvedValue(new Response('event: delta\ndata: {"text":"partial"}\n\nevent: result\ndata: {"message":{"role":"assistant","content":"partial"}}\n\n',{headers:{'Content-Type':'text/event-stream'}}))
  vi.stubGlobal('fetch',fetch)
  const client=captureAIClient(),text:string[]=[]
  const result=await client.proxy({profileId:'profile'},part=>text.push(part),new AbortController().signal)
  expect(text).toEqual(['partial']);expect(result.Result.message.content).toBe('partial')
  expect(fetch.mock.calls[0][0]).toBe('/api2/ai/proxy');expect(fetch.mock.calls[0][1].headers.Authorization).toBe('Bearer proxy-token')
  client.close()
 })
 it('refuses incomplete streams without replaying a request',async()=>{
  vi.stubGlobal('sessionStorage',{getItem:()=> ''})
  const fetch=vi.fn().mockResolvedValue(new Response('event: delta\ndata: {"text":"incomplete"}\n\n'))
  vi.stubGlobal('fetch',fetch)
  const client=captureAIClient()
  await expect(client.proxy({},()=>{},new AbortController().signal)).rejects.toThrow()
  expect(fetch).toHaveBeenCalledOnce();client.close()
 })
 it('clears abandoned partial text before accepting a recovered result',async()=>{
  vi.stubGlobal('sessionStorage',{getItem:()=>''})
  const fetch=vi.fn().mockResolvedValue(new Response(
   'event: delta\ndata: {"text":"abandoned"}\n\n'+
   'event: restart\ndata: {}\n\n'+
   'event: result\ndata: {"message":{"role":"assistant","content":"complete"}}\n\n'
  ))
  vi.stubGlobal('fetch',fetch)
  const client=captureAIClient()
  let text=''
  const restart=vi.fn(()=>{text=''})
  const result=await client.proxy({},part=>{text+=part},new AbortController().signal,restart)
  expect(restart).toHaveBeenCalledOnce()
  expect(text).toBe('')
  expect(result.Result.message.content).toBe('complete')
  expect(fetch).toHaveBeenCalledOnce()
  client.close()
 })
})

describe('AI browser account binding',()=>{
 it('discards old results and cancels using the original token after an account switch',async()=>{
  let token='old-account-token',complete:(value:any)=>void=()=>{}
  const storage={getItem:()=>token,removeItem:vi.fn(),setItem:vi.fn()},dispatch=vi.fn()
  vi.stubGlobal('sessionStorage',storage);vi.stubGlobal('window',{dispatchEvent:dispatch})
  const fetch=vi.fn().mockImplementationOnce(()=>new Promise(resolve=>{complete=resolve})).mockResolvedValue({ok:false,status:401,json:async()=>({Ok:false,Msg:'NOTLOGIN'})})
  vi.stubGlobal('fetch',fetch)
  const client=captureAIClient(),pending=client.request('/ai/profiles')
  token='next-account-token';complete({ok:true,json:async()=>({Ok:true,Profiles:[{label:'Old private profile'}]})})
  await expect(pending).rejects.toMatchObject({code:'NOTLOGIN'})
  expect(fetch.mock.calls[0][1].headers.Authorization).toBe('Bearer old-account-token')
  client.close()
  await expect(client.cancel('507f1f77bcf86cd799439011')).rejects.toMatchObject({code:'NOTLOGIN'})
  expect(fetch.mock.calls[1][1].headers.Authorization).toBe('Bearer old-account-token')
  await expect(client.request('/ai/profiles',{label:'Wrong account key'})).rejects.toMatchObject({code:'NOTLOGIN'})
  expect(fetch).toHaveBeenCalledTimes(2);expect(storage.removeItem).not.toHaveBeenCalled();expect(dispatch).not.toHaveBeenCalled();client.close()
 })
 it('aborts pending requests when its view closes',async()=>{
  vi.stubGlobal('sessionStorage',{getItem:()=>''})
  const fetch=vi.fn().mockImplementation((_path,options)=>new Promise((_resolve,reject)=>options.signal.addEventListener('abort',()=>reject(new DOMException('Aborted','AbortError')),{once:true})))
  vi.stubGlobal('fetch',fetch)
  const client=captureAIClient(),pending=client.request('/ai/profiles')
  client.close();await expect(pending).rejects.toMatchObject({name:'AbortError'})
  await expect(client.request('/ai/profiles')).rejects.toMatchObject({code:'NOTLOGIN'})
  expect(fetch).toHaveBeenCalledTimes(1)
 })
 it('does not render late stream events under the next account',async()=>{
  let token='old-token',push!:ReadableStreamDefaultController<Uint8Array>,cancelled=false
  vi.stubGlobal('sessionStorage',{getItem:()=>token})
  const body=new ReadableStream<Uint8Array>({start(c){push=c},cancel(){cancelled=true}}),onEvent=vi.fn()
  const fetch=vi.fn().mockResolvedValue({ok:true,body});vi.stubGlobal('fetch',fetch)
  const client=captureAIClient(),pending=client.subscribe('507f1f77bcf86cd799439011','0-0',onEvent,new AbortController().signal)
  token='new-token';push.enqueue(new TextEncoder().encode('event: delta\ndata: {"text":"old private answer"}\n\n'))
  await expect(pending).rejects.toMatchObject({code:'NOTLOGIN'})
  expect(fetch.mock.calls[0][1].headers.Authorization).toBe('Bearer old-token');expect(onEvent).not.toHaveBeenCalled();expect(cancelled).toBe(true);client.close()
 })
 it('ignores late authentication failures even when the local bridge uses no browser token',async()=>{
  let complete:(value:any)=>void=()=>{}
  const storage={getItem:()=>'',removeItem:vi.fn()},dispatch=vi.fn()
  vi.stubGlobal('sessionStorage',storage);vi.stubGlobal('window',{dispatchEvent:dispatch})
  vi.stubGlobal('fetch',vi.fn().mockImplementation(()=>new Promise(resolve=>{complete=resolve})))
  const client=captureAIClient(),pending=client.request('/ai/profiles');client.close()
  complete({ok:false,status:401,json:async()=>({Ok:false,Msg:'NOTLOGIN'})})
  await expect(pending).rejects.toMatchObject({name:'AbortError'})
  expect(storage.removeItem).not.toHaveBeenCalled();expect(dispatch).not.toHaveBeenCalled()
 })
})

describe('AI event stream',()=>{
 it('maps textarea UTF-16 and normalized newlines to exact source code points',()=>{
  expect(aiSourceRange('私密\r\n😀珠玑\r尾',3,7)).toEqual({start:4,end:7})
  expect(()=>aiSourceRange('a😀b',2,3)).toThrow()
  expect(()=>aiSourceRange('a😀b',1,2)).toThrow()
  expect(()=>aiSourceRange('abc',1,1)).toThrow()
  expect(()=>aiSourceRange('字'.repeat(8001),0,8001)).toThrow()
  const selection={usn:3,contentDigest:'a'.repeat(64),start:1,end:3,mode:'reference' as const}
  expect(aiScopeKey({selection})).not.toBe(aiScopeKey())
  expect(aiScopeKey({selection})).not.toBe(aiScopeKey({selection:{...selection,mode:'replace'}}))
 })
 it('separates authorization scopes and defaults to only the current note',()=>{
  expect(aiScopeKey()).toBe(aiScopeKey({notebookIds:[],includeContent:true}))
  expect(aiScopeKey({notebookIds:['b','a','b'],includeContent:true})).toBe(aiScopeKey({notebookIds:['a','b'],includeContent:true}))
  expect(aiScopeKey({notebookIds:['a'],includeContent:true})).not.toBe(aiScopeKey({notebookIds:['a'],includeContent:false}))
  expect(aiScopeKey({notebookIds:['a'],includeContent:false,allowTransfers:true})).not.toBe(aiScopeKey({notebookIds:['a'],includeContent:false}))
  expect(aiScopeKey({notebookIds:[],includeContent:false,allowTransfers:true})).toBe(aiScopeKey())
  expect(aiScopeKey({sharedNoteIds:['b','a','b'],includeContent:true})).toBe(aiScopeKey({sharedNoteIds:['a','b'],includeContent:true}))
  expect(aiScopeKey({sharedNoteIds:['a'],includeContent:true})).not.toBe(aiScopeKey({sharedNoteIds:['a'],includeContent:false}))
  expect(aiScopeKey({notebookIds:['a']})).not.toBe(aiScopeKey({sharedNoteIds:['a']}))
 })
 it('handles frames and multibyte text split across every byte',async()=>{
  const raw=new TextEncoder().encode('id: 1-0\r\nevent: delta\r\ndata: {"text":"珠玑"}\r\n\r\nevent: end\r\ndata: {"status":"completed"}\r\n\r\n')
  const body=new ReadableStream<Uint8Array>({start(c){for(const byte of raw)c.enqueue(new Uint8Array([byte]));c.close()}})
  const events:any[]=[];await readAIEvents(body,event=>events.push(event),new AbortController().signal)
  expect(events).toEqual([{id:'1-0',type:'delta',data:{text:'珠玑'}},{id:'',type:'end',data:{status:'completed'}}])
 })
 it('rejects malformed event data and aborts a waiting reader',async()=>{
  const body=new ReadableStream<Uint8Array>({start(c){c.enqueue(new TextEncoder().encode('event: delta\ndata: broken\n\n'));c.close()}})
  await expect(readAIEvents(body,()=>{},new AbortController().signal)).rejects.toThrow()
  let cancelled=false;const waiting=new ReadableStream<Uint8Array>({cancel(){cancelled=true}}),controller=new AbortController()
  const task=readAIEvents(waiting,()=>{},controller.signal);controller.abort();await task;expect(cancelled).toBe(true)
 })
})


describe('native AI event transport',()=>{
 function bridge(){
  const callbacks=new Map<string,(event:any)=>void>(),unsubscribed=vi.fn()
  const start=vi.fn().mockResolvedValue({Ok:true}),cancel=vi.fn().mockResolvedValue(undefined),fetch=vi.fn()
  vi.stubGlobal('window',{go:{main:{App:{StartAIStream:start,CancelAIStream:cancel}}},runtime:{EventsOn:(name:string,callback:(event:any)=>void)=>{callbacks.set(name,callback);return()=>{callbacks.delete(name);unsubscribed()}}}})
  vi.stubGlobal('fetch',fetch)
  return {callbacks,unsubscribed,start,cancel,fetch}
 }
 it('delivers native partial events before end without a buffered custom-scheme fetch',async()=>{
  const b=bridge(),events:any[]=[]
  const done=subscribeAIRun('507f1f77bcf86cd799439011','1-0',event=>events.push(event),new AbortController().signal,'never-pass-this-token-to-an-event')
  await Promise.resolve();expect(b.start).toHaveBeenCalledTimes(1)
  const [id,cursor,streamID]=b.start.mock.calls[0]
  expect(id).toBe('507f1f77bcf86cd799439011');expect(cursor).toBe('1-0');expect(streamID).toMatch(/^[a-f\d]{24}$/)
  const callback=b.callbacks.get(`gemsnote-ai-stream:${streamID}`)!
  callback({id:'2-0',type:'delta',data:{text:'世界😀'}})
  expect(events).toHaveLength(1);expect(events[0].data.text).toBe('世界😀');expect(b.cancel).not.toHaveBeenCalled()
  callback({id:'',type:'end',data:{status:'completed'}});await done;await Promise.resolve()
  expect(b.fetch).not.toHaveBeenCalled();expect(b.cancel).toHaveBeenCalledWith(streamID);expect(b.unsubscribed).toHaveBeenCalledTimes(1)
  callback({type:'delta',data:{text:'late old result'}});expect(events).toHaveLength(2)
 })
 it('cancels a native stream on component/account teardown and drops late callbacks',async()=>{
  const b=bridge(),events:any[]=[],controller=new AbortController()
  const done=subscribeAIRun('507f1f77bcf86cd799439011','0-0',event=>events.push(event),controller.signal)
  await Promise.resolve();const callback=[...b.callbacks.values()][0]
  controller.abort();await expect(done).rejects.toMatchObject({name:'AbortError'});await Promise.resolve()
  callback({type:'delta',data:{text:'private old account'}})
  expect(events).toHaveLength(0);expect(b.cancel).toHaveBeenCalledTimes(1);expect(b.callbacks.size).toBe(0)
 })
 it('redacts binding failures and releases the listener',async()=>{
  const b=bridge();b.start.mockRejectedValue(new Error('raw private token'))
  const done=subscribeAIRun('507f1f77bcf86cd799439011','0-0',()=>{},new AbortController().signal)
  await expect(done).rejects.toMatchObject({code:'aiEventsUnavailable'})
  expect(b.unsubscribed).toHaveBeenCalledTimes(1);expect(b.fetch).not.toHaveBeenCalled()
 })
})
