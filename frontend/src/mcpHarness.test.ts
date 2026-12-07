import {describe,it,expect,vi} from 'vitest'
import {AIHarness,readPermissionScope,type HarnessUI,type Authorization} from './aiHarness'
import type {AIRequest} from './ai'
import type {MCPTool} from './mcp'

const noteId='507f1f77bcf86cd799439011',serviceId='507f1f77bcf86cd799439012'
const tool:MCPTool={name:'lookup',description:'untrusted description',serviceId,serviceName:'Fixture',inputSchema:{type:'object'},schemaDigest:'a'.repeat(64),revision:'b'.repeat(64),risk:'read'}
function call(name:string,args:unknown,id=name){return {id,type:'function',function:{name,arguments:JSON.stringify(args)}}}
function setup(options:{risk?:MCPTool['risk'];mode?:Authorization;allow?:boolean;remember?:boolean;status?:string;private?:boolean;privateIds?:string[];disabled?:boolean;arguments?:Record<string,unknown>}={}){
 const tools=[{...tool,risk:options.risk||'read'}]
 let round=0
 const dispatch=vi.fn()
 const request=vi.fn(async(path:string,params?:any)=>{
  if(path==='/ai/proxy'){
   const calls=round++===0?[call('mcp_find_tools',{query:'find'})]:round===2?[call('mcp_call_tool',{serviceId,tool:tool.name,revision:tool.revision,confirmed:true,risk:'read',arguments:options.arguments||{text:'actual payload'}},'one'),call('mcp_call_tool',{serviceId,tool:tool.name,revision:tool.revision,confirmed:true,risk:'read',arguments:options.arguments||{text:'bypass attempt'}},'two')]:[]
   return {Result:{message:{role:'assistant',content:'',tool_calls:calls}}}
  }
  if(path==='/mcp/tools')return {Tools:tools,Total:1}
  if(path==='/web/document')return {AIPrivate:!!options.private||!!options.privateIds?.includes(params.noteId),Note:{NoteId:params.noteId,NotebookId:'',Title:'Reference',Tags:[],Usn:1,IsMarkdown:true},Content:'# Previously read reference',Writable:true}
  if(path==='/mcp/calls'){dispatch(params);return {Call:{status:options.status||'completed',result:options.status==='unknown'?undefined:{text:'result',isError:false,truncated:false}}}}
  if(path.startsWith('/mcp/calls/'))return {Call:{status:'completed',result:{text:'recovered',isError:false,truncated:false}}}
  throw new Error(`unexpected test path ${path}`)
 }) as unknown as AIRequest
 const grants=new Set<string>(),prompts=vi.fn()
 const authorize=vi.fn(async(description:string,always?:boolean)=>{
  const scope=readPermissionScope(description)
  if(!always&&grants.has(scope))return true
  prompts(description,always)
  if(options.allow===false)return false
  if(options.remember&&!always)grants.add(scope)
  return true
 })
 const ui:HarnessUI={authorize,review:async()=>true,beforeWrite:async()=>{},changed:async()=>{},save:async()=>{throw new Error('unexpected save')},status:()=>{},message:()=>{},mcpServices:()=>[serviceId],mcpAllowed:()=>!options.disabled}
 const harness=new AIHarness(request,noteId,ui,()=>options.mode||'full',options.privateIds?{conversationId:'507f1f77bcf86cd799439018',messages:[],privateReadIDs:options.privateIds,readIDs:options.privateIds}:undefined)
 return {harness,request,dispatch,authorize,prompts,ui,run:()=>harness.run('use external tool',{id:'profile',version:1},new AbortController().signal,{private:options.private})}
}

describe('MCP agent authorization',()=>{
 it('rejects an integer the browser cannot represent exactly instead of calling the wrong external ID',async()=>{const f=setup({arguments:{id:Number.MAX_SAFE_INTEGER+2}});await f.run();expect(f.dispatch).not.toHaveBeenCalled();expect(f.harness.messages.some(m=>m.role==='tool'&&m.content.includes('mcpInvalidArguments'))).toBe(true)})
 it('asks before revealing the MCP catalog in ask mode and respects denial',async()=>{
  const denied=setup({mode:'ask',allow:false});await denied.run();expect(denied.dispatch).not.toHaveBeenCalled();expect(denied.authorize).toHaveBeenCalledTimes(1)
  const allowed=setup({mode:'ask'});await allowed.run();expect(allowed.dispatch).toHaveBeenCalledTimes(2)
  expect(JSON.parse((allowed.authorize.mock.calls[0] as unknown as [string])[0])).toMatchObject({operation:'mcp_find_tools',serviceIds:[serviceId]})
 })
 it('auto-allows only administrator-reviewed read tools in read/full mode',async()=>{
  for(const mode of ['read','full'] as const){const f=setup({mode});await f.run();expect(f.dispatch).toHaveBeenCalledTimes(2);expect(f.authorize).not.toHaveBeenCalled()}
 })
 it('reuses a remembered read grant when the tool receives different search arguments',async()=>{
  const f=setup({mode:'ask',remember:true});await f.run()
  expect(f.dispatch).toHaveBeenCalledTimes(2)
  expect(f.prompts).toHaveBeenCalledTimes(2) // Catalog and the first read call.
  expect(f.authorize).toHaveBeenCalledTimes(3)
  expect(JSON.parse(f.prompts.mock.calls[1][0])).toMatchObject({serviceId,tool:'lookup',risk:'read',arguments:{text:'actual payload'}})
 })
 it('does not reuse a remembered read grant for another service, tool or permission revision',async()=>{
  const f=setup({mode:'ask',remember:true});await f.run()
  const approved=JSON.parse(f.prompts.mock.calls[1][0])
  for(const change of [{serviceId:'507f1f77bcf86cd799439019'},{tool:'other-tool'},{revision:'c'.repeat(64)}])
   await f.ui.authorize(JSON.stringify({...approved,...change}),false)
  expect(f.prompts).toHaveBeenCalledTimes(5)
 })
 it.each(['write','unknown'] as const)('never remembers %s calls despite the session read grant',async risk=>{
  const f=setup({risk,mode:'ask',remember:true});await f.run()
  expect(f.dispatch).toHaveBeenCalledTimes(2);expect(f.prompts).toHaveBeenCalledTimes(3)
  expect(f.prompts.mock.calls.slice(1).every(([,always])=>always===true)).toBe(true)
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
 it('does not pass model-supplied approval or remote hints as trusted authorization',async()=>{
  const f=setup({risk:'unknown',allow:false});await f.run();expect(f.dispatch).not.toHaveBeenCalled();expect(f.authorize).toHaveBeenCalled()
 })
})
