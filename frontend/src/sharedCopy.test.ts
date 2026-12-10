import {afterEach,describe,it,expect,vi} from 'vitest'
import {copyNotebookBatches,cancelNotebookCopy,copyReceived,type NotebookCopyOperation} from './sharedCopy'
import {ApiError} from './errors'

afterEach(()=>vi.useRealTimers())
const operation=():NotebookCopyOperation=>({id:'507f1f77bcf86cd799439011',params:{copyId:'507f1f77bcf86cd799439011',batchSize:100,notebookId:'source'}})
const receipt=(copied:number,total:number,complete=copied===total)=>({Ok:true,CopyId:'507f1f77bcf86cd799439011',NotebookId:'root',CopiedNotes:copied,TotalNotes:total,Complete:complete})
describe('durable notebook copy batches',()=>{
 it('cancels an in-flight request and waits for server confirmation without sending another batch',async()=>{
  vi.useFakeTimers();const job=operation();let ready!:()=>void;const started=new Promise<void>(r=>ready=r);let cancels=0,batches=0
  const api=vi.fn(async(path,params,options?:{signal?:AbortSignal})=>{
   if(path==='/notebook/copyShared'){batches++;ready();return new Promise((_resolve,reject)=>options?.signal?.addEventListener('abort',()=>reject(new DOMException('Aborted','AbortError'))))}
   expect(path).toBe('/notebook/cancelCopy');expect(params).toEqual({copyId:job.id});cancels++;return {...receipt(3,200,false),CancelRequested:true,Cancelled:cancels>1}
  })
  const copying=copyNotebookBatches(api,job);await started
  const stopping=cancelNotebookCopy(api,job);await vi.runAllTimersAsync()
  await expect(stopping).resolves.toMatchObject({Cancelled:true,CopiedNotes:3});await expect(copying).resolves.toMatchObject({Cancelled:true});expect(batches).toBe(1);expect(job.cancelled).toBe(true)
 })
 it('resumes an acknowledged cancellation with the same operation ID',async()=>{
  const job=operation();job.cancelRequested=true;job.cancelled=true
  const paths:string[]=[]
  const api=vi.fn(async(path,params)=>{paths.push(path);if(path==='/notebook/resumeCopy'){expect(params.copyId).toBe(job.id);return {Ok:true}};return receipt(200,200)})
  await expect(copyReceived(api,'notebook','owner','source',{}, {operation:job})).resolves.toMatchObject({Complete:true});expect(paths).toEqual(['/notebook/resumeCopy','/notebook/copyShared'])
 })
 it('does not claim cancellation when the server cannot confirm it',async()=>{
  vi.useFakeTimers();const job=operation();const api=vi.fn(async()=>{throw new ApiError('networkUnavailable')})
  const pending=cancelNotebookCopy(api,job).catch(error=>error);await vi.runAllTimersAsync();expect((await pending).message).toBe('notebookCopyCancelFailed');expect(job.cancelled).not.toBe(true)
 })
 it('copies 1101 notes in batches of 100 with one stable operation ID',async()=>{
  let copied=0;const progress:number[]=[];const job=operation()
  const api=vi.fn(async(path,params)=>{expect(path).toBe('/notebook/copyShared');expect(params).toEqual(job.params);copied=Math.min(1101,copied+100);return receipt(copied,1101)})
  const result=await copyNotebookBatches(api,job,count=>progress.push(count))
  expect(api).toHaveBeenCalledTimes(12);expect(progress).toEqual([100,200,300,400,500,600,700,800,900,1000,1100,1101]);expect(result.Complete).toBe(true)
 })
 it('retries a lost 504 response with the same ID and accepts the server checkpoint',async()=>{
  vi.useFakeTimers();const job=operation();let calls=0
  const api=vi.fn(async(_path,params)=>{expect(params?.copyId).toBe(job.id);if(++calls===1)throw Error('请求失败 (504) [/api2/notebook/copyShared]');return receipt(200,200)})
  const pending=copyNotebookBatches(api,job);await vi.runAllTimersAsync();await expect(pending).resolves.toMatchObject({CopiedNotes:200,Complete:true});expect(calls).toBe(2)
 })
 it('keeps the operation after exhausted retries for manual continuation',async()=>{
  vi.useFakeTimers();const job=operation();const api=vi.fn(async()=>{throw new ApiError('networkUnavailable')})
  const failed=copyNotebookBatches(api,job).catch(error=>error);await vi.runAllTimersAsync();expect(await failed).toBeInstanceOf(ApiError);expect(api).toHaveBeenCalledTimes(4)
  const resumed=vi.fn(async(_path,params)=>{expect(params?.copyId).toBe(job.id);return receipt(100,100)})
  await expect(copyNotebookBatches(resumed,job)).resolves.toMatchObject({Complete:true});expect(resumed).toHaveBeenCalledTimes(1)
 })
 it('does not retry permission failures',async()=>{
  const api=vi.fn(async()=>{throw new ApiError('noAuth')})
  await expect(copyNotebookBatches(api,operation())).rejects.toMatchObject({code:'noAuth'});expect(api).toHaveBeenCalledTimes(1)
 })
 it('refuses incomplete success or another operation receipt',async()=>{
  for(const result of [receipt(99,100,true),{...receipt(100,100),CopyId:'another'}]) await expect(copyNotebookBatches(async()=>result,operation())).rejects.toThrow('notebookCopyIncomplete')
 })
 it('rejects backwards progress',async()=>{
  let calls=0
  await expect(copyNotebookBatches(async()=>receipt(++calls===1?100:99,200,false),operation())).rejects.toThrow('notebookCopyIncomplete')
 })
})
