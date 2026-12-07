import {describe,it,expect,vi} from 'vitest'
import {NotebookTools,notebookSnapshot,planNotebookChanges} from './aiNotebookTools'
import {harnessTools,mcpHarnessTools} from './aiHarness'
import type {AIRequest} from './ai'
const a='507f1f77bcf86cd799439011',b='507f1f77bcf86cd799439012',c='507f1f77bcf86cd799439013'
const signal=()=>new AbortController().signal
const tree=()=>[{NotebookId:a,Title:'Parent',Usn:1,Subs:[{NotebookId:b,Title:'Child',ParentNotebookId:a,Usn:2}]},{NotebookId:c,Title:'Other',Usn:3}]
function setup(){
 const books=tree(),mutations=vi.fn(),authorize=vi.fn(async(_description:string,_always?:boolean)=>true),changed=vi.fn(async()=>{}),privateRead=vi.fn()
 const request=vi.fn(async(path:string,params?:any):Promise<any>=>{
  if(path==='/web/bootstrap')return {Notebooks:structuredClone(books)}
  mutations(path,params);return {Ok:true}
 }) as unknown as AIRequest
 const beforeWrite=vi.fn(async()=>{})
 return {books,request,mutations,authorize,changed,beforeWrite,privateRead,agent:new NotebookTools(request,{authorize,changed,beforeWrite,privateRead})}
}
describe('global assistant notebook tools',()=>{
 it('stays within the proxy limit including MCP tools',()=>{expect(harnessTools.length+mcpHarnessTools.length).toBeLessThanOrEqual(16)})
 it('orders a hierarchy inversion without temporary cycles',()=>{
  const plan=planNotebookChanges(notebookSnapshot(tree()),[{notebookId:a,parentNotebookId:b},{notebookId:b,parentNotebookId:''}])
  expect(plan.steps).toEqual([{operation:'move',id:b,value:''},{operation:'move',id:a,value:b}])
  expect(plan.preview[0]).toMatchObject({before:'Parent',after:'Child / Parent'})
 })
 it.each([
  [{notebookId:a,parentNotebookId:a}],
  [{notebookId:a,parentNotebookId:b}],
  [{notebookId:a,parentNotebookId:'507f1f77bcf86cd799439099'}],
  [{notebookId:a,title:'X'},{notebookId:a,title:'Y'}],
  [{notebookId:a,title:''}],
 ].map(changes=>({changes})))('rejects an invalid hierarchy before any mutation: %j',({changes})=>{
  expect(()=>planNotebookChanges(notebookSnapshot(tree()),changes)).toThrow('aiInvalidTask')
 })
 it('always previews a batch and honors denial without writing',async()=>{
  const f=setup();f.authorize.mockResolvedValue(false)
  await expect(f.agent.execute('organize_notebooks',{changes:[{notebookId:b,parentNotebookId:c,title:'New child'}]},signal())).rejects.toThrow('permissionDenied')
  expect(JSON.parse(f.authorize.mock.calls[0][0])).toMatchObject({operation:'organize_notebooks',changes:[{before:'Parent / Child',after:'Other / New child'}],atomic:false})
  expect(f.authorize.mock.calls[0][1]).toBe(true);expect(f.mutations).not.toHaveBeenCalled()
 })
 it('rejects a structure changed while the user reviewed the plan',async()=>{
  const f=setup();f.authorize.mockImplementation(async()=>{f.books[0].Title='Changed elsewhere';return true})
  await expect(f.agent.execute('rename_notebook',{notebookId:a,title:'Rename'},signal())).rejects.toThrow('aiNoteChanged');expect(f.mutations).not.toHaveBeenCalled()
 })
 it('hides inherited-private folders unless individually authorized',async()=>{
  const f=setup();Object.assign(f.books[0],{IsPrivate:true})
  const visible=await f.agent.read('list_notebooks',{},signal());expect(visible.notebooks.map(n=>n.notebookId)).toEqual([c])
  const found=await f.agent.read('search_notebooks',{query:'Child',includePrivate:true},signal())
  expect(found.notebooks.map(n=>n.notebookId)).toEqual([b]);expect(f.authorize).toHaveBeenCalledWith(`private-notebook:${b}`,true);expect(f.authorize).toHaveBeenCalledWith(`private-notebook:${a}`,true)
  expect(f.privateRead).toHaveBeenCalledWith(b)
 })
 it('does not expose private paths on denied search',async()=>{
  const f=setup();Object.assign(f.books[0],{IsPrivate:true});f.authorize.mockResolvedValue(false)
  await expect(f.agent.read('search_notebooks',{query:'Child',includePrivate:true},signal())).rejects.toThrow('permissionDenied');expect(f.mutations).not.toHaveBeenCalled()
 })
 it('stops on a partial batch and reports the unknown step instead of retrying',async()=>{
  const f=setup();let count=0
  f.mutations.mockImplementation(()=>{if(++count===2)throw new Error('networkUnavailable')})
  const result=await f.agent.execute('organize_notebooks',{changes:[{notebookId:b,parentNotebookId:c,title:'Renamed'}]},signal())
  expect(result).toMatchObject({changed:true,stop:true,completed:[{operation:'move',id:b}],unconfirmed:{operation:'rename',id:b}})
  await expect(f.agent.execute('rename_notebook',{notebookId:a,title:'Again'},signal())).rejects.toThrow('stopped');expect(f.mutations).toHaveBeenCalledTimes(2)
 })
 it('honors cancellation before the first write',async()=>{
  const f=setup(),controller=new AbortController();f.authorize.mockImplementation(async()=>{controller.abort();return true})
  await expect(f.agent.execute('move_notebook',{notebookId:b,parentNotebookId:c},controller.signal)).rejects.toMatchObject({name:'AbortError'});expect(f.mutations).not.toHaveBeenCalled()
 })
 it('creates with a stable ID and reconciles a lost response without a duplicate',async()=>{
  const f=setup();f.mutations.mockImplementation((_path,payload)=>{f.books.push({NotebookId:payload.notebookId,Title:payload.title,Usn:4});throw new Error('networkUnavailable')})
  const result=await f.agent.execute('create_notebook',{title:'New root'},signal())
  expect(result).toMatchObject({created:true,reconciled:true});expect(f.mutations).toHaveBeenCalledOnce();expect(f.agent.blocked).toBe(true)
 })
})
