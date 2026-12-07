import {afterEach,describe,expect,it,vi} from 'vitest'
import {assistantAccount,assistantContext,assistantOpen,attachAssistantWorkspace,prepareAssistant,saveAssistant,setAssistantAccount} from './globalAssistant'
afterEach(()=>setAssistantAccount(null))
describe('global assistant workspace lifecycle',()=>{
 it('isolates context and cancels the open UI when the same user ID changes server',()=>{
  const User={UserId:'507f1f77bcf86cd799439011'}
  setAssistantAccount({Host:'https://one.example',User,AI:{Configured:true}})
  assistantContext.value={id:'old-note'};assistantOpen.value=true
  setAssistantAccount({Host:'https://two.example',User,AI:{Configured:true}})
  expect(assistantAccount.value).toBe('https://two.example:'+User.UserId);expect(assistantContext.value).toEqual({});expect(assistantOpen.value).toBe(false)
 })
 it('keeps a global conversation open across bootstrap refreshes for the same account',()=>{
  const boot={User:{UserId:'user'},AI:{Configured:true}}
  setAssistantAccount(boot);assistantContext.value={id:'note'};assistantOpen.value=true;setAssistantAccount({...boot})
  expect(assistantOpen.value).toBe(true);expect(assistantContext.value.id).toBe('note')
 })
 it('does not detach a new workspace when the old view finishes unmounting',async()=>{
  const old={prepare:vi.fn(async()=>{}),changed:vi.fn(async()=>{}),save:vi.fn()},next={...old,prepare:vi.fn(async()=>{})}
  const detachOld=attachAssistantWorkspace(old),detachNew=attachAssistantWorkspace(next)
  detachOld();await prepareAssistant();expect(next.prepare).toHaveBeenCalledOnce();expect(old.prepare).not.toHaveBeenCalled();detachNew()
 })
 it('uses the supplied account-bound API client and Desktop USN after leaving the editor',async()=>{
  setAssistantAccount({User:{UserId:'user'},Desktop:true})
  const request=vi.fn(async():Promise<any>=>({Note:{}})),signal=new AbortController().signal
  await saveAssistant({noteId:'note',usn:4},signal,request)
  expect(request).toHaveBeenCalledWith('/web/save',{noteId:'note',usn:4,expectedLocalUsn:4},{signal})
 })
})
