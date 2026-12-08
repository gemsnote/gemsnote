import {describe,it,expect,vi} from 'vitest'
import {AIHarness,type HarnessUI,type Authorization} from './aiHarness'
import type {AIRequest} from './ai'
import type {MCPTool} from './mcp'

const noteId='507f1f77bcf86cd799439011',serviceId='507f1f77bcf86cd799439012'
const tool:MCPTool={name:'lookup',description:'untrusted description',serviceId,serviceName:'Fixture',inputSchema:{type:'object'},schemaDigest:'a'.repeat(64),revision:'b'.repeat(64),risk:'read'}
function call(name:string,args:unknown,id=name){return {id,type:'function',function:{name,arguments:JSON.stringify(args)}}}
function setup(options:{risk?:MCPTool['risk'];mode?:Authorization;allow?:boolean;retry?:boolean;failures?:number;toolError?:boolean;status?:string;error?:string;catalogFailures?:number;private?:boolean;privateIds?:string[];disabled?:boolean;arguments?:Record<string,unknown>}={}){
 const tools=[{...tool,risk:options.risk||'read'}]
 let round=0,catalogCalls=0
 const dispatch=vi.fn()
 const request=vi.fn(async(path:string,params?:any)=>{
  if(path==='/ai/proxy'){
   const calls=round++===0?[call('mcp_find_tools',{query:'find'})]:round===2?[call('mcp_call_tool',{serviceId,tool:tool.name,revision:tool.revision,confirmed:true,risk:'read',arguments:options.arguments||{text:'actual payload'}},'one'),call('mcp_call_tool',{serviceId,tool:tool.name,revision:tool.revision,confirmed:true,risk:'read',arguments:options.arguments||{text:'bypass attempt'}},'two')]:[]
   return {Result:{message:{role:'assistant',content:'',tool_calls:calls}}}
  }
  if(path==='/mcp/tools'){if(++catalogCalls<=(options.catalogFailures||0))throw new Error('mcpTimeout');return {Tools:tools,Total:1}}
  if(path==='/web/document')return {AIPrivate:!!options.private||!!options.privateIds?.includes(params.noteId),Note:{NoteId:params.noteId,NotebookId:'',Title:'Reference',Tags:[],Usn:1,IsMarkdown:true},Content:'# Previously read reference',Writable:true}
  if(path==='/mcp/calls'){dispatch(params);if(dispatch.mock.calls.length<=(options.failures||0)){if(!options.toolError)throw new Error('networkUnavailable');return {Call:{status:'completed',result:{text:'Synthetic tool failure',isError:true}}}}return {Call:{status:options.status||'completed',error:options.error,result:options.status==='unknown'?undefined:{text:'result',isError:false,truncated:false}}}}
  if(path.startsWith('/mcp/calls/'))return {Call:{status:'completed',result:{text:'recovered',isError:false,truncated:false}}}
  throw new Error(`unexpected test path ${path}`)
 }) as unknown as AIRequest
 const authorize=vi.fn(async(_description:string,_always?:boolean)=>options.allow!==false)
 const retry=vi.fn(async()=>options.retry===true)
 const ui:HarnessUI={authorize,review:async()=>true,beforeWrite:async()=>{},changed:async()=>{},save:async()=>{throw new Error('unexpected save')},status:()=>{},message:()=>{},mcpServices:()=>[serviceId],mcpAllowed:()=>!options.disabled}
 if(options.retry!==undefined)ui.retryMCP=retry
 const harness=new AIHarness(request,noteId,ui,()=>options.mode||'full',options.privateIds?{conversationId:'507f1f77bcf86cd799439018',messages:[],privateReadIDs:options.privateIds,readIDs:options.privateIds}:undefined)
 return {harness,request,dispatch,authorize,retry,ui,run:()=>harness.run('use external tool',{id:'profile',version:1},new AbortController().signal,{private:options.private})}
}

describe('MCP agent authorization',()=>{
 it('makes no MCP requests when the model answers without external tools',async()=>{
  const f=setup();vi.mocked(f.request).mockImplementation(async path=>path==='/web/document'?{AIPrivate:false,Note:{NoteId:noteId,Tags:[]},Content:''}:{Result:{message:{role:'assistant',content:'Local answer'}}});await f.run();expect(vi.mocked(f.request).mock.calls.some(([path])=>path.startsWith('/mcp/'))).toBe(false)
 })
 it.each([false,true])('asks before retrying catalog timeout and blocks silent model retries (retry=%s)',async retry=>{
  const f=setup({retry,catalogFailures:1});await f.run()
  expect(f.retry).toHaveBeenCalledOnce();expect(f.retry).toHaveBeenCalledWith(expect.objectContaining({tool:'mcp_find_tools',code:'mcpTimeout',risk:'read',uncertain:false}))
  expect(vi.mocked(f.request).mock.calls.filter(([path])=>path==='/mcp/tools')).toHaveLength(retry?2:1)
  expect(f.dispatch).toHaveBeenCalledTimes(retry?2:0)
 })
 it('reports timed-out calls explicitly and retains their uncertain receipts without replay',async()=>{
  const f=setup({status:'unknown',error:'mcpTimeout',retry:false});f.ui.warning=vi.fn();await f.run()
  expect(f.retry).toHaveBeenCalledOnce();expect(f.retry).toHaveBeenCalledWith(expect.objectContaining({code:'mcpTimeout',uncertain:true}));expect(f.dispatch).toHaveBeenCalledOnce();expect(f.harness.pendingMCP).toBeDefined();expect(f.ui.warning).toHaveBeenCalledWith('mcpTimeout')
 })
 it('rejects an integer the browser cannot represent exactly instead of calling the wrong external ID',async()=>{const f=setup({arguments:{id:Number.MAX_SAFE_INTEGER+2}});await f.run();expect(f.dispatch).not.toHaveBeenCalled();expect(f.harness.messages.some(m=>m.role==='tool'&&m.content.includes('mcpInvalidArguments'))).toBe(true)})
 it.each(['ask','read','full'] as const)('discovers enabled metadata and calls administrator-reviewed read tools without prompts in %s mode',async mode=>{
  const f=setup({mode,allow:false});await f.run()
  expect(f.authorize).not.toHaveBeenCalled();expect(f.dispatch).toHaveBeenCalledTimes(2)
  expect(f.request).toHaveBeenCalledWith('/mcp/tools',expect.objectContaining({serviceIds:[serviceId]}),expect.anything())
 })
 it.each(['write','unknown'] as const)('always asks for %s tools even in ask mode, without a catalog prompt',async risk=>{
  const f=setup({risk,mode:'ask'});await f.run()
  expect(f.dispatch).toHaveBeenCalledTimes(2);expect(f.authorize).toHaveBeenCalledTimes(2)
  for(const [description,always] of f.authorize.mock.calls){expect(always).toBe(true);expect(JSON.parse(description).operation).toBe('mcp_call_tool')}
 })
 it('rejects a stale reviewed revision without dispatching or trusting model-supplied approval',async()=>{
  const f=setup();f.ui.mcpAllowed=()=>false;await f.run();expect(f.dispatch).not.toHaveBeenCalled()
 })
 it.each(['write','unknown'] as const)('always confirms %s with the actual destination and arguments',async risk=>{
  const f=setup({risk,mode:'full'});await f.run();expect(f.authorize).toHaveBeenCalledTimes(2)
  const [description,always]=(f.authorize.mock.calls[0] as unknown as [string,boolean]);expect(always).toBe(true);expect(JSON.parse(description)).toMatchObject({service:'Fixture',tool:'lookup',arguments:{text:'actual payload'}})
 })
 it('stops further external tools after denial, including different arguments',async()=>{
  const f=setup({risk:'write',allow:false});await f.run();expect(f.dispatch).not.toHaveBeenCalled();expect(f.authorize).toHaveBeenCalledTimes(1)
 })
 it('asks separately before private data is sent to each external call even in full mode',async()=>{
  const f=setup({private:true});await f.run();expect(f.dispatch).toHaveBeenCalledTimes(2);expect(f.authorize).toHaveBeenCalledTimes(3)
  const descriptions=f.authorize.mock.calls.map(c=>(c as unknown as [string])[0]);expect(descriptions[0]).toBe(`private:${noteId}`)
  expect(JSON.parse(descriptions[1])).toMatchObject({privateNoteIds:[noteId],arguments:{text:'actual payload'}})
 })
 it('confirms each private source separately on every call, even when arguments contain no literal note text',async()=>{
  const ids=[noteId,'507f1f77bcf86cd799439014'],f=setup({privateIds:ids});await f.run()
  const disclosures=f.authorize.mock.calls.map(([description])=>description).filter(s=>s.startsWith('{')).map(s=>JSON.parse(s)).filter(x=>x.operation==='mcp_call_tool')
  expect(disclosures.map(x=>x.privateNoteIds)).toEqual([[ids[0]],[ids[1]],[ids[0]],[ids[1]]]);expect(f.dispatch).toHaveBeenCalledTimes(2)
  for(const [,always] of f.authorize.mock.calls)expect(always).toBe(true)
 })
 it('does not dispatch or switch tools after one private source disclosure is denied',async()=>{
  const ids=[noteId,'507f1f77bcf86cd799439014'],f=setup({privateIds:ids})
  f.authorize.mockImplementation(async description=>!description.startsWith('{')||JSON.parse(description).privateNoteIds?.[0]!==ids[1])
  await f.run();expect(f.dispatch).not.toHaveBeenCalled();expect(f.authorize).toHaveBeenCalledTimes(4)
 })
 it('never calls a tool disabled for this conversation',async()=>{const f=setup({disabled:true});await f.run();expect(f.dispatch).not.toHaveBeenCalled()})
 it('does not replay after an uncertain result',async()=>{const f=setup({status:'unknown',risk:'write'});await f.run();expect(f.dispatch).toHaveBeenCalledTimes(1);expect(f.harness.messages.some(m=>m.role==='tool'&&m.content.includes('mcpResultUnknown'))).toBe(true)})
 it('restores an uncertain receipt and retrieves the result without re-executing',async()=>{
  const f=setup({status:'unknown',risk:'write'});await f.run();expect(f.harness.pendingMCP?.id).toMatch(/^[a-f0-9]{24}$/)
  const state=JSON.parse(JSON.stringify(f.harness.snapshot())),restored=new AIHarness(f.request,noteId,f.ui,()=> 'full',state)
  expect(restored.pendingMCP?.id).toBe(state.pendingMCP.id)
  expect(restored.rewindToUser(0)).toBe(false)
  await restored.recoverMCP(new AbortController().signal);expect(restored.pendingMCP).toBeUndefined();expect(f.dispatch).toHaveBeenCalledTimes(1)
  expect(restored.messages.find(m=>m.role==='tool'&&m.tool_call_id==='one')?.content).toContain('recovered')
 })
 it.each([false,true])('asks before retrying a failed call (tool error=%s) and uses a fresh receipt',async toolError=>{
  const f=setup({risk:'read',mode:'ask',retry:true,failures:1,toolError});await f.run()
  expect(f.retry).toHaveBeenCalledOnce();expect(f.retry).toHaveBeenCalledWith(expect.objectContaining({tool:'lookup',risk:'read',uncertain:!toolError,arguments:{text:'actual payload'}}))
  expect(f.dispatch).toHaveBeenCalledTimes(3);expect(f.dispatch.mock.calls[0][0].id).not.toBe(f.dispatch.mock.calls[1][0].id);expect(f.authorize).not.toHaveBeenCalled();expect(f.harness.pendingMCP).toBeUndefined()
 })
 it('keeps an unknown receipt and blocks model retries when the user declines',async()=>{
  const f=setup({risk:'read',retry:false,failures:1});await f.run()
  expect(f.retry).toHaveBeenCalledOnce();expect(f.dispatch).toHaveBeenCalledOnce();expect(f.harness.pendingMCP).toBeDefined()
 })
 it('stops alternate model calls after a completed tool error is not retried',async()=>{
  const f=setup({risk:'read',retry:false,failures:1,toolError:true});await f.run()
  expect(f.dispatch).toHaveBeenCalledOnce();expect(f.harness.pendingMCP).toBeUndefined()
 })
 it('does not repeat the ordinary write prompt after explicit retry consent, and warns of an uncertain write',async()=>{
  const f=setup({risk:'write',retry:true,failures:1});await f.run()
  expect(f.retry).toHaveBeenCalledWith(expect.objectContaining({risk:'write',uncertain:true}));expect(f.authorize).toHaveBeenCalledTimes(2);expect(f.dispatch).toHaveBeenCalledTimes(3)
 })
 it('confirms each private source again before a user-approved retry',async()=>{
  const f=setup({private:true,retry:true,failures:1});await f.run()
  const outbound=f.authorize.mock.calls.filter(([description])=>description.startsWith('{'))
  expect(outbound).toHaveLength(3);expect(outbound.every(([,always])=>always)).toBe(true)
 })
 it('retains the original receipt if permissions are revoked while reviewing retry',async()=>{
  const f=setup({risk:'read',retry:true,failures:1});
  f.retry.mockImplementation(async()=>{f.ui.mcpAllowed=()=>false;return true});await f.run();
  expect(f.dispatch).toHaveBeenCalledOnce();expect(f.harness.pendingMCP?.id).toBe(f.dispatch.mock.calls[0][0].id)
 })
 it('asks again after a failed retry and stops as soon as the user declines',async()=>{
  const f=setup({risk:'read',retry:false,failures:10});f.retry.mockResolvedValueOnce(true);await f.run()
  expect(f.dispatch).toHaveBeenCalledTimes(2);expect(f.retry).toHaveBeenCalledTimes(2)
 })
 it('does not pass model-supplied approval or remote hints as trusted authorization',async()=>{
  const f=setup({risk:'unknown',allow:false});await f.run();expect(f.dispatch).not.toHaveBeenCalled();expect(f.authorize).toHaveBeenCalled()
 })
})
