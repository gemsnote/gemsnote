import {describe,expect,it,vi} from 'vitest'
import {discoverMCPServices,parseMCPRecommendations} from './mcpDiscovery'
const candidate=()=>({name:'Search MCP',description:'Search documents',endpoint:'https://mcp.example.test/mcp',mode:'public',auth:'none',header:'',credentialLabel:'',credentialHelp:'',reason:'Finds documentation',setup:'Review the provider documentation.',documentationUrl:'https://example.test/docs/mcp'})
const lookup=vi.fn(async()=>({candidates:[{name:'Search MCP',description:'Search documents',endpoint:candidate().endpoint,source:candidate().documentationUrl,requiredHeaders:[]}]}))
const plan={role:'assistant',content:JSON.stringify({queries:['search']})}
const message=(suggestions:any[]= [candidate()])=>({role:'assistant',content:'',tool_calls:[{type:'function',function:{name:'recommend_mcp_services',arguments:JSON.stringify({suggestions})}}]})
describe('administrator MCP discovery agent',()=>{
 it('accepts structured recommendations and copies only configuration fields',()=>{
  const input={...candidate(),id:'untrusted-id',credential:'untrusted-secret',enabled:true,policies:[{allowed:true}]}
  const result=parseMCPRecommendations(message([input]))
  expect(result).toEqual([candidate()]);expect(result[0]).not.toHaveProperty('credential');expect(result[0]).not.toHaveProperty('enabled')
 })
 it('accepts JSON and fenced JSON from providers without native tool responses',()=>{
  for(const content of [JSON.stringify({suggestions:[candidate()]}),'```json\n'+JSON.stringify({suggestions:[candidate()]})+'\n```'])expect(parseMCPRecommendations({role:'assistant',content})).toEqual([candidate()])
 })
 it('does not offer configurations without an endpoint',()=>{
  expect(parseMCPRecommendations(message([{...candidate(),endpoint:''}]))).toEqual([])
  expect(parseMCPRecommendations(message([{...candidate(),endpoint:' '},candidate()]))).toEqual([candidate()])
 })
 it('does not execute unsolicited tools or accept arbitrary prose as a configuration',()=>{
  expect(()=>parseMCPRecommendations({role:'assistant',content:'Just add an MCP'})).toThrow('aiInvalidProviderResponse')
  expect(()=>parseMCPRecommendations({...message(),tool_calls:[{function:{name:'create_service',arguments:'{}'}}]})).toThrow('aiInvalidProviderResponse')
  expect(()=>parseMCPRecommendations({...message(),tool_calls:[...message().tool_calls,...message().tool_calls]})).toThrow('aiInvalidProviderResponse')
 })
 it.each(['javascript:alert(1)','file:///etc/passwd','https://key@example.test/mcp','https://mcp.example.test/mcp?api_key=secret','https://mcp.example.test/mcp#fragment'])('rejects an endpoint the service form cannot use: %s',endpoint=>{
  expect(()=>parseMCPRecommendations(message([{...candidate(),endpoint}]))).toThrow('aiInvalidProviderResponse')
 })
 it('accepts administrator-controlled intranet destinations without an origin allowlist',()=>{
  expect(parseMCPRecommendations(message([{...candidate(),endpoint:'http://mcp-internal:8080/mcp'}]))[0].endpoint).toBe('http://mcp-internal:8080/mcp')
 })
 it('rejects malformed, oversized, unsupported or unauthenticated-personal configurations',()=>{
  for(const patch of [{name:''},{name:'x'.repeat(121)},{description:'x'.repeat(2001)},{auth:'oauth'},{mode:'personal',auth:'none'},{auth:'header',header:'Authorization'},{auth:'header',header:'X-Key\r\nInjected: evil'},{documentationUrl:'javascript:alert(1)'}])expect(()=>parseMCPRecommendations(message([{...candidate(),...patch}]))).toThrow('aiInvalidProviderResponse')
  expect(()=>parseMCPRecommendations(message(Array.from({length:9},candidate)))).toThrow('aiInvalidProviderResponse')
 })
 it('deduplicates endpoints and accepts an explicit empty result',()=>{
  expect(parseMCPRecommendations(message([candidate(),candidate()]))).toHaveLength(1);expect(parseMCPRecommendations(message([]))).toEqual([])
 })
 it('calls the selected administrator profile through the normal proxy with a JSON tool and no notebook context',async()=>{
  const proxy=vi.fn(async(payload:any)=>({Result:{message:payload.tools[0].function.name==='search_mcp_registry'?plan:message()}})),signal=new AbortController().signal
  expect(await discoverMCPServices(proxy,'Search documentation',{id:'profile',version:3},'zh-CN',signal,lookup)).toHaveLength(1)
  const research=proxy.mock.calls[0]?.[0] as any
  expect(research.tools[0].function.name).toBe('search_mcp_registry')
  const payload=proxy.mock.calls[1]?.[0] as any
  expect(payload.conversationId).toBe(research.conversationId)
  expect(JSON.parse(payload.messages[2].content).registry.candidates[0].endpoint).toBe(candidate().endpoint)
  expect(payload).toMatchObject({profileId:'profile',profileVersion:3,messages:[{role:'system'},{role:'user',content:'Search documentation'},{role:'user'}]})
  expect(payload.conversationId).toMatch(/^[a-f\d]{24}$/);expect(payload.tools.map((t:any)=>t.function.name)).toEqual(['recommend_mcp_services']);expect(payload.messages[0].content).toContain('简体中文')
  expect(proxy).toHaveBeenCalledTimes(2)
 })
 it('ranks anonymous public services before authenticated services',()=>{
  const authenticated={...candidate(),endpoint:'https://auth.example.test/mcp',auth:'bearer'}
  expect(parseMCPRecommendations(message([authenticated,candidate()]))).toEqual([candidate(),authenticated])
 })
 it('stops before configuration when candidate lookup is cancelled',async()=>{
  const controller=new AbortController()
  const proxy=vi.fn(async()=>{controller.abort();return {Result:{message:{role:'assistant',content:'candidates'}}}})
  await expect(discoverMCPServices(proxy,'Weather',{id:'profile',version:1},'en-US',controller.signal,lookup)).rejects.toMatchObject({name:'AbortError'})
  expect(proxy).toHaveBeenCalledTimes(1)
 })
 it('turns non-JSON model responses into an empty result',async()=>{
  const proxy=vi.fn(async()=>({Result:{message:{role:'assistant',content:'No recommendations known'}}}))
  await expect(discoverMCPServices(proxy,'Weather',{id:'profile',version:1},'en-US',new AbortController().signal,lookup)).resolves.toEqual([])
 })
 it('rejects model URLs that were not retrieved from the registry',async()=>{
  const proxy=vi.fn(async(payload:any)=>({Result:{message:payload.tools[0].function.name==='search_mcp_registry'?plan:message([{...candidate(),endpoint:'https://invented.example.test/mcp'}])}}))
  expect(await discoverMCPServices(proxy,'search',{id:'profile',version:1},'en-US',new AbortController().signal,lookup)).toEqual([])
 })
 it('does not downgrade directory-required authentication to anonymous',async()=>{
  const proxy=vi.fn(async(payload:any)=>({Result:{message:payload.tools[0].function.name==='search_mcp_registry'?plan:message()}}))
  const secured=async()=>({candidates:[{name:'Search',description:'Search',endpoint:candidate().endpoint,source:candidate().documentationUrl,requiredHeaders:['Authorization']}]})
  expect(await discoverMCPServices(proxy,'search',{id:'profile',version:1},'en-US',new AbortController().signal,secured)).toEqual([])
 })
 it('honors cancellation and refuses an empty capability request',async()=>{
  const proxy=vi.fn(async()=>({Result:{message:message()}})),controller=new AbortController();controller.abort()
  await expect(discoverMCPServices(proxy,'Search',{id:'profile',version:1},'en-US',controller.signal,lookup)).rejects.toMatchObject({name:'AbortError'})
  await expect(discoverMCPServices(proxy,' ',{id:'profile',version:1},'en-US',new AbortController().signal,lookup)).rejects.toThrow('aiInvalidTask')
  expect(proxy).not.toHaveBeenCalled()
 })
})
